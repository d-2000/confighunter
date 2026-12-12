package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/egress"
	"github.com/d-2000/confighunter/internal/logging"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/runner"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/jackc/pgx/v5/pgxpool"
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
	keyID := os.Getenv("CONFIG_ENCRYPTION_ACTIVE_KEY_ID")
	keyringPath := os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE")
	var envelope *pipeline.Envelope
	if keyringPath != "" {
		envelope, err = pipeline.LoadKeyringFile(keyID, keyringPath)
	} else {
		// Backward-compatible single-key mode for development and existing installs.
		keyID = os.Getenv("CONFIG_ENCRYPTION_KEY_ID")
		key := os.Getenv("CONFIG_ENCRYPTION_KEY_B64")
		if keyID == "" || key == "" {
			return errors.New("CONFIG_ENCRYPTION_KEYS_FILE and CONFIG_ENCRYPTION_ACTIVE_KEY_ID are required; legacy CONFIG_ENCRYPTION_KEY_ID/CONFIG_ENCRYPTION_KEY_B64 are accepted only for single-key mode")
		}
		envelope, err = pipeline.NewEnvelope(keyID, key)
	}
	if err != nil {
		return fmt.Errorf("load encryption keyring: %w", err)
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
	if err := configureIsolatedRunner(worker, db, envelope); err != nil {
		return err
	}
	scheduler, err := configureScheduler(db, logger)
	if err != nil {
		return fmt.Errorf("configure scheduler: %w", err)
	}
	schedulerCtx, stopScheduler := context.WithCancel(ctx)
	defer stopScheduler()
	var schedulerDone chan struct{}
	if scheduler != nil {
		schedulerDone = make(chan struct{})
		go func() {
			defer close(schedulerDone)
			if err := scheduler.Run(schedulerCtx); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("scheduler stopped", "error", err)
			}
		}()
	}
	logger.Info("collector worker started", "worker_id", workerID, "queues", "collector,benchmark", "scheduler", scheduler != nil)
	workerErr := worker.Run(ctx)
	stopScheduler()
	if schedulerDone != nil {
		<-schedulerDone
	}
	if workerErr != nil && !errors.Is(workerErr, context.Canceled) {
		return fmt.Errorf("collector worker stopped: %w", workerErr)
	}
	logger.Info("collector worker stopped")
	return nil
}

func configureIsolatedRunner(worker *pipeline.Worker, db *pgxpool.Pool, envelope *pipeline.Envelope) error {
	enabled := os.Getenv("RUNNER_CONTROL_ENABLED")
	if enabled == "" || enabled == "false" {
		return nil
	}
	if enabled != "true" {
		return errors.New("RUNNER_CONTROL_ENABLED must be true or false")
	}
	keyPath := os.Getenv("EGRESS_HMAC_KEY_FILE")
	if keyPath == "" {
		return errors.New("EGRESS_HMAC_KEY_FILE is required when runner control is enabled")
	}
	key, err := egress.LoadHMACKeyFile(keyPath)
	if err != nil {
		return fmt.Errorf("load egress HMAC key for runner control: %w", err)
	}
	defer clear(key)

	egressEndpoint := os.Getenv("EGRESS_CONTROL_ENDPOINT")
	if egressEndpoint == "" {
		egressEndpoint = "http://172.30.0.2:8091"
	}
	runnerEndpoint := os.Getenv("RUNNER_CONTROL_ENDPOINT")
	if runnerEndpoint == "" {
		runnerEndpoint = "http://172.32.0.2:8093"
	}
	issuer, err := egress.NewClient(egressEndpoint, key, nil)
	if err != nil {
		return fmt.Errorf("initialize egress grant client: %w", err)
	}
	executor, err := runner.NewClient(runnerEndpoint, nil)
	if err != nil {
		return fmt.Errorf("initialize runner control client: %w", err)
	}
	coordinator, err := runner.NewGrantCoordinator(issuer, executor)
	if err != nil {
		return fmt.Errorf("initialize runner grant coordinator: %w", err)
	}
	if err := worker.ConfigureIsolatedRunner(coordinator); err != nil {
		return fmt.Errorf("configure isolated runner: %w", err)
	}
	store, err := pipeline.NewIsolatedBenchmarkStore(db, envelope)
	if err != nil {
		return fmt.Errorf("initialize isolated benchmark store: %w", err)
	}
	if err := worker.ConfigureIsolatedBenchmark(store, store); err != nil {
		return fmt.Errorf("configure isolated benchmark persistence: %w", err)
	}
	return nil
}
