package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestConfigManagerRoutesAreProtected(t *testing.T) {
	adminMux := http.NewServeMux()
	(ConfigHandler{}).Register(adminMux)
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(adminMux)
	tests := []struct {
		method string
		target string
	}{
		{method: http.MethodGet, target: "/admin/configs"},
		{method: http.MethodGet, target: "/admin/configs/00000000-0000-0000-0000-000000000001/versions"},
		{method: http.MethodGet, target: "/admin/configs/00000000-0000-0000-0000-000000000001/versions/00000000-0000-0000-0000-000000000002/download"},
		{method: http.MethodPost, target: "/admin/configs/export"},
	}
	for _, test := range tests {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(test.method, test.target, strings.NewReader(`{"config_ids":["00000000-0000-0000-0000-000000000001"]}`))
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status = %d, want %d", test.method, test.target, rec.Code, http.StatusUnauthorized)
		}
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

func TestConfigExportRoutesUnavailableWithoutExportService(t *testing.T) {
	mux := http.NewServeMux()
	(ConfigHandler{}).Register(mux)
	for _, test := range []struct {
		method string
		target string
		body   string
	}{
		{method: http.MethodGet, target: "/admin/configs/00000000-0000-0000-0000-000000000001/versions"},
		{method: http.MethodGet, target: "/admin/configs/00000000-0000-0000-0000-000000000001/versions/00000000-0000-0000-0000-000000000002/download"},
		{method: http.MethodPost, target: "/admin/configs/export", body: `{"config_ids":[]}`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(test.method, test.target, strings.NewReader(test.body))
		if test.method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s status = %d, want %d", test.method, test.target, rec.Code, http.StatusServiceUnavailable)
		}
	}
}
