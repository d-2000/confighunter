package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrustedProxyClientIPUsesForwardedIPOnlyFromTrustedPeer(t *testing.T) {
	_, trusted, _ := net.ParseCIDR("172.33.0.2/32")
	handler := TrustedProxyClientIP([]net.IPNet{*trusted}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.RemoteAddr))
	}))

	trustedReq := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	trustedReq.RemoteAddr = "172.33.0.2:40000"
	trustedReq.Header.Set("X-Forwarded-For", "203.0.113.7")
	trustedRec := httptest.NewRecorder()
	handler.ServeHTTP(trustedRec, trustedReq)
	if got := trustedRec.Body.String(); got != "203.0.113.7:0" {
		t.Fatalf("trusted remote address = %q", got)
	}

	untrustedReq := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	untrustedReq.RemoteAddr = "172.33.0.3:40000"
	untrustedReq.Header.Set("X-Forwarded-For", "203.0.113.7")
	untrustedRec := httptest.NewRecorder()
	handler.ServeHTTP(untrustedRec, untrustedReq)
	if got := untrustedRec.Body.String(); got != "172.33.0.3:40000" {
		t.Fatalf("untrusted remote address = %q", got)
	}
}

func TestTrustedProxyClientIPRejectsForwardedChain(t *testing.T) {
	_, trusted, _ := net.ParseCIDR("172.33.0.2/32")
	handler := TrustedProxyClientIP([]net.IPNet{*trusted}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.RemoteAddr))
	}))
	req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	req.RemoteAddr = "172.33.0.2:40000"
	req.Header.Set("X-Forwarded-For", "203.0.113.7, 192.0.2.1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if got := rec.Body.String(); got != "172.33.0.2:40000" {
		t.Fatalf("remote address = %q, want proxy peer", got)
	}
}
