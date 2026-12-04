package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Job struct {
	ID          string
	Type        string
	Payload     json.RawMessage
	Attempts    int
	MaxAttempts int
	LeaseToken  string
}

type Queue struct {
	db       *pgxpool.Pool
	workerID string
	lease    time.Duration
}

func NewQueue(db *pgxpool.Pool, workerID string, lease time.Duration) (*Queue, error) {
	if db == nil || workerID == "" || len(workerID) > 128 {
		return nil, errors.New("pipeline: database and worker id are required")
	}
	if lease < 15*time.Second {
		lease = 2 * time.Minute
	}
	return &Queue{db: db, workerID: workerID, lease: lease}, nil
}

func EnqueueSource(ctx context.Context, db *pgxpool.Pool, sourceID string) error {
	if db == nil || sourceID == "" {
		return errors.New("pipeline: database and source id are required")
	}
	payload, _ := json.Marshal(map[string]string{"source_id": sourceID})
	_, err := db.Exec(ctx, `
		INSERT INTO jobs (job_type, status, payload, queue_name, priority, max_attempts, dedupe_key)
		VALUES ('collect_source', 'queued', $1, 'collector', 0, 5, $2)
		ON CONFLICT (queue_name, dedupe_key) WHERE dedupe_key IS NOT NULL AND status IN ('queued', 'running')
		DO NOTHING`, payload, "collect:"+sourceID)
	if err != nil {
		return fmt.Errorf("pipeline: enqueue source: %w", err)
	}
	return nil
}

func (q *Queue) Claim(ctx context.Context) (*Job, error) {
	tx, err := q.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		WITH expired AS (
			UPDATE jobs SET
				status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
				lease_owner = NULL, lease_token = NULL, lease_until = NULL,
				last_error_code = 'lease_expired',
				completed_at = CASE WHEN attempts >= max_attempts THEN now() ELSE NULL END,
				available_at = now(), updated_at = now()
			WHERE status = 'running' AND lease_until <= now()
			RETURNING id, payload, attempts, status, queue_name, job_type
		), closed_attempts AS (
			UPDATE job_attempts a SET finished_at = now(), outcome = 'lease_expired', error_code = 'lease_expired'
			FROM expired e
			WHERE a.job_id = e.id AND a.attempt_number = e.attempts AND a.finished_at IS NULL
			RETURNING a.job_id
		), failed_runs AS (
			UPDATE test_runs tr SET status = 'failed', finished_at = now(), error_code = 'probe_lease_expired'
			FROM expired e
			WHERE e.queue_name = 'probe' AND e.job_type = 'probe_tcp' AND e.status = 'failed'
			  AND tr.id = (e.payload->>'test_run_id')::uuid AND tr.status IN ('queued', 'running')
			RETURNING tr.id, tr.config_id
		), failed_results AS (
			INSERT INTO test_results (run_id, config_id, stage, status, error_code)
			SELECT id, config_id, 'tcp_connect', 'failed', 'probe_lease_expired'
			FROM failed_runs WHERE config_id IS NOT NULL
			RETURNING run_id
		)
		INSERT INTO job_events (job_id, event_type, actor, metadata)
		SELECT id, 'lease_expired', 'queue-reaper', jsonb_build_object('attempt', attempts, 'status', status)
		FROM expired`)
	if err != nil {
		return nil, fmt.Errorf("pipeline: recover expired jobs: %w", err)
	}

	var job Job
	err = tx.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id FROM jobs
			WHERE queue_name IN ('collector','benchmark') AND status = 'queued' AND available_at <= now()
			ORDER BY priority DESC, available_at, created_at
			LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j SET status = 'running', attempts = attempts + 1,
			lease_owner = $1, lease_token = gen_random_uuid(),
			lease_until = now() + ($2 * interval '1 second'),
			started_at = COALESCE(started_at, now()), updated_at = now()
		FROM candidate c WHERE j.id = c.id
		RETURNING j.id, j.job_type, j.payload, j.attempts, j.max_attempts, j.lease_token`,
		q.workerID, q.lease.Seconds()).Scan(&job.ID, &job.Type, &job.Payload, &job.Attempts, &job.MaxAttempts, &job.LeaseToken)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pipeline: claim job: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_attempts (job_id, attempt_number, worker_id) VALUES ($1, $2, $3)`, job.ID, job.Attempts, q.workerID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_events (job_id, event_type, actor, metadata) VALUES ($1, 'claimed', $2, jsonb_build_object('attempt', $3::int))`, job.ID, q.workerID, job.Attempts); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &job, nil
}

func (q *Queue) Complete(ctx context.Context, job *Job, outcome, errorCode string, elapsed time.Duration) error {
	if job == nil {
		return errors.New("pipeline: nil job")
	}
	tx, err := q.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	status := "succeeded"
	attemptOutcome := "succeeded"
	if outcome != "" {
		attemptOutcome = "retryable_failure"
		status = "queued"
		if outcome == "permanent" || job.Attempts >= job.MaxAttempts {
			status, attemptOutcome = "failed", "permanent_failure"
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE jobs SET status = $1, available_at = CASE WHEN $1 = 'queued' THEN now() + make_interval(secs => LEAST(300, power(2, attempts)::int)) ELSE available_at END,
			lease_owner = NULL, lease_token = NULL, lease_until = NULL,
			last_error_code = NULLIF($2, ''), completed_at = CASE WHEN $1 IN ('succeeded','failed') THEN now() ELSE NULL END,
			updated_at = now()
		WHERE id = $3 AND status = 'running' AND lease_owner = $4 AND lease_token = $5 AND lease_until > now()`,
		status, errorCode, job.ID, q.workerID, job.LeaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("pipeline: job lease lost before completion")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE job_attempts SET finished_at = now(), outcome = $1, error_code = NULLIF($2, ''), duration_ms = $3
		WHERE job_id = $4 AND attempt_number = $5`, attemptOutcome, errorCode, elapsed.Milliseconds(), job.ID, job.Attempts); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO job_events (job_id, event_type, actor, metadata)
		VALUES ($1, $2, $3, jsonb_build_object('attempt', $4::int, 'error_code', NULLIF($5::text, '')))`,
		job.ID, status, q.workerID, job.Attempts, errorCode); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RenewLease extends a job lease only while this worker still owns the
// unexpired lease. A stale worker cannot resurrect a lease after expiry.
func (q *Queue) RenewLease(ctx context.Context, job *Job) error {
	if job == nil {
		return errors.New("pipeline: nil job")
	}
	tag, err := q.db.Exec(ctx, `
		UPDATE jobs SET lease_until = now() + ($1 * interval '1 second'), updated_at = now()
		WHERE id = $2 AND status = 'running' AND lease_owner = $3
			AND lease_token = $4 AND lease_until > now()`,
		q.lease.Seconds(), job.ID, q.workerID, job.LeaseToken)
	if err != nil {
		return fmt.Errorf("pipeline: renew job lease: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("pipeline: job lease lost before heartbeat")
	}
	return nil
}
