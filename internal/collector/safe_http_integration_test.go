package collector

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"errors"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"compress/gzip"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingAudit struct {
	mu     sync.Mutex
	events []AuditEvent
}

func (r *recordingAudit) Record(_ context.Context, event AuditEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	return nil
}

func (r *recordingAudit) snapshot() []AuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]AuditEvent(nil), r.events...)
}

func testCertificate(t *testing.T, names ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: names[0]},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              names,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certDER := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certDER, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	cert.Leaf = parsed
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return cert, roots
}

func TestFetcherIntegrationTLSHostSNIAndRedirect(t *testing.T) {
	const sourceHost = "source.example.com"
	const redirectHost = "redirect.example.com"
	cert, roots := testCertificate(t, sourceHost, redirectHost)

	var mu sync.Mutex
	var sniNames, hostHeaders []string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hostHeaders = append(hostHeaders, r.Host)
		mu.Unlock()
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "https://"+redirectHost+"/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "integration-ok")
	}))
	server.TLS = &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			sniNames = append(sniNames, hello.ServerName)
			mu.Unlock()
			return &cert, nil
		},
	}
	server.StartTLS()
	defer server.Close()

	resolver := resolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || (host != sourceHost+"." && host != redirectHost+".") {
			t.Fatalf("unexpected DNS lookup network=%q host=%q", network, host)
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	})
	var dialMu sync.Mutex
	var dialAddresses []string
	dialer := dialerFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
		dialMu.Lock()
		dialAddresses = append(dialAddresses, address)
		dialMu.Unlock()
		// Test-only socket routing: prove the production dialer supplies the
		// validated public IP, while this harness routes that socket to localhost.
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	})
	client := newSafeHTTPClient(resolver, dialer)
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig.RootCAs = roots
	logger := &recordingAudit{}
	fetcher := &Fetcher{
		client:  client,
		limiter: NewSourceLimiter(2, 0),
		audit:   logger,
	}

	result, err := fetcher.Fetch(context.Background(), "source-123", "https://"+sourceHost+"/start", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Body) != "integration-ok" || result.StatusCode != http.StatusOK {
		t.Fatalf("unexpected fetch result: status=%d body=%q", result.StatusCode, result.Body)
	}
	if result.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("content type = %q", result.ContentType)
	}

	mu.Lock()
	gotSNI := append([]string(nil), sniNames...)
	gotHosts := append([]string(nil), hostHeaders...)
	mu.Unlock()
	if !containsString(gotSNI, sourceHost) || !containsString(gotSNI, redirectHost) {
		t.Fatalf("TLS SNI names = %v; want both redirect hosts", gotSNI)
	}
	if !containsString(gotHosts, sourceHost) || !containsString(gotHosts, redirectHost) {
		t.Fatalf("HTTP Host headers = %v; want both redirect hosts", gotHosts)
	}
	dialMu.Lock()
	gotDials := append([]string(nil), dialAddresses...)
	dialMu.Unlock()
	if len(gotDials) < 2 {
		t.Fatalf("dial calls = %v; want separate pinned connections for both hosts", gotDials)
	}
	for _, address := range gotDials {
		if address != "1.1.1.1:443" {
			t.Fatalf("dial target = %q; want validated pinned IP", address)
		}
	}
	events := logger.snapshot()
	if len(events) != 2 || events[0].Type != "fetch_started" || events[1].Type != "fetch_succeeded" {
		t.Fatalf("audit events = %+v", events)
	}
	for _, event := range events {
		if event.Host != sourceHost || strings.Contains(event.Host, "/") {
			t.Fatalf("audit event leaked URL data: %+v", event)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestFetcherRejectsUnsupportedContentType(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/octet-stream"}},
			Body:       io.NopCloser(strings.NewReader("binary")),
		}, nil
	})}
	fetcher := &Fetcher{client: client, limiter: NewSourceLimiter(1, 0), audit: discardAuditLogger{}}
	_, err := fetcher.Fetch(context.Background(), "source-a", "https://source.example.com/file", 1024)
	if err == nil || !strings.Contains(err.Error(), ErrUnsupportedContentType.Error()) {
		t.Fatalf("error = %v; want unsupported content type", err)
	}
}

func TestFetcherAcceptsBoundedGzipAndRejectsExpansionBomb(t *testing.T) {
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, _ = zw.Write([]byte("small-config-payload"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	decoded, err := readBoundedDecodedBody(bytes.NewReader(compressed.Bytes()), "gzip", 1024)
	if err != nil || string(decoded) != "small-config-payload" {
		t.Fatalf("decoded=%q err=%v", decoded, err)
	}

	compressed.Reset()
	zw = gzip.NewWriter(&compressed)
	_, _ = zw.Write(bytes.Repeat([]byte("A"), 4096))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = readBoundedDecodedBody(bytes.NewReader(compressed.Bytes()), "gzip", 8192)
	if err != ErrDecompressionLimit {
		t.Fatalf("error = %v; want decompression ratio rejection", err)
	}
	_, err = readBoundedDecodedBody(strings.NewReader("data"), "br", 1024)
	if !errors.Is(err, ErrUnsupportedContentEncoding) {
		t.Fatalf("error = %v; want unsupported encoding", err)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
