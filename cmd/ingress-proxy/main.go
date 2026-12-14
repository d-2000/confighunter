package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/d-2000/confighunter/internal/ingress"
)

func main() {
	server, err := ingress.NewServer(ingress.Config{
		ControlAddr: env("INGRESS_CONTROL_ADDR", "0.0.0.0:8094"),
		HTTPAddr:    env("INGRESS_HTTP_ADDR", ":8080"),
		HTTPSAddr:   env("INGRESS_HTTPS_ADDR", ":8443"),
		UpstreamURL: env("INGRESS_UPSTREAM_URL", "http://server:8080"),
		Webroot:     env("ACME_WEBROOT", "/var/www/acme"),
		PublicHost:   os.Getenv("PUBLIC_ACCESS_HOST"),
		CertFile:    os.Getenv("INGRESS_TLS_CERT_FILE"),
		KeyFile:     os.Getenv("INGRESS_TLS_KEY_FILE"),
	})
	if err != nil {
		slog.Error("configure ingress proxy", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx); err != nil {
		slog.Error("ingress proxy stopped", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
