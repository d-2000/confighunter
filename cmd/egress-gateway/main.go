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
)

const (
	controlAddrEnv = "EGRESS_CONTROL_ADDR"
	dataAddrEnv    = "EGRESS_DATA_ADDR"
	keyFileEnv     = "EGRESS_HMAC_KEY_FILE"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	controlAddr := os.Getenv(controlAddrEnv)
	dataAddr := os.Getenv(dataAddrEnv)
	keyPath := os.Getenv(keyFileEnv)
	if controlAddr == "" || dataAddr == "" || keyPath == "" {
		return fmt.Errorf("%s, %s and %s are required", controlAddrEnv, dataAddrEnv, keyFileEnv)
	}
	if controlAddr == dataAddr {
		return errors.New("egress gateway control and data listeners must use different addresses")
	}
	if err := egress.ValidateListenAddress(controlAddr); err != nil {
		return fmt.Errorf("invalid %s: %w", controlAddrEnv, err)
	}
	if err := egress.ValidateListenAddress(dataAddr); err != nil {
		return fmt.Errorf("invalid %s: %w", dataAddrEnv, err)
	}

	key, err := loadHMACKey(keyPath)
	if err != nil {
		return fmt.Errorf("load egress HMAC key: %w", err)
	}
	defer clear(key)

	authenticator, err := egress.NewAuthenticator(key)
	if err != nil {
		return fmt.Errorf("initialize egress authenticator: %w", err)
	}
	registry := egress.NewRegistry()
	gateway := &egress.Gateway{Registry: registry}
	controlHandler, err := egress.NewControlHandler(registry, gateway, authenticator)
	if err != nil {
		return fmt.Errorf("initialize egress control handler: %w", err)
	}
	dataHandler, err := egress.NewDataHandler(gateway)
	if err != nil {
		return fmt.Errorf("initialize egress data handler: %w", err)
	}

	controlListener, err := egress.ListenPrivate(controlAddr)
	if err != nil {
		return fmt.Errorf("open egress control listener: %w", err)
	}
	dataListener, err := egress.ListenPrivate(dataAddr)
	if err != nil {
		_ = controlListener.Close()
		return fmt.Errorf("open egress data listener: %w", err)
	}

	controlServer := newHTTPServer(controlHandler)
	dataServer := newHTTPServer(dataHandler)
	serveErrors := make(chan error, 2)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() { serveErrors <- normalizeServeError(controlServer.Serve(controlListener)) }()
	go func() { serveErrors <- normalizeServeError(dataServer.Serve(dataListener)) }()

	served := 0
	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serveErrors:
		served++
		if err != nil {
			runErr = fmt.Errorf("egress gateway listener stopped: %w", err)
		}
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range []*http.Server{controlServer, dataServer} {
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			if runErr == nil {
				runErr = fmt.Errorf("shutdown egress gateway: %w", err)
			}
		}
	}
	gateway.Close()
	for served < 2 {
		if err := <-serveErrors; err != nil && runErr == nil {
			runErr = fmt.Errorf("egress gateway listener stopped: %w", err)
		}
		served++
	}
	return runErr
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func normalizeServeError(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func loadHMACKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("key path must be a regular file, not a symlink")
	}
	if info.Mode().Perm()&0o077 != 0 || info.Mode().Perm()&0o400 == 0 {
		return nil, errors.New("key file must be owner-readable and inaccessible to group/other")
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		clear(key)
		return nil, errors.New("key file must contain exactly 32 raw bytes")
	}
	return key, nil
}
