package config

import (
	"net"
	"testing"
	"time"
)

func setValidEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("HTTP_ADDR", "127.0.0.1:8080")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test?sslmode=disable")
	t.Setenv("HTTP_READ_TIMEOUT", "5s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "10s")
	t.Setenv("HTTP_IDLE_TIMEOUT", "60s")
	t.Setenv("SHUTDOWN_TIMEOUT", "15s")
	t.Setenv("DATABASE_CONNECT_TIMEOUT", "5s")
	t.Setenv("DATABASE_MAX_CONNS", "5")
	t.Setenv("DATABASE_MIN_CONNS", "1")
	t.Setenv("ADMIN_HTTP_TRUSTED_PEERS", "")
}

func TestLoadValidConfiguration(t *testing.T) {
	setValidEnvironment(t)
	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("HTTPAddr = %q", got.HTTPAddr)
	}
	if got.HTTPReadTimeout != 5*time.Second {
		t.Fatalf("HTTPReadTimeout = %v", got.HTTPReadTimeout)
	}
	if got.DatabaseMaxConns != 5 || got.DatabaseMinConns != 1 {
		t.Fatalf("unexpected pool limits: %d/%d", got.DatabaseMinConns, got.DatabaseMaxConns)
	}
	if len(got.AdminHTTPTrustedPeers) != 0 {
		t.Fatalf("AdminHTTPTrustedPeers = %v, want empty by default", got.AdminHTTPTrustedPeers)
	}
}

func TestLoadAdminHTTPTrustedPeers(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("ADMIN_HTTP_TRUSTED_PEERS", "172.18.0.1/32, 2001:db8::1/128")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(got.AdminHTTPTrustedPeers) != 2 {
		t.Fatalf("trusted peer count = %d, want 2", len(got.AdminHTTPTrustedPeers))
	}
	if !got.AdminHTTPTrustedPeers[0].Contains([]byte{172, 18, 0, 1}) {
		t.Fatal("trusted peers do not include 172.18.0.1")
	}
	if !got.AdminHTTPTrustedPeers[1].Contains(net.ParseIP("2001:db8::1")) {
		t.Fatal("trusted peers do not include 2001:db8::1")
	}
}

func TestLoadRejectsBroadAdminHTTPTrustedPeerRange(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("ADMIN_HTTP_TRUSTED_PEERS", "172.18.0.0/16")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected broad trusted peer range to be rejected")
	}
}

func TestLoadRejectsInvalidAdminHTTPTrustedPeerCIDR(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("ADMIN_HTTP_TRUSTED_PEERS", "not-a-cidr")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected invalid trusted peer CIDR to be rejected")
	}
}

func TestInvalidPoolLimits(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("DATABASE_MAX_CONNS", "2")
	t.Setenv("DATABASE_MIN_CONNS", "3")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected invalid pool limits error")
	}
}

func TestInvalidDuration(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("HTTP_READ_TIMEOUT", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected invalid duration error")
	}
}

func TestEmptyRequiredValue(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("HTTP_ADDR", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected empty HTTP_ADDR error")
	}
}

func TestLoadIngressProxyPeers(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("INGRESS_PROXY_TRUSTED_PEERS", "172.33.0.2/32")
	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(got.IngressProxyPeers) != 1 || !got.IngressProxyPeers[0].Contains(net.IPv4(172, 33, 0, 2)) {
		t.Fatalf("IngressProxyPeers = %v, want 172.33.0.2/32", got.IngressProxyPeers)
	}
}
