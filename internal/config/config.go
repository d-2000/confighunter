package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv                string
	AppVersion            string
	LogLevel              string
	HTTPAddr              string
	HTTPReadTimeout       time.Duration
	HTTPWriteTimeout      time.Duration
	HTTPIdleTimeout       time.Duration
	ShutdownTimeout       time.Duration
	DatabaseURL           string
	DatabaseMaxConns      int32
	DatabaseMinConns      int32
	DatabaseConnectTTL    time.Duration
	AdminHTTPTrustedPeers []net.IPNet
	IngressProxyPeers     []net.IPNet
}

func Load() (Config, error) {
	cfg := Config{
		AppEnv:             getEnv("APP_ENV", "development"),
		AppVersion:         getEnv("APP_VERSION", "0.1.0-dev"),
		LogLevel:           getEnv("LOG_LEVEL", "info"),
		HTTPAddr:           getEnv("HTTP_ADDR", "127.0.0.1:8080"),
		DatabaseURL:        getEnv("DATABASE_URL", "postgres://confighunter:change-me-local-only@127.0.0.1:5432/confighunter?sslmode=disable"),
		DatabaseMaxConns:   5,
		DatabaseMinConns:   1,
		HTTPReadTimeout:    5 * time.Second,
		HTTPWriteTimeout:   10 * time.Second,
		HTTPIdleTimeout:    60 * time.Second,
		ShutdownTimeout:    15 * time.Second,
		DatabaseConnectTTL: 5 * time.Second,
	}

	var err error
	if cfg.HTTPReadTimeout, err = durationEnv("HTTP_READ_TIMEOUT", cfg.HTTPReadTimeout); err != nil {
		return Config{}, err
	}
	if cfg.HTTPWriteTimeout, err = durationEnv("HTTP_WRITE_TIMEOUT", cfg.HTTPWriteTimeout); err != nil {
		return Config{}, err
	}
	if cfg.HTTPIdleTimeout, err = durationEnv("HTTP_IDLE_TIMEOUT", cfg.HTTPIdleTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = durationEnv("SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.DatabaseConnectTTL, err = durationEnv("DATABASE_CONNECT_TIMEOUT", cfg.DatabaseConnectTTL); err != nil {
		return Config{}, err
	}
	if cfg.DatabaseMaxConns, err = int32Env("DATABASE_MAX_CONNS", cfg.DatabaseMaxConns); err != nil {
		return Config{}, err
	}
	if cfg.DatabaseMinConns, err = int32Env("DATABASE_MIN_CONNS", cfg.DatabaseMinConns); err != nil {
		return Config{}, err
	}
	if cfg.AdminHTTPTrustedPeers, err = trustedPeerCIDRsEnv("ADMIN_HTTP_TRUSTED_PEERS"); err != nil {
		return Config{}, err
	}
	if cfg.IngressProxyPeers, err = trustedPeerCIDRsEnv("INGRESS_PROXY_TRUSTED_PEERS"); err != nil {
		return Config{}, err
	}
	if cfg.DatabaseMaxConns < 1 || cfg.DatabaseMinConns < 0 || cfg.DatabaseMinConns > cfg.DatabaseMaxConns {
		return Config{}, fmt.Errorf("invalid database pool limits")
	}
	if cfg.HTTPAddr == "" || cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("HTTP_ADDR and DATABASE_URL must not be empty")
	}
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return parsed, nil
}

func int32Env(key string, fallback int32) (int32, error) {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return int32(parsed), nil
}

// trustedPeerCIDRsEnv accepts only single-address CIDRs. Broad ranges would
// unnecessarily expand the set of peers allowed to use the loopback HTTP
// exception for the admin API.
func trustedPeerCIDRsEnv(key string) ([]net.IPNet, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return nil, nil
	}

	parts := strings.Split(value, ",")
	peers := make([]net.IPNet, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		_, network, err := net.ParseCIDR(part)
		if err != nil {
			return nil, fmt.Errorf("%s contains an invalid CIDR %q", key, part)
		}
		ones, bits := network.Mask.Size()
		if ones != bits {
			return nil, fmt.Errorf("%s entries must be single-address CIDRs (/32 or /128): %q", key, part)
		}
		peers = append(peers, *network)
	}
	return peers, nil
}
