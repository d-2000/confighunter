package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestBenchmarkRoutesAreProtected(t *testing.T) {
	mux := http.NewServeMux()
	(BenchmarkHandler{}).Register(mux)
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/configs/00000000-0000-0000-0000-000000000001/benchmarks", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestBenchmarkHandlerUnavailableWithoutDatabase(t *testing.T) {
	mux := http.NewServeMux()
	(BenchmarkHandler{}).Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/configs/id/benchmarks", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}
