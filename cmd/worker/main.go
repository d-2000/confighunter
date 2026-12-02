package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/logging"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	keyID := os.Getenv("CONFIG_ENCRYPTION_KEY_ID")
	key := os.Getenv("CONFIG_ENCRYPTION_KEY_B64")
	if keyID == "" || key == "" {
		return errors.New("CONFIG_ENCRYPTION_KEY_ID and CONFIG_ENCRYPTION_KEY_B64 are required; refusing to run collector without payload encryption")
	}
	if decoded, err := base64.StdEncoding.DecodeString(key); err != nil || len(decoded) != 32 {
		return errors.New("CONFIG_ENCRYPTION_KEY_B64 must be base64 encoding of exactly 32 random bytes")
	}
	envelope, err := pipeline.NewEnvelope(keyID, key)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := storage.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns, cfg.DatabaseConnectTTL)
	if err != nil {
		return err
	}
	defer db.Close()

	logger := logging.New(cfg.LogLevel)
	audit := collector.NewPostgresAuditLogger(db)
	fetcher := collector.NewFetcherWithPolicy(nil, collector.NewSourceLimiter(2, time.Second), audit)
	processor, err := pipeline.NewProcessor(db, fetcher, envelope, 2<<20)
	if err != nil {
		return err
	}
	workerID, err := os.Hostname()
	if err != nil || workerID == "" {
		workerID = "confighunter-worker"
	}
	queue, err := pipeline.NewQueue(db, workerID, 2*time.Minute)
	if err != nil {
		return err
	}
	worker, err := pipeline.NewWorker(queue, processor, logger)
	if err != nil {
		return err
	}
	logger.Info("collector worker started", "worker_id", workerID, "queue", "collector")
	if err := worker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("collector worker stopped: %w", err)
	}
	logger.Info("collector worker stopped")
	return nil
}
