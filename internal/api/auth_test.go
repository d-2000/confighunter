package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.Header.Set("Content-Type", "text/plain")
	if requireJSON(rec, req) {
		t.Fatal("non-JSON request was accepted")
	}
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnsupportedMediaType)
	}
}

func TestRequireJSONRejectsCrossOrigin(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.Host = "api.example.test"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://attacker.example")
	if requireJSON(rec, req) {
		t.Fatal("cross-origin request was accepted")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestOriginHost(t *testing.T) {
	if got := originHost("https://api.example.test/path"); got != "api.example.test" {
		t.Fatalf("originHost() = %q", got)
	}
	if got := originHost("null"); got != "" {
		t.Fatalf("opaque origin host = %q, want empty", got)
	}
}

func TestAuthRoutesUnavailableWithoutService(t *testing.T) {
	mux := http.NewServeMux()
	(AuthHandler{}).Register(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}
