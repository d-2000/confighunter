package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

func TestJobRoutesAreProtected(t *testing.T) {
	m := http.NewServeMux()
	(JobHandler{}).Register(m)
	h := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(m)
	r := httptest.NewRecorder()
	q := httptest.NewRequest(http.MethodGet, "/admin/jobs", nil)
	q.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	h.ServeHTTP(r, q)
	if r.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", r.Code)
	}
}

func TestJobHandlerUnavailable(t *testing.T) {
	m := http.NewServeMux()
	(JobHandler{}).Register(m)
	r := httptest.NewRecorder()
	m.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/admin/jobs", nil))
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", r.Code)
	}
}
