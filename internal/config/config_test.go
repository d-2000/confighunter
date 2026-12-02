package config

import (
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
