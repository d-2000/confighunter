package pipeline

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRegionalScoringKeepsObservationsAndHistorySeparate(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	var configID, emptyConfigID string
	if err := db.QueryRow(ctx, `INSERT INTO configs(protocol, fingerprint) VALUES ('vless', 'regional-score-fixture') RETURNING id::text`).Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO configs(protocol, fingerprint) VALUES ('vless', 'regional-score-empty-fixture') RETURNING id::text`).Scan(&emptyConfigID); err != nil {
		t.Fatal(err)
	}

	for _, region := range []string{"external", "iran-vps"} {
		for i := 0; i < scoring.MinimumObservations; i++ {
			var runID string
			if err := db.QueryRow(ctx, `
				INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
				VALUES ($1::uuid, 'quick', 'tcp-connect', $2, $2, 'succeeded', $3)
				RETURNING id::text`, configID, now.Add(time.Duration(i)*time.Second), region).Scan(&runID); err != nil {
				t.Fatalf("insert %s test run: %v", region, err)
			}

			latency, reliability := 20.0, 100.0
			if region == "iran-vps" {
				latency, reliability = 400, 50
			}
			if _, err := db.Exec(ctx, `
				INSERT INTO test_results(run_id, config_id, stage, status, latency_ms, jitter_ms, measured_at,
					sample_count, success_count, reliability_pct)
				VALUES ($1::uuid, $2::uuid, 'tcp_connect', 'success', $3, 5, $4, 1, 1, $5)`,
				runID, configID, latency, now.Add(time.Duration(i)*time.Second), reliability); err != nil {
				t.Fatalf("insert %s test result: %v", region, err)
			}
		}
	}

	if err := scoring.Recalculate(ctx, db, now); err != nil {
		t.Fatalf("first recalculation: %v", err)
	}

	rows, err := db.Query(ctx, `
		SELECT region, score::float8, status, observations_count, score_version
		FROM config_scores
		WHERE config_id=$1::uuid AND is_current AND probe_id IS NULL
		ORDER BY region`, configID)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]struct {
		score        float64
		status       string
		observations int
		version      int
	})
	for rows.Next() {
		var region string
		var item struct {
			score        float64
			status       string
			observations int
			version      int
		}
		if err := rows.Scan(&region, &item.score, &item.status, &item.observations, &item.version); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		got[region] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()

	for _, region := range []string{"external", "iran-vps"} {
		item, ok := got[region]
		if !ok {
			t.Fatalf("missing current score for region %q: %#v", region, got)
		}
		if item.status != "scored" || item.observations != scoring.MinimumObservations || item.version != scoring.ScoreVersion {
			t.Fatalf("%s score metadata = %#v", region, item)
		}
	}
	if got["external"].score <= got["iran-vps"].score {
		t.Fatalf("regional scores appear mixed or unexpected: external=%v iran-vps=%v", got["external"].score, got["iran-vps"].score)
	}
	if len(got) != 2 {
		t.Fatalf("current regional score count = %d, want 2", len(got))
	}

	var globalStatus string
	var globalCount int
	if err := db.QueryRow(ctx, `
		SELECT status, observations_count FROM config_scores
		WHERE config_id=$1::uuid AND region='global' AND is_current AND probe_id IS NULL`, emptyConfigID).
		Scan(&globalStatus, &globalCount); err != nil {
		t.Fatalf("read no-observation fallback: %v", err)
	}
	if globalStatus != "insufficient_data" || globalCount != 0 {
		t.Fatalf("no-observation fallback = %s/%d, want insufficient_data/0", globalStatus, globalCount)
	}

	// An unchanged recalculation refreshes the current rows in place: history
	// must not grow with configs x regions x recalculations.
	later := now.Add(time.Minute)
	if err := scoring.Recalculate(ctx, db, later); err != nil {
		t.Fatalf("second recalculation: %v", err)
	}
	var currentCount, historyCount int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE is_current), count(*)
		FROM config_scores WHERE probe_id IS NULL`).Scan(&currentCount, &historyCount); err != nil {
		t.Fatal(err)
	}
	if currentCount != 3 || historyCount != 3 {
		t.Fatalf("unchanged recalculation current/history = %d/%d, want 3/3", currentCount, historyCount)
	}
	var refreshed int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FROM config_scores
		WHERE is_current AND probe_id IS NULL AND calculated_at = $1`, later).Scan(&refreshed); err != nil {
		t.Fatal(err)
	}
	if refreshed != 3 {
		t.Fatalf("in-place refresh updated %d current rows, want 3", refreshed)
	}

	// A new observation changes the outcome, so the old row becomes history.
	var runID string
	if err := db.QueryRow(ctx, `
		INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
		VALUES ($1::uuid, 'quick', 'tcp-connect', $2, $2, 'succeeded', 'external')
		RETURNING id::text`, configID, later).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO test_results(run_id, config_id, stage, status, latency_ms, jitter_ms, measured_at,
			sample_count, success_count, reliability_pct)
		VALUES ($1::uuid, $2::uuid, 'tcp_connect', 'success', 20, 5, $3, 1, 1, 100)`, runID, configID, later); err != nil {
		t.Fatal(err)
	}
	if err := scoring.Recalculate(ctx, db, later.Add(time.Minute)); err != nil {
		t.Fatalf("third recalculation: %v", err)
	}
	if err := db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE is_current), count(*)
		FROM config_scores WHERE probe_id IS NULL`).Scan(&currentCount, &historyCount); err != nil {
		t.Fatal(err)
	}
	if currentCount != 3 || historyCount != 4 {
		t.Fatalf("changed recalculation current/history = %d/%d, want 3/4", currentCount, historyCount)
	}
}

func TestRegionalScoringMigrationRejectsMalformedRegion(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()

	_, err := db.Exec(ctx, `
		INSERT INTO test_runs(profile, engine, started_at, status, region)
		VALUES ('quick', 'tcp-connect', now(), 'queued', 'Iran/VPS')`)
	if err == nil {
		t.Fatal("migration accepted a region containing uppercase letters and slash")
	}

	var runID string
	if err := db.QueryRow(ctx, `
		INSERT INTO test_runs(profile, engine, started_at, status, region)
		VALUES ('quick', 'tcp-connect', now(), 'queued', 'iran-vps')
		RETURNING id::text`).Scan(&runID); err != nil {
		t.Fatalf("migration rejected valid region label: %v", err)
	}
	if runID == "" {
		t.Fatal("valid region insert returned empty run ID")
	}
}

// seedScoredConfig creates a config with MinimumObservations successful runs in
// one region and returns its id.
func seedScoredConfig(t *testing.T, db *pgxpool.Pool, fingerprint, region string, latency, reliability float64, now time.Time) string {
	t.Helper()
	ctx := context.Background()
	var configID string
	if err := db.QueryRow(ctx, `INSERT INTO configs(protocol, fingerprint) VALUES ('vless', $1) RETURNING id::text`, fingerprint).Scan(&configID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < scoring.MinimumObservations; i++ {
		var runID string
		at := now.Add(time.Duration(i) * time.Second)
		if err := db.QueryRow(ctx, `
			INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
			VALUES ($1::uuid, 'quick', 'tcp-connect', $2, $2, 'succeeded', $3) RETURNING id::text`, configID, at, region).Scan(&runID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `
			INSERT INTO test_results(run_id, config_id, stage, status, latency_ms, jitter_ms, measured_at,
				sample_count, success_count, reliability_pct)
			VALUES ($1::uuid, $2::uuid, 'tcp_connect', 'success', $3, 5, $4, 4, 4, $5)`, runID, configID, latency, at, reliability); err != nil {
			t.Fatal(err)
		}
	}
	return configID
}

func seedSourceWithFetches(t *testing.T, db *pgxpool.Pool, url string, now time.Time) string {
	t.Helper()
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources(source_type, canonical_url, status) VALUES ('web', $1, 'active') RETURNING id::text`, url).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < scoring.MinimumObservations; i++ {
		if _, err := db.Exec(ctx, `INSERT INTO source_snapshots(source_id, fetched_at, fetch_status) VALUES ($1::uuid, $2, 'success')`,
			sourceID, now.Add(-time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	return sourceID
}

func linkConfig(t *testing.T, db *pgxpool.Pool, sourceID, configID string, firstSeen time.Time) {
	t.Helper()
	if _, err := db.Exec(context.Background(), `
		INSERT INTO source_config_links(source_id, config_id, first_seen_at, last_seen_at)
		VALUES ($1::uuid, $2::uuid, $3, $3)`, sourceID, configID, firstSeen); err != nil {
		t.Fatal(err)
	}
}

func TestSourceScoreReflectsConfigQualityAndOriginality(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	goodSource := seedSourceWithFetches(t, db, "https://example.org/good.txt", now)
	junkSource := seedSourceWithFetches(t, db, "https://example.org/junk.txt", now)
	untestedSource := seedSourceWithFetches(t, db, "https://example.org/untested.txt", now)

	for i := 0; i < 4; i++ {
		good := seedScoredConfig(t, db, fmt.Sprintf("quality-good-%d", i), "external", 40, 100, now)
		linkConfig(t, db, goodSource, good, now.Add(-time.Hour))
		// The junk source republishes the first good config later, so it is not
		// the original publisher of that one.
		if i == 0 {
			linkConfig(t, db, junkSource, good, now)
		}
		junk := seedScoredConfig(t, db, fmt.Sprintf("quality-junk-%d", i), "external", 900, 10, now)
		linkConfig(t, db, junkSource, junk, now.Add(-2*time.Hour))
	}
	// Configs that were never measured must not earn the source a score.
	for i := 0; i < 5; i++ {
		var configID string
		if err := db.QueryRow(ctx, `INSERT INTO configs(protocol, fingerprint) VALUES ('vless', $1) RETURNING id::text`,
			fmt.Sprintf("quality-untested-%d", i)).Scan(&configID); err != nil {
			t.Fatal(err)
		}
		linkConfig(t, db, untestedSource, configID, now)
	}

	if err := scoring.Recalculate(ctx, db, now); err != nil {
		t.Fatal(err)
	}

	type sourceRow struct {
		score      *float64
		status     string
		version    int
		original   float64
		testedConf float64
	}
	read := func(id string) sourceRow {
		var r sourceRow
		var components map[string]any
		if err := db.QueryRow(ctx, `
			SELECT score::float8, status, score_version, components
			FROM source_scores WHERE source_id=$1::uuid AND is_current`, id).Scan(&r.score, &r.status, &r.version, &components); err != nil {
			t.Fatalf("read source score: %v", err)
		}
		r.original, _ = components["originality_score"].(float64)
		r.testedConf, _ = components["tested_configs"].(float64)
		return r
	}
	good, junk, untested := read(goodSource), read(junkSource), read(untestedSource)

	if good.status != "scored" || junk.status != "scored" || good.score == nil || junk.score == nil {
		t.Fatalf("tested sources must be scored: good=%+v junk=%+v", good, junk)
	}
	if *good.score <= *junk.score {
		t.Fatalf("a source whose configs work must outrank one with dead configs: good=%v junk=%v", *good.score, *junk.score)
	}
	if good.version != scoring.SourceScoreVersion {
		t.Fatalf("source score version = %d, want %d", good.version, scoring.SourceScoreVersion)
	}
	if good.original != 100 {
		t.Fatalf("good source published everything first: originality = %v, want 100", good.original)
	}
	if junk.original != 80 {
		t.Fatalf("junk source republished 1 of its 5 configs: originality = %v, want 80", junk.original)
	}
	if untested.status != "insufficient_data" || untested.score != nil {
		t.Fatalf("a source without tested configs must stay insufficient_data: %+v", untested)
	}
}

func TestSourceScoreUsesIranRegionWhenAvailable(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	sourceID := seedSourceWithFetches(t, db, "https://example.org/region.txt", now)
	for i := 0; i < 3; i++ {
		id := seedScoredConfig(t, db, fmt.Sprintf("region-pref-%d", i), "external", 20, 100, now)
		// The same config is dead when measured from Iran.
		for j := 0; j < scoring.MinimumObservations; j++ {
			var runID string
			at := now.Add(time.Duration(j) * time.Second)
			if err := db.QueryRow(ctx, `
				INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
				VALUES ($1::uuid, 'quick', 'tcp-connect', $2, $2, 'succeeded', 'iran-vps') RETURNING id::text`, id, at).Scan(&runID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `
				INSERT INTO test_results(run_id, config_id, stage, status, latency_ms, jitter_ms, measured_at,
					sample_count, success_count, reliability_pct)
				VALUES ($1::uuid, $2::uuid, 'tcp_connect', 'success', 1500, 300, $3, 4, 1, 25)`, runID, id, at); err != nil {
				t.Fatal(err)
			}
		}
		linkConfig(t, db, sourceID, id, now)
	}
	if err := scoring.Recalculate(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	var quality float64
	if err := db.QueryRow(ctx, `
		SELECT (components->>'config_quality_score')::float8 FROM source_scores
		WHERE source_id=$1::uuid AND is_current`, sourceID).Scan(&quality); err != nil {
		t.Fatal(err)
	}
	if quality > 40 {
		t.Fatalf("source quality = %v: Iran-region results must override the external ones", quality)
	}
}

func TestPruneHistoryKeepsCurrentRows(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	configID := seedScoredConfig(t, db, "prune-fixture", "external", 20, 100, now)
	if err := scoring.Recalculate(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	// Age one retired row and one current row far past the retention window.
	if _, err := db.Exec(ctx, `
		INSERT INTO config_scores(config_id, probe_id, region, score, confidence, status, calculated_at, score_version, observations_count, components, is_current)
		VALUES ($1::uuid, NULL, 'external', 10, 10, 'scored', now() - interval '200 days', 2, 3, '{}'::jsonb, false)`, configID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE config_scores SET calculated_at = now() - interval '200 days' WHERE config_id=$1::uuid AND is_current`, configID); err != nil {
		t.Fatal(err)
	}
	removed, _, err := scoring.PruneHistory(ctx, db, 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if removed < 1 {
		t.Fatalf("expected at least the retired row to be pruned, removed=%d", removed)
	}
	var current int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM config_scores WHERE config_id=$1::uuid AND is_current`, configID).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != 1 {
		t.Fatalf("current rows must survive pruning, got %d", current)
	}
	if _, _, err := scoring.PruneHistory(ctx, db, time.Hour); err == nil {
		t.Fatal("a retention under 24h must be rejected")
	}
}
