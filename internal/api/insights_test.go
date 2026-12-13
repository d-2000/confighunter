package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestParseIDs(t *testing.T) {
	good := "123e4567-e89b-12d3-a456-426614174000"
	if ids, ok := parseIDs(" "+strings.ToUpper(good)+" , "+good, 5); !ok || len(ids) != 2 || ids[0] != good {
		t.Fatalf("valid ids were not normalized: %v %v", ids, ok)
	}
	for name, raw := range map[string]string{
		"empty":     "",
		"blank":     "   ",
		"not uuid":  "abc",
		"sql":       good + ",1' OR '1'='1",
		"trailing":  good + ",",
		"too many":  good + "," + good + "," + good,
		"injection": good + ";DROP TABLE configs",
	} {
		if _, ok := parseIDs(raw, 2); ok {
			t.Errorf("%s: %q must be rejected", name, raw)
		}
	}
}

func TestInsightsRoutesAreProtectedAndUnavailableWithoutDatabase(t *testing.T) {
	routes := []string{"/admin/overview", "/admin/audit", "/admin/sources/health?ids=x", "/admin/configs/insights?ids=x"}
	m := http.NewServeMux()
	(InsightsHandler{}).Register(m)
	protected := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(m)
	for _, route := range routes {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, route, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d, want 401", route, rec.Code)
		}
		rec = httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without a database = %d, want 503", route, rec.Code)
		}
	}
}
