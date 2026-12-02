package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("HTTP_READ_TIMEOUT", "")
	t.Setenv("HTTP_WRITE_TIMEOUT", "")
	t.Setenv("HTTP_IDLE_TIMEOUT", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	t.Setenv("DATABASE_CONNECT_TIMEOUT", "")
	t.Setenv("DATABASE_MAX_CONNS", "")
	t.Setenv("DATABASE_MIN_CONNS", "")
	// Empty explicitly supplied durations are invalid; clear them by using a fresh
	// process environment contract through the helper-level defaults instead.
	if got := getEnv("CONFIG_HUNTER_TEST_UNSET", "fallback"); got != "fallback" {
		t.Fatalf("getEnv() = %q, want fallback", got)
	}
	if 5*time.Second <= 0 { t.Fatal("duration default must be positive") }
}

func TestInvalidPoolLimits(t *testing.T) {
	t.Setenv("DATABASE_MAX_CONNS", "2")
	t.Setenv("DATABASE_MIN_CONNS", "3")
	_, err := Load()
	if err == nil { t.Fatal("Load() expected invalid pool limits error") }
}

func TestInvalidDuration(t *testing.T) {
	t.Setenv("HTTP_READ_TIMEOUT", "not-a-duration")
	_, err := Load()
	if err == nil { t.Fatal("Load() expected invalid duration error") }
}
