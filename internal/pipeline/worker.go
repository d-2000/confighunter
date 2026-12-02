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
	queue *Queue
	processor *Processor
	logger *slog.Logger
	pollInterval time.Duration
}

func NewWorker(queue *Queue, processor *Processor, logger *slog.Logger) (*Worker, error) {
	if queue == nil || processor == nil { return nil, errors.New("pipeline: queue and processor are required") }
	if logger == nil { logger = slog.Default() }
	return &Worker{queue: queue, processor: processor, logger: logger, pollInterval: time.Second}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil { return err }
		job, err := w.queue.Claim(ctx)
		if err != nil { return err }
		if job == nil {
			timer := time.NewTimer(w.pollInterval)
			select {
			case <-ctx.Done(): timer.Stop(); return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		started := time.Now()
		err = w.handle(ctx, job)
		code := ""
		if err != nil { code = "job_processing_failed"; w.logger.Error("collector job failed", "job_id", job.ID, "error", err) }
		if completeErr := w.queue.Complete(ctx, job, code, code, time.Since(started)); completeErr != nil {
			return fmt.Errorf("pipeline: complete job %s: %w", job.ID, completeErr)
		}
	}
}

func (w *Worker) handle(ctx context.Context, job *Job) error {
	if job.Type != "collect_source" { return fmt.Errorf("pipeline: unsupported job type %q", job.Type) }
	var payload struct { SourceID string `json:"source_id"` }
	if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.SourceID == "" {
		return errors.New("pipeline: invalid collect_source payload")
	}
	return w.processor.ProcessSource(ctx, payload.SourceID)
}
