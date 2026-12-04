package scoring

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	ScoreVersion        = 2
	MinimumObservations = 3
	ObservationTarget   = 10
)

type ConfigScore struct {
	ConfigID     string         `json:"config_id"`
	Region       string         `json:"region"`
	Score        *float64       `json:"score"`
	Confidence   float64        `json:"confidence"`
	Status       string         `json:"status"`
	Observations int            `json:"observations"`
	CalculatedAt time.Time      `json:"calculated_at"`
	Components   map[string]any `json:"components"`
}

type SourceScore struct {
	SourceID     string         `json:"source_id"`
	Score        *float64       `json:"score"`
	Confidence   float64        `json:"confidence"`
	Status       string         `json:"status"`
	Observations int            `json:"observations"`
	CalculatedAt time.Time      `json:"calculated_at"`
	Components   map[string]any `json:"components"`
}

type ConfigInput struct {
	ConfigID       string
	Region         string
	Observations   int
	MedianLatency  float64
	AverageJitter  float64
	HasLatency     bool
	HasJitter      bool
	Reliability    float64
	LastMeasuredAt time.Time
}

type SourceInput struct {
	SourceID      string
	Observations  int
	SuccessRate   float64
	UniqueConfigs int
	LastFetchedAt time.Time
}

func CalculateConfig(in ConfigInput, now time.Time) ConfigScore {
	out := ConfigScore{
		ConfigID: in.ConfigID, Region: normalizedRegion(in.Region), Status: "insufficient_data",
		Observations: in.Observations, CalculatedAt: now.UTC(),
		Components: map[string]any{
			"measurement_scope": "tcp_connect",
			"median_latency_ms": in.MedianLatency,
			"average_jitter_ms": in.AverageJitter,
			"latency_available": in.HasLatency,
			"jitter_available":  in.HasJitter,
			"reliability_pct":   clamp(in.Reliability, 0, 100),
		},
	}
	if in.Observations <= 0 || in.LastMeasuredAt.IsZero() {
		return out
	}
	age := now.Sub(in.LastMeasuredAt)
	if age < 0 {
		age = 0
	}
	freshness := freshnessFactor(age)
	out.Confidence = round(clamp(float64(in.Observations)/ObservationTarget, 0, 1) * freshness * 100)
	out.Components["freshness_factor"] = round(freshness)
	if in.Observations < MinimumObservations || age > 30*24*time.Hour {
		return out
	}

	reliability := clamp(in.Reliability, 0, 100)
	weightedScore := 0.50 * reliability
	totalWeight := 0.50
	if in.HasLatency {
		latencyScore := 100 * math.Exp(-math.Max(0, in.MedianLatency)/500)
		weightedScore += 0.30 * latencyScore
		totalWeight += 0.30
		out.Components["latency_score"] = round(latencyScore)
	}
	if in.HasJitter {
		jitterScore := 100 * math.Exp(-math.Max(0, in.AverageJitter)/250)
		weightedScore += 0.20 * jitterScore
		totalWeight += 0.20
		out.Components["jitter_score"] = round(jitterScore)
	}
	score := round(clamp(weightedScore/totalWeight, 0, 100))
	out.Score = &score
	out.Status = "scored"
	out.Components["reliability_score"] = round(reliability)
	return out
}

func CalculateSource(in SourceInput, now time.Time) SourceScore {
	out := SourceScore{
		SourceID: in.SourceID, Status: "insufficient_data",
		Observations: in.Observations, CalculatedAt: now.UTC(),
		Components: map[string]any{
			"fetch_success_rate_pct": clamp(in.SuccessRate, 0, 100),
			"unique_configs":         in.UniqueConfigs,
		},
	}
	if in.Observations <= 0 || in.LastFetchedAt.IsZero() {
		return out
	}
	age := now.Sub(in.LastFetchedAt)
	if age < 0 {
		age = 0
	}
	freshness := freshnessFactor(age)
	out.Confidence = round(clamp(float64(in.Observations)/ObservationTarget, 0, 1) * freshness * 100)
	out.Components["freshness_factor"] = round(freshness)
	if in.Observations < MinimumObservations || age > 30*24*time.Hour {
		return out
	}
	breadth := clamp(float64(in.UniqueConfigs)/20, 0, 1) * 100
	score := round(clamp(0.80*clamp(in.SuccessRate, 0, 100)+0.20*breadth, 0, 100))
	out.Score = &score
	out.Status = "scored"
	out.Components["breadth_score"] = round(breadth)
	return out
}

func Recalculate(ctx context.Context, db *pgxpool.Pool, now time.Time) error {
	if db == nil {
		return errors.New("scoring: database is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("scoring: begin: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(4848216547423044913)"); err != nil {
		return fmt.Errorf("scoring: acquire recalculation lock: %w", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE config_scores SET is_current=false WHERE is_current"); err != nil {
		return fmt.Errorf("scoring: retire config scores: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT c.id::text, COALESCE(tr.region, 'global'), count(r.id)::int,
			percentile_cont(0.5) WITHIN GROUP (ORDER BY r.latency_ms)::float8,
			COALESCE(avg(r.jitter_ms) FILTER (WHERE r.success_count > 1), 0)::float8,
			count(r.latency_ms) > 0,
			count(r.jitter_ms) FILTER (WHERE r.success_count > 1) > 0,
			COALESCE(avg(r.reliability_pct), 0)::float8,
			max(r.measured_at)
		FROM configs c
		LEFT JOIN test_results r ON r.config_id=c.id
			AND r.stage='tcp_connect' AND r.sample_count > 0
			AND r.measured_at >= now() - interval '30 days'
		LEFT JOIN test_runs tr ON tr.id=r.run_id
		GROUP BY c.id, COALESCE(tr.region, 'global') ORDER BY c.id, COALESCE(tr.region, 'global')`)
	if err != nil {
		return fmt.Errorf("scoring: query config observations: %w", err)
	}
	configScores := make([]ConfigScore, 0)
	for rows.Next() {
		var in ConfigInput
		var last pgtype.Timestamptz
		var median pgtype.Float8
		if err := rows.Scan(&in.ConfigID, &in.Region, &in.Observations, &median, &in.AverageJitter, &in.HasLatency, &in.HasJitter, &in.Reliability, &last); err != nil {
			rows.Close()
			return fmt.Errorf("scoring: scan config observations: %w", err)
		}
		if median.Valid {
			in.MedianLatency = median.Float64
		}
		if last.Valid {
			in.LastMeasuredAt = last.Time
		}
		configScores = append(configScores, CalculateConfig(in, now))
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scoring: iterate config observations: %w", err)
	}
	rows.Close()
	for _, result := range configScores {
		if _, err := tx.Exec(ctx, `
			INSERT INTO config_scores(config_id,probe_id,region,score,confidence,status,calculated_at,score_version,observations_count,components,is_current)
			VALUES($1::uuid,NULL,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,true)`,
			result.ConfigID, result.Region, result.Score, result.Confidence, result.Status,
			result.CalculatedAt, ScoreVersion, result.Observations, result.Components); err != nil {
			return fmt.Errorf("scoring: persist config score: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, "UPDATE source_scores SET is_current=false WHERE is_current"); err != nil {
		return fmt.Errorf("scoring: retire source scores: %w", err)
	}
	sourceRows, err := tx.Query(ctx, `
		SELECT s.id::text, count(ss.id)::int,
			COALESCE(100.0 * count(ss.id) FILTER (WHERE ss.fetch_status IN ('success','not_modified')) / NULLIF(count(ss.id),0), 0)::float8,
			(SELECT count(*)::int FROM source_config_links l WHERE l.source_id=s.id),
			max(ss.fetched_at)
		FROM sources s
		LEFT JOIN source_snapshots ss ON ss.source_id=s.id
			AND ss.fetched_at >= now() - interval '30 days'
		GROUP BY s.id ORDER BY s.id`)
	if err != nil {
		return fmt.Errorf("scoring: query source observations: %w", err)
	}
	sourceScores := make([]SourceScore, 0)
	for sourceRows.Next() {
		var in SourceInput
		var last pgtype.Timestamptz
		if err := sourceRows.Scan(&in.SourceID, &in.Observations, &in.SuccessRate, &in.UniqueConfigs, &last); err != nil {
			sourceRows.Close()
			return fmt.Errorf("scoring: scan source observations: %w", err)
		}
		if last.Valid {
			in.LastFetchedAt = last.Time
		}
		sourceScores = append(sourceScores, CalculateSource(in, now))
	}
	if err := sourceRows.Err(); err != nil {
		sourceRows.Close()
		return fmt.Errorf("scoring: iterate source observations: %w", err)
	}
	sourceRows.Close()
	for _, result := range sourceScores {
		if _, err := tx.Exec(ctx, `
			INSERT INTO source_scores(source_id,score,confidence,status,calculated_at,score_version,observations_count,components,is_current)
			VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8::jsonb,true)`,
			result.SourceID, result.Score, result.Confidence, result.Status,
			result.CalculatedAt, ScoreVersion, result.Observations, result.Components); err != nil {
			return fmt.Errorf("scoring: persist source score: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("scoring: commit: %w", err)
	}
	return nil
}

func normalizedRegion(region string) string {
	region = strings.ToLower(strings.TrimSpace(region))
	if region == "" {
		return "global"
	}
	return region
}

func clamp(value, min, max float64) float64 {
	return math.Max(min, math.Min(max, value))
}

func freshnessFactor(age time.Duration) float64 {
	if age <= 0 {
		return 1
	}
	return math.Exp(-age.Hours() / (24 * 30))
}

func round(value float64) float64 {
	return math.Round(value*100) / 100
}
