package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
	"github.com/jackc/pgx/v5/pgxpool"
)

func getJSON(t *testing.T, m *http.ServeMux, path string, want int) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != want {
		t.Fatalf("GET %s = %d, want %d: %s", path, rec.Code, want, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s returned invalid JSON: %v", path, err)
	}
	return body
}

func seedMeasured(t *testing.T, db *pgxpool.Pool, fingerprint, protocol, region string, latency, reliability float64, now time.Time) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := db.QueryRow(ctx, `INSERT INTO configs(protocol, fingerprint, display_name) VALUES ($1, $2, $3) RETURNING id::text`,
		protocol, fingerprint, "cfg "+fingerprint).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < scoring.MinimumObservations; i++ {
		var run string
		at := now.Add(-time.Duration(i) * time.Minute)
		if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
			VALUES ($1::uuid, 'quick', 'tcp-connect-v1', $2, $2, 'succeeded', $3) RETURNING id::text`, id, at, region).Scan(&run); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO test_results(run_id, config_id, stage, status, latency_ms, jitter_ms, measured_at, sample_count, success_count, reliability_pct)
			VALUES ($1::uuid, $2::uuid, 'tcp_connect', 'success', $3, 4, $4, 4, 4, $5)`, run, id, latency, at, reliability); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestInsightsEndpointsReportRealState(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, "TRUNCATE sources, audit_logs CASCADE"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	var goodSource, quietSource string
	if err := db.QueryRow(ctx, `INSERT INTO sources(source_type, canonical_url, status, display_name) VALUES ('web','https://example.org/good.txt','active','Good feed') RETURNING id::text`).Scan(&goodSource); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO sources(source_type, canonical_url, status, consecutive_failures) VALUES ('web','https://example.org/quiet.txt','pending',2) RETURNING id::text`).Scan(&quietSource); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := db.Exec(ctx, `INSERT INTO source_snapshots(source_id, fetched_at, fetch_status) VALUES ($1::uuid, $2, 'success')`, goodSource, now.Add(-time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO source_snapshots(source_id, fetched_at, fetch_status, error_code) VALUES ($1::uuid, $2, 'network_error', 'dns_failed')`, quietSource, now); err != nil {
		t.Fatal(err)
	}

	var configIDs []string
	for i := 0; i < 3; i++ {
		id := seedMeasured(t, db, fmt.Sprintf("insight-%d", i), []string{"vless", "trojan", "vmess"}[i], "iran-vps", float64(40+i*30), 100-float64(i*10), now)
		configIDs = append(configIDs, id)
		if _, err := db.Exec(ctx, `INSERT INTO source_config_links(source_id, config_id, first_seen_at, last_seen_at) VALUES ($1::uuid, $2::uuid, $3, $3)`, goodSource, id, now); err != nil {
			t.Fatal(err)
		}
	}
	// A disabled config must never appear among the top configs.
	disabled := seedMeasured(t, db, "insight-disabled", "vless", "iran-vps", 5, 100, now)
	if _, err := db.Exec(ctx, `UPDATE configs SET status='disabled' WHERE id=$1::uuid`, disabled); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO jobs(job_type, status, queue_name, dedupe_key, max_attempts) VALUES ('collect_source','failed','collector','insight-failed',3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO audit_logs(actor, action, metadata) VALUES ('scheduler','benchmark.requested','{"profile":"quick"}'::jsonb), ('admin','source.created','{}'::jsonb)`); err != nil {
		t.Fatal(err)
	}
	if err := scoring.Recalculate(ctx, db, now); err != nil {
		t.Fatal(err)
	}

	m := http.NewServeMux()
	(InsightsHandler{DB: db}).Register(m)
	(ScoringHandler{DB: db}).Register(m)

	overview := getJSON(t, m, "/admin/overview", http.StatusOK)
	sources := overview["sources"].(map[string]any)
	if sources["total"].(float64) != 2 || sources["by_status"].(map[string]any)["active"].(float64) != 1 {
		t.Fatalf("source counts wrong: %v", sources)
	}
	if overview["configs"].(map[string]any)["total"].(float64) != 4 {
		t.Fatalf("config total wrong: %v", overview["configs"])
	}
	if jobs := overview["jobs"].(map[string]any); jobs["failed_24h"].(float64) != 1 {
		t.Fatalf("failed jobs wrong: %v", jobs)
	}
	bench := overview["benchmarks"].(map[string]any)
	if bench["tcp_results_24h"].(float64) != 12 || len(bench["hourly"].([]any)) != 24 || bench["tcp_success_rate_24h"] == nil {
		t.Fatalf("benchmark summary wrong: %v", bench)
	}
	if overview["scheduler"].(map[string]any)["last_activity_at"] == nil {
		t.Fatal("scheduler activity must be derived from scheduler audit events")
	}
	topConfigs := overview["top_configs"].([]any)
	if len(topConfigs) != 3 {
		t.Fatalf("top configs = %d, want 3 (disabled excluded)", len(topConfigs))
	}
	for _, raw := range topConfigs {
		item := raw.(map[string]any)
		if item["id"] == disabled {
			t.Fatal("disabled config appeared in top configs")
		}
		if item["region"] != "iran-vps" || item["median_latency_ms"] == nil {
			t.Fatalf("top config row incomplete: %v", item)
		}
	}
	if first := topConfigs[0].(map[string]any); first["protocol"] != "vless" {
		t.Fatalf("best config should be the fastest, most reliable one: %v", first)
	}

	idList := configIDs[0] + "," + configIDs[1]
	insights := getJSON(t, m, "/admin/configs/insights?ids="+idList, http.StatusOK)["items"].(map[string]any)
	entry := insights[configIDs[0]].(map[string]any)
	if entry["source_count"].(float64) != 1 || entry["last_measured_at"] == nil {
		t.Fatalf("config insight wrong: %v", entry)
	}
	regions := entry["regions"].([]any)
	if len(regions) != 1 || regions[0].(map[string]any)["region"] != "iran-vps" {
		t.Fatalf("config regions wrong: %v", regions)
	}
	if _, leaked := insights[configIDs[2]]; leaked {
		t.Fatal("config outside the requested ids was returned")
	}

	health := getJSON(t, m, "/admin/sources/health?ids="+goodSource+","+quietSource, http.StatusOK)["items"].(map[string]any)
	good, quiet := health[goodSource].(map[string]any), health[quietSource].(map[string]any)
	if good["config_count"].(float64) != 3 || good["fetch_success_rate_30d"].(float64) != 100 {
		t.Fatalf("good source health wrong: %v", good)
	}
	if quiet["consecutive_failures"].(float64) != 2 || quiet["last_error_code"] != "dns_failed" || quiet["fetch_success_rate_30d"].(float64) != 0 {
		t.Fatalf("failing source health wrong: %v", quiet)
	}

	audit := getJSON(t, m, "/admin/audit?limit=10", http.StatusOK)["items"].([]any)
	if len(audit) != 2 {
		t.Fatalf("audit items = %d, want 2", len(audit))
	}
	onlyScheduler := getJSON(t, m, "/admin/audit?actor=scheduler", http.StatusOK)["items"].([]any)
	if len(onlyScheduler) != 1 || onlyScheduler[0].(map[string]any)["actor"] != "scheduler" {
		t.Fatalf("actor filter wrong: %v", onlyScheduler)
	}

	scores := getJSON(t, m, "/admin/scoring/configs?region=iran-vps&ids="+configIDs[1], http.StatusOK)["items"].([]any)
	if len(scores) != 1 {
		t.Fatalf("ids filter returned %d rows, want 1", len(scores))
	}
	row := scores[0].(map[string]any)
	if row["protocol"] != "trojan" || row["display_name"] != "cfg insight-1" || row["config_status"] == "" {
		t.Fatalf("config score row lacks display fields: %v", row)
	}
	srcScores := getJSON(t, m, "/admin/scoring/sources", http.StatusOK)["items"].([]any)
	if len(srcScores) == 0 || srcScores[0].(map[string]any)["name"] == "" || srcScores[0].(map[string]any)["url"] == "" {
		t.Fatalf("source score rows lack display fields: %v", srcScores)
	}

	for _, bad := range []string{
		"/admin/configs/insights", "/admin/configs/insights?ids=nope", "/admin/sources/health?ids=1,2",
		"/admin/audit?limit=0", "/admin/audit?limit=101", "/admin/audit?offset=-1", "/admin/scoring/configs?ids=x",
	} {
		getJSON(t, m, bad, http.StatusBadRequest)
	}
}
