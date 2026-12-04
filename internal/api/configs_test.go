package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestConfigManagerRoutesAreProtected(t *testing.T) {
	adminMux := http.NewServeMux()
	(ConfigHandler{}).Register(adminMux)
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(adminMux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/configs", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestConfigHandlerUnavailableWithoutManager(t *testing.T) {
	mux := http.NewServeMux()
	(ConfigHandler{}).Register(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/configs", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

