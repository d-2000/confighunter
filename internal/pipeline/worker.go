package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

type Worker struct {
	queue                *Queue
	processor            *Processor
	logger               *slog.Logger
	pollInterval         time.Duration
	heartbeatInterval    time.Duration
	shutdownGrace        time.Duration
	isolated             IsolatedExecutor
	isolatedPlanBuilder  IsolatedBenchmarkPlanBuilder
	isolatedResultWriter IsolatedBenchmarkResultWriter
}

func NewWorker(queue *Queue, processor *Processor, logger *slog.Logger) (*Worker, error) {
	if queue == nil || processor == nil {
		return nil, errors.New("pipeline: queue and processor are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{
		queue: queue, processor: processor, logger: logger,
		pollInterval: time.Second, heartbeatInterval: 30 * time.Second,
		shutdownGrace: 30 * time.Second,
	}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		job, err := w.queue.Claim(ctx)
		if err != nil {
			return err
		}
		if job == nil {
			timer := time.NewTimer(w.pollInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		started := time.Now()
		var jobErr error
		safeToComplete := true
		if ctx.Err() != nil {
			jobErr = ctx.Err()
		} else {
			jobErr, safeToComplete = w.runJob(ctx, job)
		}
		if !safeToComplete {
			// Do not race a still-running handler with Complete. The lease reaper
			// will recover this job after the process is stopped.
			return fmt.Errorf("pipeline: job %s did not stop; leaving lease for recovery: %w", job.ID, jobErr)
		}
		outcome, code := classifyJobError(jobErr)
		if jobErr != nil {
			w.logger.Error("worker job failed", "job_id", job.ID, "error_code", code, "outcome", outcome)
		}
		completeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		completeErr := w.queue.Complete(completeCtx, job, outcome, code, time.Since(started))
		cancel()
		if completeErr != nil {
			return fmt.Errorf("pipeline: complete job %s: %w", job.ID, completeErr)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (w *Worker) handle(ctx context.Context, job *Job) error {
	switch job.Type {
	case "collect_source":
		var payload map[string]string
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload["source_id"] == "" {
			return permanentJobFailure("invalid_job_payload", errors.New("pipeline: invalid collect_source payload"))
		}
		return w.processor.ProcessSource(ctx, payload["source_id"])
	case "benchmark_isolated":
		return w.processIsolatedBenchmark(ctx, job.Payload)
	case "benchmark_tcp":
		var payload struct {
			ConfigID  string `json:"config_id"`
			TestRunID string `json:"test_run_id"`
		}
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.ConfigID == "" || payload.TestRunID == "" {
			return permanentJobFailure("invalid_job_payload", errors.New("pipeline: invalid benchmark_tcp payload"))
		}
		return w.processor.ProcessTCPBenchmark(ctx, payload.TestRunID, payload.ConfigID)
	default:
		return permanentJobFailure("unsupported_job_type", fmt.Errorf("pipeline: unsupported job type %q", job.Type))
	}
}
