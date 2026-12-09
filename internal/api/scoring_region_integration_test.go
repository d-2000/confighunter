package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func scoringIntegrationDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := storage.Open(ctx, dsn, 4, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	const integrationLockID int64 = 0x4348494E54454752
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "TRUNCATE jobs, config_scores, source_scores, test_results, test_runs, configs CASCADE"); err != nil {
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(unlockCtx)
		db.Close()
	})
	return db
}

func TestScoringConfigAPIRegionFilter(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	var configID string
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol, fingerprint) VALUES ('vless', 'api-regional-score-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	for _, region := range []string{"external", "iran-vps"} {
		if _, err := db.Exec(ctx, `
			INSERT INTO config_scores(config_id, probe_id, region, score, confidence, status,
				calculated_at, score_version, observations_count, components, is_current)
			VALUES ($1::uuid, NULL, $2, 80, 75, 'scored', now(), 2, 5, '{}'::jsonb, true)`, configID, region); err != nil {
			t.Fatalf("insert %s score: %v", region, err)
		}
	}

	mux := http.NewServeMux()
	(ScoringHandler{DB: db}).Register(mux)

	for _, test := range []struct {
		region string
		want   string
	}{
		{region: "external", want: "external"},
		{region: "iran-vps", want: "iran-vps"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/scoring/configs?region="+test.region, nil)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("region %q status = %d, body=%s", test.region, rec.Code, rec.Body.String())
		}
		var payload struct {
			Items []struct {
				Region string `json:"region"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Items) != 1 || payload.Items[0].Region != test.want {
			t.Fatalf("region %q returned items = %#v", test.region, payload.Items)
		}
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/scoring/configs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("unfiltered status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var all struct {
		Items []struct {
			Region string `json:"region"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 2 {
		t.Fatalf("unfiltered regional score count = %d, want 2", len(all.Items))
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/scoring/configs?region=bad%2Fregion", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid region status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}
