package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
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

	if err := scoring.Recalculate(ctx, db, now.Add(time.Minute)); err != nil {
		t.Fatalf("second recalculation: %v", err)
	}
	var currentCount, historyCount int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE is_current), count(*)
		FROM config_scores WHERE probe_id IS NULL`).Scan(&currentCount, &historyCount); err != nil {
		t.Fatal(err)
	}
	if currentCount != 3 || historyCount != 6 {
		t.Fatalf("current/history snapshots = %d/%d, want 3/6", currentCount, historyCount)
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
