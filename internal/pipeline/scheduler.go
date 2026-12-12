package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// schedulerLockID is a PostgreSQL advisory-lock key so only one worker schedules
// at a time. Other workers skip the tick instead of queuing duplicate work.
const schedulerLockID int64 = 0x4348534348454455

// SchedulerConfig bounds everything the scheduler may enqueue. The scheduler only
// enqueues work the administrator can already request by hand: collection of
// sources that were activated manually, and TCP-connect benchmarks of public
// endpoints. It never executes a configuration.
type SchedulerConfig struct {
	// Interval between scheduling ticks.
	Interval time.Duration
	// MaxSourcesPerTick caps collection jobs enqueued per tick.
	MaxSourcesPerTick int
	// MaxBenchmarksPerTick caps TCP benchmark jobs enqueued per tick.
	MaxBenchmarksPerTick int
	// MaxQueuedBenchmarks is a backpressure cap on queued benchmark jobs.
	MaxQueuedBenchmarks int
	// BenchmarkRetestAfter is how old the newest external measurement must be
	// before a config is measured again.
	BenchmarkRetestAfter time.Duration
	// ConfigMaxAge limits benchmarks to configs seen from a source recently.
	ConfigMaxAge time.Duration
	// MaxSourceFailures stops scheduling a source after this many consecutive
	// failures until an administrator refreshes or re-enables it.
	MaxSourceFailures int
	// ScoringInterval controls periodic score recalculation (0 disables).
	ScoringInterval time.Duration
	// PruneInterval controls score-history pruning (0 disables).
	PruneInterval time.Duration
	// HistoryRetention is how long retired score rows are kept.
	HistoryRetention time.Duration
}

func DefaultSchedulerConfig() SchedulerConfig {
	return SchedulerConfig{
		Interval:             time.Minute,
		MaxSourcesPerTick:    20,
		MaxBenchmarksPerTick: 50,
		MaxQueuedBenchmarks:  200,
		BenchmarkRetestAfter: 6 * time.Hour,
		ConfigMaxAge:         7 * 24 * time.Hour,
		MaxSourceFailures:    20,
		ScoringInterval:      15 * time.Minute,
		PruneInterval:        24 * time.Hour,
		HistoryRetention:     90 * 24 * time.Hour,
	}
}

// Validate rejects values that could flood the queue or the database.
func (c SchedulerConfig) Validate() error {
	switch {
	case c.Interval < 10*time.Second || c.Interval > time.Hour:
		return errors.New("pipeline: scheduler interval must be between 10s and 1h")
	case c.MaxSourcesPerTick < 1 || c.MaxSourcesPerTick > 500:
		return errors.New("pipeline: scheduler max sources per tick must be between 1 and 500")
	case c.MaxBenchmarksPerTick < 1 || c.MaxBenchmarksPerTick > 1000:
		return errors.New("pipeline: scheduler max benchmarks per tick must be between 1 and 1000")
	case c.MaxQueuedBenchmarks < 1 || c.MaxQueuedBenchmarks > 5000:
		return errors.New("pipeline: scheduler queued benchmark cap must be between 1 and 5000")
	case c.BenchmarkRetestAfter < 10*time.Minute:
		return errors.New("pipeline: scheduler benchmark retest interval must be at least 10m")
	case c.ConfigMaxAge < time.Hour:
		return errors.New("pipeline: scheduler config max age must be at least 1h")
	case c.MaxSourceFailures < 1:
		return errors.New("pipeline: scheduler max source failures must be positive")
	case c.ScoringInterval < 0 || (c.ScoringInterval > 0 && c.ScoringInterval < time.Minute):
		return errors.New("pipeline: scheduler scoring interval must be 0 or at least 1m")
	case c.PruneInterval < 0 || (c.PruneInterval > 0 && c.PruneInterval < time.Hour):
		return errors.New("pipeline: scheduler prune interval must be 0 or at least 1h")
	case c.HistoryRetention < 24*time.Hour:
		return errors.New("pipeline: scheduler history retention must be at least 24h")
	}
	return nil
}

// TickReport describes one scheduling pass.
type TickReport struct {
	// Skipped is true when another worker held the scheduler lock.
	Skipped          bool
	SourcesQueued    int
	BenchmarksQueued int
	Rescored         bool
	PrunedRows       int64
}

type Scheduler struct {
	db          *pgxpool.Pool
	logger      *slog.Logger
	cfg         SchedulerConfig
	now         func() time.Time
	lastScoring time.Time
	lastPrune   time.Time
}

func NewScheduler(db *pgxpool.Pool, logger *slog.Logger, cfg SchedulerConfig) (*Scheduler, error) {
	if db == nil {
		return nil, errors.New("pipeline: scheduler requires a database")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{db: db, logger: logger, cfg: cfg, now: func() time.Time { return time.Now().UTC() }}, nil
}

// Run ticks until ctx is cancelled. A failing step is logged and retried on the
// next tick; it never stops the worker.
func (s *Scheduler) Run(ctx context.Context) error {
	s.logger.Info("scheduler started", "interval", s.cfg.Interval.String(),
		"max_sources_per_tick", s.cfg.MaxSourcesPerTick, "max_benchmarks_per_tick", s.cfg.MaxBenchmarksPerTick)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		report, err := s.Tick(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			s.logger.Error("scheduler tick failed", "error", err)
		case err == nil && !report.Skipped:
			s.logger.Info("scheduler tick", "sources_queued", report.SourcesQueued,
				"benchmarks_queued", report.BenchmarksQueued, "rescored", report.Rescored, "pruned_rows", report.PrunedRows)
		}
		timer.Reset(s.cfg.Interval)
	}
}

// Tick performs one scheduling pass.
func (s *Scheduler) Tick(ctx context.Context) (TickReport, error) {
	var report TickReport
	lock, err := s.db.Begin(ctx)
	if err != nil {
		return report, fmt.Errorf("pipeline: scheduler lock: %w", err)
	}
	defer lock.Rollback(ctx)
	var held bool
	if err := lock.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", schedulerLockID).Scan(&held); err != nil {
		return report, fmt.Errorf("pipeline: scheduler lock: %w", err)
	}
	if !held {
		report.Skipped = true
		return report, nil
	}

	var errs []error
	if n, err := s.enqueueDueSources(ctx); err != nil {
		errs = append(errs, err)
	} else {
		report.SourcesQueued = n
	}
	if n, err := s.enqueueDueBenchmarks(ctx); err != nil {
		errs = append(errs, err)
	} else {
		report.BenchmarksQueued = n
	}
	now := s.now()
	if s.cfg.ScoringInterval > 0 && now.Sub(s.lastScoring) >= s.cfg.ScoringInterval {
		if err := scoring.Recalculate(ctx, s.db, now); err != nil {
			errs = append(errs, err)
		} else {
			s.lastScoring, report.Rescored = now, true
		}
	}
	if s.cfg.PruneInterval > 0 && now.Sub(s.lastPrune) >= s.cfg.PruneInterval {
		configRows, sourceRows, err := scoring.PruneHistory(ctx, s.db, s.cfg.HistoryRetention)
		if err != nil {
			errs = append(errs, err)
		} else {
			s.lastPrune, report.PrunedRows = now, configRows+sourceRows
		}
	}
	return report, errors.Join(errs...)
}

// enqueueDueSources queues collection for active sources whose next fetch time
// has passed. New (pending) sources are never scheduled: the first refresh stays
// an explicit administrator decision. Failing sources back off linearly up to six
// polling intervals and are dropped after MaxSourceFailures consecutive failures.
func (s *Scheduler) enqueueDueSources(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT s.id::text FROM sources s
		WHERE s.status = 'active'
		  AND s.consecutive_failures < $2
		  AND (s.next_fetch_at IS NULL OR
		       s.next_fetch_at + LEAST(s.consecutive_failures, 6) * make_interval(secs => s.polling_interval_seconds) <= now())
		  AND NOT EXISTS (
		      SELECT 1 FROM jobs j
		      WHERE j.queue_name = 'collector' AND j.status IN ('queued','running')
		        AND j.dedupe_key = 'collect:' || s.id::text)
		ORDER BY s.next_fetch_at NULLS FIRST, s.created_at
		LIMIT $1`, s.cfg.MaxSourcesPerTick, s.cfg.MaxSourceFailures)
	if err != nil {
		return 0, fmt.Errorf("pipeline: scheduler select due sources: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, fmt.Errorf("pipeline: scheduler scan source: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("pipeline: scheduler iterate sources: %w", err)
	}
	rows.Close()
	for _, id := range ids {
		if err := EnqueueSource(ctx, s.db, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// enqueueDueBenchmarks queues quick TCP-connect benchmarks for configs that were
// never measured or whose newest external measurement is older than
// BenchmarkRetestAfter. Disabled and rejected configs are skipped, as are configs
// that no source has published recently.
func (s *Scheduler) enqueueDueBenchmarks(ctx context.Context) (int, error) {
	var queued int
	if err := s.db.QueryRow(ctx, `SELECT count(*)::int FROM jobs WHERE queue_name = 'benchmark' AND status = 'queued'`).Scan(&queued); err != nil {
		return 0, fmt.Errorf("pipeline: scheduler count queued benchmarks: %w", err)
	}
	budget := s.cfg.MaxQueuedBenchmarks - queued
	if budget > s.cfg.MaxBenchmarksPerTick {
		budget = s.cfg.MaxBenchmarksPerTick
	}
	if budget <= 0 {
		return 0, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT c.id::text FROM configs c
		WHERE c.status NOT IN ('disabled','rejected')
		  AND EXISTS (
		      SELECT 1 FROM source_config_links l
		      WHERE l.config_id = c.id
		        AND l.last_seen_at >= now() - make_interval(secs => $2))
		  AND NOT EXISTS (
		      SELECT 1 FROM jobs j
		      WHERE j.job_type = 'benchmark_tcp' AND j.status IN ('queued','running')
		        AND j.dedupe_key = 'benchmark:' || c.id::text || ':quick')
		  AND COALESCE((SELECT max(COALESCE(tr.finished_at, tr.started_at))
		                FROM test_runs tr WHERE tr.config_id = c.id AND tr.region = 'external'),
		               'epoch'::timestamptz) < now() - make_interval(secs => $3)
		ORDER BY COALESCE((SELECT max(COALESCE(tr.finished_at, tr.started_at))
		                   FROM test_runs tr WHERE tr.config_id = c.id AND tr.region = 'external'),
		                  'epoch'::timestamptz), c.last_seen_at DESC
		LIMIT $1`, budget, s.cfg.ConfigMaxAge.Seconds(), s.cfg.BenchmarkRetestAfter.Seconds())
	if err != nil {
		return 0, fmt.Errorf("pipeline: scheduler select due benchmarks: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, fmt.Errorf("pipeline: scheduler scan config: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("pipeline: scheduler iterate configs: %w", err)
	}
	rows.Close()
	created := 0
	for _, id := range ids {
		_, _, ok, err := EnqueueTCPBenchmark(ctx, s.db, id, "quick", "scheduler")
		if err != nil {
			return created, err
		}
		if ok {
			created++
		}
	}
	return created, nil
}

// EnqueueTCPBenchmark creates a queued TCP-connect test run and its job. It uses
// the same advisory lock, deduplication key and audit event as the administrator
// endpoint, so manual and scheduled requests cannot both queue the same config.
// created is false when an equivalent job is already active or the config is not
// benchmarkable.
func EnqueueTCPBenchmark(ctx context.Context, db *pgxpool.Pool, configID, profile, actor string) (jobID, runID string, created bool, err error) {
	if db == nil || configID == "" || actor == "" {
		return "", "", false, errors.New("pipeline: database, config id and actor are required")
	}
	if profile != "quick" && profile != "standard" && profile != "deep" {
		return "", "", false, errors.New("pipeline: invalid benchmark profile")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return "", "", false, fmt.Errorf("pipeline: begin benchmark enqueue: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "benchmark:"+configID); err != nil {
		return "", "", false, fmt.Errorf("pipeline: benchmark enqueue lock: %w", err)
	}
	var status string
	err = tx.QueryRow(ctx, "SELECT status FROM configs WHERE id::text=$1 FOR UPDATE", configID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("pipeline: load config for benchmark: %w", err)
	}
	if status == "disabled" || status == "rejected" {
		return "", "", false, nil
	}
	dedupeKey := "benchmark:" + configID + ":" + profile
	err = tx.QueryRow(ctx, `SELECT id::text FROM jobs
		WHERE job_type='benchmark_tcp' AND status IN ('queued','running') AND dedupe_key=$1 LIMIT 1`, dedupeKey).Scan(&jobID)
	if err == nil {
		return jobID, "", false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, fmt.Errorf("pipeline: check active benchmark: %w", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,NULL,$2,'tcp-connect-v1',NULL,'queued','external') RETURNING id::text`, configID, profile).Scan(&runID); err != nil {
		return "", "", false, fmt.Errorf("pipeline: create benchmark run: %w", err)
	}
	payload, _ := json.Marshal(map[string]string{"config_id": configID, "test_run_id": runID})
	if err := tx.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key)
		VALUES('benchmark_tcp','queued',$1,'benchmark',0,2,$2) RETURNING id::text`, payload, dedupeKey).Scan(&jobID); err != nil {
		return "", "", false, fmt.Errorf("pipeline: queue benchmark job: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(actor,action,metadata)
		VALUES($1,'benchmark.requested',jsonb_build_object('config_id',$2::text,'test_run_id',$3::text,'profile',$4::text))`,
		actor, configID, runID, profile); err != nil {
		return "", "", false, fmt.Errorf("pipeline: audit benchmark request: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", false, fmt.Errorf("pipeline: commit benchmark enqueue: %w", err)
	}
	return jobID, runID, true, nil
}
