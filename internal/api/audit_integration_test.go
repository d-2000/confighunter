package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func asAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), adminSessionKey{}, auth.Session{Username: "audit-tester"})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func adminCall(t *testing.T, h http.Handler, method, path, body string, want int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

// Every administrative action must be recorded in audit_logs on a real database.
// These statements once failed at prepare time ("could not determine data type of
// parameter") and silently turned working endpoints into HTTP 500s.
func TestAdminActionsWriteAuditRowsOnRealPostgres(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, "TRUNCATE audit_logs, probes, telegram_channels, sources CASCADE"); err != nil {
		t.Fatal(err)
	}
	var configID string
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol, fingerprint) VALUES ('vless','audit-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(BenchmarkHandler{DB: db}).Register(mux)
	(IsolatedBenchmarkHandler{DB: db, Enabled: true}).Register(mux)
	(ProbeHandler{DB: db}).RegisterAdmin(mux)
	(TelegramHandler{DB: db}).RegisterAdmin(mux)
	h := asAdmin(mux)

	adminCall(t, h, http.MethodPost, "/admin/configs/"+configID+"/benchmark", `{"profile":"quick"}`, http.StatusAccepted)
	adminCall(t, h, http.MethodPost, "/admin/configs/"+configID+"/benchmark-isolated", `{}`, http.StatusAccepted)
	probe := adminCall(t, h, http.MethodPost, "/admin/probes", `{"name":"audit-probe","region":"iran-vps"}`, http.StatusCreated)
	probeID, _ := probe["id"].(string)
	if probeID == "" || probe["token"] == "" {
		t.Fatalf("probe response lacks id/token: %v", probe)
	}
	adminCall(t, h, http.MethodDelete, "/admin/probes/"+probeID, "", http.StatusNoContent)
	adminCall(t, h, http.MethodPost, "/admin/telegram/channels", `{"chat_id":-1001999888777,"username":"auditchannel","title":"Audit"}`, http.StatusCreated)
	adminCall(t, h, http.MethodPatch, "/admin/telegram/channels/-1001999888777", `{"enabled":false}`, http.StatusOK)

	for action, key := range map[string]string{
		"benchmark.requested": "profile", "benchmark.isolated_requested": "config_id", "probe.created": "region",
		"probe.revoked": "probe_id", "telegram.channel.added": "username", "telegram.channel.status_changed": "enabled",
	} {
		var actor string
		var meta map[string]any
		if err := db.QueryRow(ctx, "SELECT actor, metadata FROM audit_logs WHERE action=$1", action).Scan(&actor, &meta); err != nil {
			t.Errorf("no audit row for %s: %v", action, err)
			continue
		}
		if actor != "audit-tester" || meta[key] == nil {
			t.Errorf("%s audit row incomplete: actor=%q metadata=%v", action, actor, meta)
		}
	}
	var enabled any
	if err := db.QueryRow(ctx, "SELECT metadata->'enabled' FROM audit_logs WHERE action='telegram.channel.status_changed'").Scan(&enabled); err != nil || enabled != false {
		t.Errorf("boolean metadata must stay a JSON boolean: %v %v", enabled, err)
	}
}

func TestWriteAuditStoresStructuredMetadata(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, "TRUNCATE audit_logs"); err != nil {
		t.Fatal(err)
	}
	if err := writeAudit(ctx, db, "tester", "unit.check", map[string]any{"text": "نمونه", "n": 3, "ok": true, "nested": map[string]any{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := db.QueryRow(ctx, "SELECT metadata FROM audit_logs WHERE action='unit.check'").Scan(&meta); err != nil {
		t.Fatal(err)
	}
	if meta["text"] != "نمونه" || meta["n"].(float64) != 3 || meta["ok"] != true || meta["nested"].(map[string]any)["a"].(float64) != 1 {
		t.Fatalf("metadata round trip failed: %v", meta)
	}
}

// PostgreSQL cannot infer parameter types inside jsonb_build_object, so every
// placeholder used there must carry an explicit cast. This guards against the
// bug being reintroduced anywhere in the code base.
func TestNoUntypedParametersInJSONBuildObject(t *testing.T) {
	call := regexp.MustCompile(`jsonb_build_object\(([^)]*)\)`)
	param := regexp.MustCompile(`\$\d+(::[a-z]+)?`)
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, m := range call.FindAllStringSubmatch(string(data), -1) {
			for _, p := range param.FindAllString(m[1], -1) {
				if !strings.Contains(p, "::") {
					t.Errorf("%s: untyped parameter %s inside jsonb_build_object(%s)", path, p, m[1])
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
