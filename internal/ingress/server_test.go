package ingress

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestChallengeHandlerServesOnlyExactTokens(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token_123"), []byte("challenge-response"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Config{
		ControlAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0",
		UpstreamURL: "http://127.0.0.1:8080", Webroot: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.challengeHandler()
	for _, tc := range []struct {
		path string
		want int
		body string
	}{
		{"/.well-known/acme-challenge/token_123", http.StatusOK, "challenge-response"},
		{"/", http.StatusNotFound, ""},
		{"/.well-known/acme-challenge/missing", http.StatusNotFound, ""},
		{"/.well-known/acme-challenge/../token_123", http.StatusNotFound, ""},
		{"/.well-known/acme-challenge/a/b", http.StatusNotFound, ""},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want || rec.Body.String() != tc.body {
			t.Errorf("%s: got status %d body %q, want %d %q", tc.path, rec.Code, rec.Body.String(), tc.want, tc.body)
		}
	}
}

func TestReverseProxyOverwritesForwardedHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotHost, gotFor, gotProto string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotHost = r.Host
		gotFor = r.Header.Get("X-Forwarded-For")
		gotProto = r.Header.Get("X-Forwarded-Proto")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	s, err := NewServer(Config{
		ControlAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0",
		UpstreamURL: upstream.URL, Webroot: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://37.221.114.12/admin/settings", nil)
	req.RemoteAddr = "203.0.113.7:4567"
	req.Host = "37.221.114.12"
	req.Header.Set("X-Forwarded-For", "192.0.2.99")
	req.Header.Set("X-Forwarded-Proto", "http")
	rec := httptest.NewRecorder()
	s.reverseProxy().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotHost != "37.221.114.12" || gotFor != "203.0.113.7" || gotProto != "https" {
		t.Fatalf("forwarded values = host %q, for %q, proto %q", gotHost, gotFor, gotProto)
	}
}

func TestEnableRequiresHeartbeatAndTrustedCertificate(t *testing.T) {
	s, err := NewServer(Config{
		ControlAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0",
		UpstreamURL: "http://127.0.0.1:8080", Webroot: t.TempDir(),
		PublicIP: "203.0.113.10", CertFile: filepath.Join(t.TempDir(), "missing.pem"),
		KeyFile: filepath.Join(t.TempDir(), "missing.key"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Enable(); err == nil {
		t.Fatal("Enable() without heartbeat should fail")
	}
	s.mu.Lock()
	s.lastHeartbeat = time.Now()
	s.mu.Unlock()
	if err := s.Enable(); err == nil {
		t.Fatal("Enable() without a valid certificate should fail")
	}
	if s.Status().Enabled {
		t.Fatal("ingress must remain disabled when certificate validation fails")
	}
}

func TestNewServerRejectsInvalidPublicIP(t *testing.T) {
	_, err := NewServer(Config{
		ControlAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0",
		UpstreamURL: "http://127.0.0.1:8080", Webroot: t.TempDir(), PublicIP: "example.com",
	})
	if err == nil {
		t.Fatal("expected invalid public IP to be rejected")
	}
}

func TestRemoteIPSupportsIPv6(t *testing.T) {
	if got := remoteIP(net.JoinHostPort("2001:db8::1", "443")); got != "2001:db8::1" {
		t.Fatalf("remoteIP = %q", got)
	}
}

func TestDisableStopsAcceptingAndDrainsCurrentRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	s := &Server{enabled: true, listener: listener, tlsServer: server}
	go func() { _ = server.Serve(listener) }()

	responseCh := make(chan *http.Response, 1)
	errorCh := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			errorCh <- err
			return
		}
		responseCh <- resp
	}()
	select {
	case <-started:
	case err := <-errorCh:
		t.Fatalf("request failed before handler started: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	if err := s.Disable(); err != nil {
		t.Fatalf("Disable() error = %v", err)
	}
	if _, err := net.DialTimeout("tcp", listener.Addr().String(), 100*time.Millisecond); err == nil {
		t.Fatal("listener still accepts new connections after Disable")
	}
	time.Sleep(300 * time.Millisecond)
	close(release)

	select {
	case err := <-errorCh:
		t.Fatalf("in-flight request was interrupted: %v", err)
	case resp := <-responseCh:
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("response status = %d, want 204", resp.StatusCode)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight request did not finish")
	}
}
