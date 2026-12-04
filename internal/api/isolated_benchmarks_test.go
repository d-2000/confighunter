package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestIsolatedBenchmarkRouteIsProtected(t *testing.T) {
	mux := http.NewServeMux()
	(IsolatedBenchmarkHandler{}).Register(mux)
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/configs/00000000-0000-0000-0000-000000000001/benchmark-isolated", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestIsolatedBenchmarkHandlerUnavailableWithoutDatabase(t *testing.T) {
	mux := http.NewServeMux()
	(IsolatedBenchmarkHandler{Enabled: true}).Register(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/configs/00000000-0000-0000-0000-000000000001/benchmark-isolated", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}
