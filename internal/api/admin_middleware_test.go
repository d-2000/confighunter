package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
)

type fakeSessionAuthenticator struct {
	session auth.Session
	err     error
}

func (f fakeSessionAuthenticator) Authenticate(context.Context, string) (auth.Session, error) {
	return f.session, f.err
}

func TestAdminMiddlewareRequiresAuthenticatedSession(t *testing.T) {
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("protected handler was called") }),
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/configs", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestAdminMiddlewareRequiresCSRFOnMutation(t *testing.T) {
	_, digest, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{session: auth.Session{Username: "admin", CSRFHash: digest}}}.Wrap(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if session, ok := AdminSessionFromContext(r.Context()); !ok || session.Username != "admin" {
				t.Fatal("administrator session was not propagated")
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/admin/configs/00000000-0000-4000-8000-000000000001", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestAdminMiddlewareAcceptsBoundCSRFAndRejectsCrossOrigin(t *testing.T) {
	token, digest, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{session: auth.Session{Username: "admin", CSRFHash: digest}}, SecureOrigin: true}.Wrap(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }),
	)
	newRequest := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "https://api.example.test/admin/configs/import", nil)
		req.Host = "api.example.test"
		req.RemoteAddr = "203.0.113.8:1234"
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
		req.Header.Set("X-CSRF-Token", token)
		req.Header.Set("Origin", "https://api.example.test")
		return req
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newRequest())
	if rec.Code != http.StatusNoContent {
		t.Fatalf("valid request status = %d, want %d", rec.Code, http.StatusNoContent)
	}

	crossOrigin := newRequest()
	crossOrigin.Header.Set("Origin", "https://attacker.example")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, crossOrigin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	insecureOrigin := newRequest()
	insecureOrigin.Header.Set("Origin", "http://api.example.test")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, insecureOrigin)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("insecure remote origin status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestAdminMiddlewareAllowsHTTPOnlyForLoopbackSSHForward(t *testing.T) {
	token, digest, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{session: auth.Session{Username: "admin", CSRFHash: digest}}, SecureOrigin: true}.Wrap(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }),
	)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18080/admin/configs/import", strings.NewReader("{}"))
	req.Host = "127.0.0.1:18080"
	req.RemoteAddr = "127.0.0.1:49152"
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
	req.Header.Set("X-CSRF-Token", token)
	req.Header.Set("Origin", "http://127.0.0.1:18080")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("loopback SSH-forward request status = %d, want %d", rec.Code, http.StatusNoContent)
	}

	remotePeer := req.Clone(req.Context())
	remotePeer.RemoteAddr = "203.0.113.8:49152"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, remotePeer)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote peer HTTP request status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	nonLoopbackHost := req.Clone(req.Context())
	nonLoopbackHost.Host = "admin.example.test"
	nonLoopbackHost.Header.Set("Origin", "http://admin.example.test")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, nonLoopbackHost)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback HTTP request status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestAdminMiddlewareAllowsTrustedDockerPeerForLoopbackSSHForward(t *testing.T) {
	token, digest, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	_, trustedPeer, err := net.ParseCIDR("172.18.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	handler := AdminMiddleware{
		Service:          fakeSessionAuthenticator{session: auth.Session{Username: "admin", CSRFHash: digest}},
		SecureOrigin:     true,
		TrustedHTTPPeers: []net.IPNet{*trustedPeer},
	}.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	newRequest := func(peer string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18080/admin/configs/import", strings.NewReader("{}"))
		req.Host = "127.0.0.1:18080"
		req.RemoteAddr = peer
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
		req.Header.Set("X-CSRF-Token", token)
		req.Header.Set("Origin", "http://127.0.0.1:18080")
		return req
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newRequest("172.18.0.1:49152"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("trusted Docker gateway request status = %d, want %d", rec.Code, http.StatusNoContent)
	}

	for _, peer := range []string{"172.18.0.2:49152", "203.0.113.8:49152"} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, newRequest(peer))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("untrusted peer %q status = %d, want %d", peer, rec.Code, http.StatusForbidden)
		}
	}

	missingCSRF := newRequest("172.18.0.1:49152")
	missingCSRF.Header.Del("X-CSRF-Token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, missingCSRF)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("trusted peer without CSRF token status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestAdminMiddlewareRejectsCrossSiteFetchMetadata(t *testing.T) {
	token, digest, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{session: auth.Session{CSRFHash: digest}}}.Wrap(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }),
	)
	req := httptest.NewRequest(http.MethodPost, "/admin/configs/import", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
	req.Header.Set("X-CSRF-Token", token)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestAdminMiddlewareUnavailableWithoutService(t *testing.T) {
	handler := AdminMiddleware{}.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("protected handler was called")
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/configs", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}
