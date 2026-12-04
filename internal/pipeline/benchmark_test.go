package pipeline

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

type fakeBenchmarkResolver struct {
	addresses []netip.Addr
	err       error
}

func (r fakeBenchmarkResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r.addresses, r.err
}

type fakeBenchmarkDialer struct {
	target string
	err    error
}

func (d *fakeBenchmarkDialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.target = address
	if d.err != nil {
		return nil, d.err
	}
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

func TestExtractBenchmarkEndpointURI(t *testing.T) {
	host, port, err := extractBenchmarkEndpoint([]byte("vless://opaque@example.com:443?security=tls"))
	if err != nil || host != "example.com" || port != 443 {
		t.Fatalf("got %q:%d, %v", host, port, err)
	}
}

func TestExtractBenchmarkEndpointSingBoxJSON(t *testing.T) {
	host, port, err := extractBenchmarkEndpoint([]byte(`{"type":"vless","server":"node.example","server_port":8443,"uuid":"x"}`))
	if err != nil || host != "node.example" || port != 8443 {
		t.Fatalf("got %q:%d, %v", host, port, err)
	}
}

func TestExtractBenchmarkEndpointVMessJSON(t *testing.T) {
	host, port, err := extractBenchmarkEndpoint([]byte(`{"add":"vmess.example","port":"443","id":"uuid"}`))
	if err != nil || host != "vmess.example" || port != 443 {
		t.Fatalf("got %q:%d, %v", host, port, err)
	}
}

func TestTCPProbeRejectsPrivateDNSAnswer(t *testing.T) {
	dialer := &fakeBenchmarkDialer{}
	probe := TCPProbe{Resolver: fakeBenchmarkResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}, Dialer: dialer}
	_, code := probe.Measure(context.Background(), "node.example", 443)
	if code != "destination_rejected" || dialer.target != "" {
		t.Fatalf("code=%q target=%q", code, dialer.target)
	}
}

func TestTCPProbePinsPublicResolvedAddress(t *testing.T) {
	dialer := &fakeBenchmarkDialer{}
	probe := TCPProbe{
		Resolver: fakeBenchmarkResolver{addresses: []netip.Addr{netip.MustParseAddr("1.1.1.1")}},
		Dialer:   dialer, Timeout: time.Second,
	}
	latency, code := probe.Measure(context.Background(), "node.example", 443)
	if code != "" || latency < 0 || dialer.target != "1.1.1.1:443" {
		t.Fatalf("latency=%s code=%q target=%q", latency, code, dialer.target)
	}
}
