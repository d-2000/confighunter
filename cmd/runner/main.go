package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/egress"
	"github.com/d-2000/confighunter/internal/runner"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	address := os.Getenv("RUNNER_ADDR")
	if address == "" {
		return errors.New("RUNNER_ADDR is required")
	}
	if err := egress.ValidateListenAddress(address); err != nil {
		return fmt.Errorf("invalid RUNNER_ADDR: %w", err)
	}
	handler, err := runner.NewControlHandler(runner.DisabledExecutor{})
	if err != nil {
		return fmt.Errorf("initialize runner control handler: %w", err)
	}
	listener, err := egress.ListenPrivate(address)
	if err != nil {
		return fmt.Errorf("open runner control listener: %w", err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("runner control listener stopped: %w", err)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("shutdown runner control service: %w", err)
		}
	}
	return nil
}
