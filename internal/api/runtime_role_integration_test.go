package api

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// runtimePool connects like production does: every connection runs as the
// restricted confighunter_app role instead of the superuser used by migrations.
// Tests that use a superuser cannot notice a missing GRANT.
func runtimePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE confighunter_app")
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestConsoleEndpointsWorkWithRuntimeRolePrivileges(t *testing.T) {
	admin := scoringIntegrationDB(t)
	ctx := context.Background()
	if _, err := admin.Exec(ctx, "TRUNCATE sources, audit_logs, probes CASCADE"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var sourceID string
	if err := admin.QueryRow(ctx, `INSERT INTO sources(source_type, canonical_url, status) VALUES ('web','https://example.org/role.txt','active') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	var tested []string
	for i := 0; i < 3; i++ {
		id := seedMeasured(t, admin, "role-tested-"+string(rune('a'+i)), "vless", "external", 50, 95, now)
		tested = append(tested, id)
		if _, err := admin.Exec(ctx, `INSERT INTO source_config_links(source_id, config_id, first_seen_at, last_seen_at) VALUES ($1::uuid,$2::uuid,$3,$3)`, sourceID, id, now); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		if _, err := admin.Exec(ctx, `INSERT INTO configs(protocol, fingerprint) VALUES ('trojan', $1)`, "role-untested-"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := admin.Exec(ctx, `INSERT INTO configs(protocol, fingerprint, status) VALUES ('trojan','role-disabled','disabled')`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `INSERT INTO audit_logs(actor, action, metadata) VALUES ('scheduler','benchmark.requested','{}'::jsonb)`); err != nil {
		t.Fatal(err)
	}

	rt := runtimePool(t)
	if err := scoring.Recalculate(ctx, rt, now); err != nil {
		t.Fatalf("recalculation as the runtime role: %v", err)
	}
	mux := http.NewServeMux()
	(InsightsHandler{DB: rt}).Register(mux)
	(ScoringHandler{DB: rt}).Register(mux)
	(PendingBenchmarkHandler{DB: rt}).Register(mux)
	h := asAdmin(mux)

	overview := getJSON(t, mux, "/admin/overview", http.StatusOK)
	bench := overview["benchmarks"].(map[string]any)
	if bench["untested_configs"].(float64) != 4 {
		t.Fatalf("untested configs = %v, want 4 (disabled and measured ones excluded)", bench["untested_configs"])
	}
	jobs := overview["jobs"].(map[string]any)
	if _, ok := jobs["oldest_queued_at"]; !ok {
		t.Fatalf("overview lacks queue health: %v", jobs)
	}
	if audit := getJSON(t, mux, "/admin/audit", http.StatusOK)["items"].([]any); len(audit) != 1 {
		t.Fatalf("audit page as runtime role returned %d rows", len(audit))
	}
	getJSON(t, mux, "/admin/sources/health?ids="+sourceID, http.StatusOK)
	getJSON(t, mux, "/admin/configs/insights?ids="+tested[0], http.StatusOK)
	getJSON(t, mux, "/admin/scoring/sources", http.StatusOK)
	getJSON(t, mux, "/admin/scoring/configs?region=external", http.StatusOK)

	out := adminCall(t, h, http.MethodPost, "/admin/benchmarks/run-pending", `{"limit":3}`, http.StatusOK)
	if out["queued"].(float64) != 3 || out["remaining_untested"].(float64) != 1 {
		t.Fatalf("run-pending result wrong: %v", out)
	}
	out = adminCall(t, h, http.MethodPost, "/admin/benchmarks/run-pending", `{}`, http.StatusOK)
	if out["queued"].(float64) != 1 || out["remaining_untested"].(float64) != 0 {
		t.Fatalf("second run-pending must queue only the remaining config: %v", out)
	}
	out = adminCall(t, h, http.MethodPost, "/admin/benchmarks/run-pending", `{}`, http.StatusOK)
	if out["queued"].(float64) != 0 {
		t.Fatalf("nothing should be queued twice: %v", out)
	}
	adminCall(t, h, http.MethodPost, "/admin/benchmarks/run-pending", `{"limit":501}`, http.StatusUnprocessableEntity)

	states := getJSON(t, mux, "/admin/configs/insights?ids="+tested[0], http.StatusOK)["items"].(map[string]any)
	if states[tested[0]].(map[string]any)["benchmark_state"] != nil {
		t.Fatal("a measured config without a pending job has no benchmark state")
	}
	var untestedID string
	if err := admin.QueryRow(ctx, `SELECT payload->>'config_id' FROM jobs WHERE job_type='benchmark_tcp' LIMIT 1`).Scan(&untestedID); err != nil {
		t.Fatal(err)
	}
	queuedState := getJSON(t, mux, "/admin/configs/insights?ids="+untestedID, http.StatusOK)["items"].(map[string]any)
	if queuedState[untestedID].(map[string]any)["benchmark_state"] != "queued" {
		t.Fatalf("a config with a waiting job must report queued: %v", queuedState)
	}

	if n, _, err := scoring.PruneHistory(ctx, rt, 48*time.Hour); err != nil {
		t.Fatalf("history pruning as the runtime role: %v", err)
	} else if n < 0 {
		t.Fatal("impossible row count")
	}
	// The audit log stays append-only for the runtime role.
	if _, err := rt.Exec(ctx, "UPDATE audit_logs SET actor='x'"); err == nil {
		t.Fatal("runtime role must not be able to modify audit rows")
	}
	if _, err := rt.Exec(ctx, "DELETE FROM audit_logs"); err == nil {
		t.Fatal("runtime role must not be able to delete audit rows")
	}
}
