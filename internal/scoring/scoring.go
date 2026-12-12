package scoring

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// ScoreVersion versions the config scoring model.
	ScoreVersion = 2
	// SourceScoreVersion versions the source scoring model. Version 3 adds
	// config-quality, originality and supply-freshness components; version 2
	// only measured fetch success and breadth.
	SourceScoreVersion  = 3
	MinimumObservations = 3
	ObservationTarget   = 10

	// MinimumTestedConfigs is the number of a source's configs that must have a
	// current scored config result before the source itself can be scored.
	MinimumTestedConfigs = 3
	// CoverageTarget caps how many tested configs give a source full coverage.
	CoverageTarget = 20
	// PreferredSourceRegion is the region whose config scores are used for source
	// quality when a config has been measured there. Otherwise any non-external
	// region is preferred over "external".
	PreferredSourceRegion = "iran-vps"

	batchSize = 500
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

// SourceInput carries the evidence used to score one source.
type SourceInput struct {
	SourceID      string
	Observations  int
	SuccessRate   float64
	UniqueConfigs int
	LastFetchedAt time.Time

	// RecentConfigs counts links first seen from this source in the last 7 days.
	RecentConfigs int
	// OriginalConfigs counts linked configs that no other source had published
	// earlier. Ties count as original for every tied source.
	OriginalConfigs int
	// TestedConfigs counts linked configs that have a current scored result.
	TestedConfigs int
	// MedianConfigScore is the median current score of the tested configs.
	MedianConfigScore float64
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

// CalculateSource scores a source from the quality of what it publishes, not only
// from whether its URL can be fetched (model version 3):
//
//	config quality  45%  median current score of the source's tested configs
//	fetch success   20%  share of successful fetches in the last 30 days
//	originality     15%  share of its configs it published before any other source
//	supply          10%  configs first seen in the last 7 days (100 at 10 or more)
//	breadth         10%  linked configs (100 at 20 or more)
//
// A source with fewer than MinimumTestedConfigs tested configs stays
// insufficient_data: a reachable URL full of unverified links must not outrank
// a source whose configs measurably work.
func CalculateSource(in SourceInput, now time.Time) SourceScore {
	out := SourceScore{
		SourceID: in.SourceID, Status: "insufficient_data",
		Observations: in.Observations, CalculatedAt: now.UTC(),
		Components: map[string]any{
			"fetch_success_rate_pct": clamp(in.SuccessRate, 0, 100),
			"unique_configs":         in.UniqueConfigs,
			"tested_configs":         in.TestedConfigs,
			"config_quality_ready":   in.TestedConfigs >= MinimumTestedConfigs,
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
	coverage := 0.0
	if in.UniqueConfigs > 0 {
		coverage = clamp(float64(in.TestedConfigs)/clamp(float64(in.UniqueConfigs), 1, CoverageTarget), 0, 1)
	}
	out.Confidence = round(clamp(float64(in.Observations)/ObservationTarget, 0, 1) * freshness * coverage * 100)
	out.Components["freshness_factor"] = round(freshness)
	out.Components["coverage_factor"] = round(coverage)
	if in.Observations < MinimumObservations || age > 30*24*time.Hour || in.TestedConfigs < MinimumTestedConfigs {
		return out
	}

	quality := clamp(in.MedianConfigScore, 0, 100)
	fetch := clamp(in.SuccessRate, 0, 100)
	originality := clamp(100*float64(in.OriginalConfigs)/math.Max(1, float64(in.UniqueConfigs)), 0, 100)
	supply := clamp(float64(in.RecentConfigs)/10, 0, 1) * 100
	breadth := clamp(float64(in.UniqueConfigs)/20, 0, 1) * 100
	score := round(clamp(0.45*quality+0.20*fetch+0.15*originality+0.10*supply+0.10*breadth, 0, 100))
	out.Score = &score
	out.Status = "scored"
	out.Components["config_quality_score"] = round(quality)
	out.Components["originality_score"] = round(originality)
	out.Components["supply_score"] = round(supply)
	out.Components["breadth_score"] = round(breadth)
	return out
}

type currentScore struct {
	id           string
	score        *float64
	status       string
	observations int
}

// sameOutcome reports whether a recalculation produced the same result as the
// stored current row. Confidence and components drift continuously with
// freshness, so they are refreshed in place instead of creating history rows.
func sameOutcome(cur currentScore, score *float64, status string, observations int) bool {
	if cur.status != status || cur.observations != observations {
		return false
	}
	if (cur.score == nil) != (score == nil) {
		return false
	}
	return cur.score == nil || math.Abs(*cur.score-*score) < 0.005
}

// Recalculate refreshes all current scores in one transaction. A new history row
// is written only when a score, its status or its observation count changes;
// otherwise the current row is refreshed in place. This keeps score history
// proportional to real changes rather than to configs x regions x recalculations.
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

	rows, err := tx.Query(ctx, `
		SELECT c.id::text, COALESCE(tr.region, 'global'), count(r.id)::int,
			percentile_cont(0.5) WITHIN GROUP (ORDER BY r.latency_ms)::float8,
			COALESCE(avg(r.jitter_ms) FILTER (WHERE r.success_count > 1), 0)::float8,
			count(r.latency_ms) > 0,
			count(r.jitter_ms) FILTER (WHERE r.success_count > 1) > 0,
			COALESCE(sum(r.reliability_pct * r.sample_count) / NULLIF(sum(r.sample_count), 0), 0)::float8,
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
		var last *time.Time
		var median *float64
		if err := rows.Scan(&in.ConfigID, &in.Region, &in.Observations, &median, &in.AverageJitter, &in.HasLatency, &in.HasJitter, &in.Reliability, &last); err != nil {
			rows.Close()
			return fmt.Errorf("scoring: scan config observations: %w", err)
		}
		if median != nil {
			in.MedianLatency = *median
		}
		if last != nil {
			in.LastMeasuredAt = *last
		}
		configScores = append(configScores, CalculateConfig(in, now))
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scoring: iterate config observations: %w", err)
	}
	rows.Close()
	if err := syncConfigScores(ctx, tx, configScores); err != nil {
		return err
	}

	// Source quality reads the config scores that were just written in this
	// transaction: one score per config, preferring the Iran-region measurement.
	sourceRows, err := tx.Query(ctx, `
		WITH preferred AS (
			SELECT DISTINCT ON (cs.config_id) cs.config_id, cs.score::float8 AS score
			FROM config_scores cs
			WHERE cs.is_current AND cs.probe_id IS NULL AND cs.status = 'scored'
			ORDER BY cs.config_id, (cs.region = $1) DESC, (cs.region <> 'external') DESC, cs.calculated_at DESC
		), earliest AS (
			SELECT config_id, min(first_seen_at) AS first_at
			FROM source_config_links GROUP BY config_id
		), fetches AS (
			SELECT source_id, count(*)::int AS observations,
				100.0 * count(*) FILTER (WHERE fetch_status IN ('success','not_modified')) / count(*) AS success_rate,
				max(fetched_at) AS last_fetched
			FROM source_snapshots
			WHERE fetched_at >= now() - interval '30 days'
			GROUP BY source_id
		), links AS (
			SELECT l.source_id, count(*)::int AS total,
				count(*) FILTER (WHERE l.first_seen_at >= now() - interval '7 days')::int AS recent,
				count(*) FILTER (WHERE l.first_seen_at <= e.first_at)::int AS original,
				count(p.score)::int AS tested,
				percentile_cont(0.5) WITHIN GROUP (ORDER BY p.score)::float8 AS median_score
			FROM source_config_links l
			JOIN earliest e ON e.config_id = l.config_id
			LEFT JOIN preferred p ON p.config_id = l.config_id
			GROUP BY l.source_id
		)
		SELECT s.id::text, COALESCE(f.observations, 0), COALESCE(f.success_rate, 0)::float8, f.last_fetched,
			COALESCE(k.total, 0), COALESCE(k.recent, 0), COALESCE(k.original, 0),
			COALESCE(k.tested, 0), k.median_score
		FROM sources s
		LEFT JOIN fetches f ON f.source_id = s.id
		LEFT JOIN links k ON k.source_id = s.id
		ORDER BY s.id`, PreferredSourceRegion)
	if err != nil {
		return fmt.Errorf("scoring: query source observations: %w", err)
	}
	sourceScores := make([]SourceScore, 0)
	for sourceRows.Next() {
		var in SourceInput
		var last *time.Time
		var median *float64
		if err := sourceRows.Scan(&in.SourceID, &in.Observations, &in.SuccessRate, &last,
			&in.UniqueConfigs, &in.RecentConfigs, &in.OriginalConfigs, &in.TestedConfigs, &median); err != nil {
			sourceRows.Close()
			return fmt.Errorf("scoring: scan source observations: %w", err)
		}
		if last != nil {
			in.LastFetchedAt = *last
		}
		if median != nil {
			in.MedianConfigScore = *median
		}
		sourceScores = append(sourceScores, CalculateSource(in, now))
	}
	if err := sourceRows.Err(); err != nil {
		sourceRows.Close()
		return fmt.Errorf("scoring: iterate source observations: %w", err)
	}
	sourceRows.Close()
	if err := syncSourceScores(ctx, tx, sourceScores); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("scoring: commit: %w", err)
	}
	return nil
}

type batchStatement struct {
	sql  string
	args []any
}

func flushStatements(ctx context.Context, tx pgx.Tx, statements []batchStatement) error {
	for start := 0; start < len(statements); start += batchSize {
		end := start + batchSize
		if end > len(statements) {
			end = len(statements)
		}
		batch := &pgx.Batch{}
		for _, st := range statements[start:end] {
			batch.Queue(st.sql, st.args...)
		}
		results := tx.SendBatch(ctx, batch)
		for range statements[start:end] {
			if _, err := results.Exec(); err != nil {
				_ = results.Close()
				return err
			}
		}
		if err := results.Close(); err != nil {
			return err
		}
	}
	return nil
}

func syncConfigScores(ctx context.Context, tx pgx.Tx, results []ConfigScore) error {
	if _, err := tx.Exec(ctx, "UPDATE config_scores SET is_current=false WHERE is_current AND probe_id IS NOT NULL"); err != nil {
		return fmt.Errorf("scoring: retire probe-scoped config scores: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT id::text, config_id::text, region, score::float8, status, observations_count
		FROM config_scores WHERE is_current AND probe_id IS NULL`)
	if err != nil {
		return fmt.Errorf("scoring: load current config scores: %w", err)
	}
	current := make(map[string]currentScore)
	for rows.Next() {
		var cur currentScore
		var configID, region string
		if err := rows.Scan(&cur.id, &configID, &region, &cur.score, &cur.status, &cur.observations); err != nil {
			rows.Close()
			return fmt.Errorf("scoring: scan current config score: %w", err)
		}
		current[configID+"|"+region] = cur
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scoring: iterate current config scores: %w", err)
	}
	rows.Close()

	seen := make(map[string]struct{}, len(results))
	retire := make([]string, 0)
	writes := make([]batchStatement, 0, len(results))
	for _, result := range results {
		key := result.ConfigID + "|" + result.Region
		seen[key] = struct{}{}
		cur, exists := current[key]
		if exists && sameOutcome(cur, result.Score, result.Status, result.Observations) {
			writes = append(writes, batchStatement{`
				UPDATE config_scores SET confidence=$2, components=$3::jsonb, calculated_at=$4 WHERE id=$1::uuid`,
				[]any{cur.id, result.Confidence, result.Components, result.CalculatedAt}})
			continue
		}
		if exists {
			retire = append(retire, cur.id)
		}
		writes = append(writes, batchStatement{`
			INSERT INTO config_scores(config_id,probe_id,region,score,confidence,status,calculated_at,score_version,observations_count,components,is_current)
			VALUES($1::uuid,NULL,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,true)`,
			[]any{result.ConfigID, result.Region, result.Score, result.Confidence, result.Status,
				result.CalculatedAt, ScoreVersion, result.Observations, result.Components}})
	}
	for key, cur := range current {
		if _, ok := seen[key]; !ok {
			retire = append(retire, cur.id)
		}
	}
	if len(retire) > 0 {
		if _, err := tx.Exec(ctx, "UPDATE config_scores SET is_current=false WHERE id = ANY($1::uuid[])", retire); err != nil {
			return fmt.Errorf("scoring: retire config scores: %w", err)
		}
	}
	if err := flushStatements(ctx, tx, writes); err != nil {
		return fmt.Errorf("scoring: persist config scores: %w", err)
	}
	return nil
}

func syncSourceScores(ctx context.Context, tx pgx.Tx, results []SourceScore) error {
	rows, err := tx.Query(ctx, `
		SELECT id::text, source_id::text, score::float8, status, observations_count, score_version
		FROM source_scores WHERE is_current`)
	if err != nil {
		return fmt.Errorf("scoring: load current source scores: %w", err)
	}
	current := make(map[string]currentScore)
	versions := make(map[string]int)
	for rows.Next() {
		var cur currentScore
		var sourceID string
		var version int
		if err := rows.Scan(&cur.id, &sourceID, &cur.score, &cur.status, &cur.observations, &version); err != nil {
			rows.Close()
			return fmt.Errorf("scoring: scan current source score: %w", err)
		}
		current[sourceID] = cur
		versions[sourceID] = version
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scoring: iterate current source scores: %w", err)
	}
	rows.Close()

	seen := make(map[string]struct{}, len(results))
	retire := make([]string, 0)
	writes := make([]batchStatement, 0, len(results))
	for _, result := range results {
		seen[result.SourceID] = struct{}{}
		cur, exists := current[result.SourceID]
		// A model-version change always starts a new history row.
		if exists && versions[result.SourceID] == SourceScoreVersion &&
			sameOutcome(cur, result.Score, result.Status, result.Observations) {
			writes = append(writes, batchStatement{`
				UPDATE source_scores SET confidence=$2, components=$3::jsonb, calculated_at=$4 WHERE id=$1::uuid`,
				[]any{cur.id, result.Confidence, result.Components, result.CalculatedAt}})
			continue
		}
		if exists {
			retire = append(retire, cur.id)
		}
		writes = append(writes, batchStatement{`
			INSERT INTO source_scores(source_id,score,confidence,status,calculated_at,score_version,observations_count,components,is_current)
			VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8::jsonb,true)`,
			[]any{result.SourceID, result.Score, result.Confidence, result.Status,
				result.CalculatedAt, SourceScoreVersion, result.Observations, result.Components}})
	}
	for sourceID, cur := range current {
		if _, ok := seen[sourceID]; !ok {
			retire = append(retire, cur.id)
		}
	}
	if len(retire) > 0 {
		if _, err := tx.Exec(ctx, "UPDATE source_scores SET is_current=false WHERE id = ANY($1::uuid[])", retire); err != nil {
			return fmt.Errorf("scoring: retire source scores: %w", err)
		}
	}
	if err := flushStatements(ctx, tx, writes); err != nil {
		return fmt.Errorf("scoring: persist source scores: %w", err)
	}
	return nil
}

// PruneHistory deletes non-current score rows older than retention and returns
// how many config and source rows were removed. Current rows are never deleted.
func PruneHistory(ctx context.Context, db *pgxpool.Pool, retention time.Duration) (configRows, sourceRows int64, err error) {
	if db == nil {
		return 0, 0, errors.New("scoring: database is required")
	}
	if retention < 24*time.Hour {
		return 0, 0, errors.New("scoring: history retention must be at least 24 hours")
	}
	seconds := retention.Seconds()
	tag, err := db.Exec(ctx, `DELETE FROM config_scores WHERE NOT is_current AND calculated_at < now() - make_interval(secs => $1)`, seconds)
	if err != nil {
		return 0, 0, fmt.Errorf("scoring: prune config score history: %w", err)
	}
	configRows = tag.RowsAffected()
	tag, err = db.Exec(ctx, `DELETE FROM source_scores WHERE NOT is_current AND calculated_at < now() - make_interval(secs => $1)`, seconds)
	if err != nil {
		return configRows, 0, fmt.Errorf("scoring: prune source score history: %w", err)
	}
	return configRows, tag.RowsAffected(), nil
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
