package pipeline

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSchedulerConfigValidation(t *testing.T) {
	if err := DefaultSchedulerConfig().Validate(); err != nil {
		t.Fatalf("defaults must be valid: %v", err)
	}
	cases := map[string]func(*SchedulerConfig){
		"fast interval":     func(c *SchedulerConfig) { c.Interval = time.Second },
		"zero sources":      func(c *SchedulerConfig) { c.MaxSourcesPerTick = 0 },
		"too many sources":  func(c *SchedulerConfig) { c.MaxSourcesPerTick = 501 },
		"zero benchmarks":   func(c *SchedulerConfig) { c.MaxBenchmarksPerTick = 0 },
		"queue cap":         func(c *SchedulerConfig) { c.MaxQueuedBenchmarks = 5001 },
		"fast retest":       func(c *SchedulerConfig) { c.BenchmarkRetestAfter = time.Minute },
		"short config age":  func(c *SchedulerConfig) { c.ConfigMaxAge = time.Minute },
		"no failure limit":  func(c *SchedulerConfig) { c.MaxSourceFailures = 0 },
		"tiny scoring tick": func(c *SchedulerConfig) { c.ScoringInterval = time.Second },
		"negative scoring":  func(c *SchedulerConfig) { c.ScoringInterval = -time.Minute },
		"tiny prune tick":   func(c *SchedulerConfig) { c.PruneInterval = time.Minute },
		"short retention":   func(c *SchedulerConfig) { c.HistoryRetention = time.Hour },
	}
	for name, mutate := range cases {
		cfg := DefaultSchedulerConfig()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
	cfg := DefaultSchedulerConfig()
	cfg.ScoringInterval, cfg.PruneInterval = 0, 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero scoring and prune intervals disable those steps: %v", err)
	}
}

func newTestScheduler(t *testing.T, db *pgxpool.Pool, mutate func(*SchedulerConfig)) *Scheduler {
	t.Helper()
	cfg := DefaultSchedulerConfig()
	cfg.ScoringInterval, cfg.PruneInterval = 0, 0
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := NewScheduler(db, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func insertSource(t *testing.T, db *pgxpool.Pool, url, status string, nextFetch *time.Time, failures int) string {
	t.Helper()
	var id string
	if err := db.QueryRow(context.Background(), `
		INSERT INTO sources(source_type, canonical_url, status, next_fetch_at, consecutive_failures, polling_interval_seconds)
		VALUES ('web', $1, $2, $3, $4, 3600) RETURNING id::text`, url, status, nextFetch, failures).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertConfig(t *testing.T, db *pgxpool.Pool, fingerprint, status string, lastSeen time.Time) string {
	t.Helper()
	var id string
	if err := db.QueryRow(context.Background(), `
		INSERT INTO configs(protocol, fingerprint, status, last_seen_at) VALUES ('vless', $1, $2, $3) RETURNING id::text`,
		fingerprint, status, lastSeen).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func linkConfigToSource(t *testing.T, db *pgxpool.Pool, configID string, lastSeen time.Time) {
	t.Helper()
	var sourceID string
	url := "https://example.org/scheduler-source-" + configID + ".txt"
	future := time.Now().UTC().Add(24 * time.Hour)
	if err := db.QueryRow(context.Background(), `
		INSERT INTO sources(source_type, canonical_url, status, next_fetch_at, consecutive_failures, polling_interval_seconds)
		VALUES ('web', $1, 'paused', $2, 0, 3600) RETURNING id::text`, url, future).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), `
		INSERT INTO source_config_links(source_id, config_id, first_seen_at, last_seen_at)
		VALUES ($1::uuid, $2::uuid, $3, $3)`, sourceID, configID, lastSeen); err != nil {
		t.Fatal(err)
	}
}

func activeCollectJobs(t *testing.T, db *pgxpool.Pool) map[string]bool {
	t.Helper()
	rows, err := db.Query(context.Background(), `SELECT payload->>'source_id' FROM jobs WHERE job_type='collect_source' AND status IN ('queued','running')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out[id] = true
	}
	return out
}

func TestSchedulerQueuesOnlyDueActiveSources(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	past, future := now.Add(-time.Minute), now.Add(time.Hour)

	due := insertSource(t, db, "https://example.org/due.txt", "active", &past, 0)
	neverFetched := insertSource(t, db, "https://example.org/never.txt", "active", nil, 0)
	notDue := insertSource(t, db, "https://example.org/future.txt", "active", &future, 0)
	pending := insertSource(t, db, "https://example.org/pending.txt", "pending", nil, 0)
	paused := insertSource(t, db, "https://example.org/paused.txt", "paused", &past, 0)
	exhausted := insertSource(t, db, "https://example.org/exhausted.txt", "active", &past, 20)
	// Three failures means the next try waits three extra polling intervals.
	backoff := insertSource(t, db, "https://example.org/backoff.txt", "active", &past, 3)

	s := newTestScheduler(t, db, nil)
	report, err := s.Tick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.Skipped || report.SourcesQueued != 2 {
		t.Fatalf("report = %+v, want exactly the 2 due active sources", report)
	}
	queued := activeCollectJobs(t, db)
	for _, id := range []string{due, neverFetched} {
		if !queued[id] {
			t.Errorf("due source %s was not queued", id)
		}
	}
	for name, id := range map[string]string{"not due": notDue, "pending": pending, "paused": paused, "exhausted": exhausted, "backoff": backoff} {
		if queued[id] {
			t.Errorf("%s source must not be queued", name)
		}
	}

	// A second tick must not add duplicate jobs while the first are still queued.
	report, err = s.Tick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.SourcesQueued != 0 || len(activeCollectJobs(t, db)) != 2 {
		t.Fatalf("second tick duplicated work: %+v", report)
	}
}

func TestSchedulerRespectsSourceLimitPerTick(t *testing.T) {
	db := integrationDB(t)
	past := time.Now().UTC().Add(-time.Minute)
	for i := 0; i < 5; i++ {
		insertSource(t, db, fmt.Sprintf("https://example.org/limit-%d.txt", i), "active", &past, 0)
	}
	s := newTestScheduler(t, db, func(c *SchedulerConfig) { c.MaxSourcesPerTick = 2 })
	report, err := s.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.SourcesQueued != 2 {
		t.Fatalf("queued %d sources, want the per-tick limit of 2", report.SourcesQueued)
	}
	report, err = s.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.SourcesQueued != 2 || len(activeCollectJobs(t, db)) != 4 {
		t.Fatalf("second tick must queue the next sources, not repeat the first: %+v", report)
	}
}

func TestSchedulerQueuesBenchmarksForUnmeasuredAndStaleConfigsOnly(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	fresh := insertConfig(t, db, "sched-new", "candidate", now)
	retest := insertConfig(t, db, "sched-retest", "verified", now)
	recent := insertConfig(t, db, "sched-recent", "candidate", now)
	disabled := insertConfig(t, db, "sched-disabled", "disabled", now)
	rejected := insertConfig(t, db, "sched-rejected", "rejected", now)
	old := insertConfig(t, db, "sched-old", "candidate", now.Add(-30*24*time.Hour))
	active := insertConfig(t, db, "sched-active", "candidate", now)
	manual := insertConfig(t, db, "sched-manual", "candidate", now)

	for _, item := range []struct {
		id   string
		seen time.Time
	}{{fresh, now}, {retest, now}, {recent, now}, {disabled, now}, {rejected, now}, {old, now.Add(-30 * 24 * time.Hour)}, {active, now}} {
		linkConfigToSource(t, db, item.id, item.seen)
	}

	addRun := func(configID string, finished time.Time, region string) {
		if _, err := db.Exec(ctx, `
			INSERT INTO test_runs(config_id, profile, engine, started_at, finished_at, status, region)
			VALUES ($1::uuid, 'quick', 'tcp-connect-v1', $2, $2, 'succeeded', $3)`, configID, finished, region); err != nil {
			t.Fatal(err)
		}
	}
	addRun(retest, now.Add(-12*time.Hour), "external")
	addRun(recent, now.Add(-time.Hour), "external")
	// A measurement from another region does not count as an external retest.
	addRun(fresh, now.Add(-time.Hour), "iran-vps")
	if _, _, ok, err := EnqueueTCPBenchmark(ctx, db, active, "quick", "test"); err != nil || !ok {
		t.Fatalf("seed active benchmark: ok=%v err=%v", ok, err)
	}
	// This database is reused by integration tests; count only this test's audit rows.
	if _, err := db.Exec(ctx, `DELETE FROM audit_logs WHERE actor='scheduler' AND action='benchmark.requested'`); err != nil {
		t.Fatal(err)
	}

	s := newTestScheduler(t, db, nil)
	report, err := s.Tick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.BenchmarksQueued != 2 {
		t.Fatalf("queued %d benchmarks, want 2 (fresh + retest)", report.BenchmarksQueued)
	}
	queued := map[string]bool{}
	rows, err := db.Query(ctx, `SELECT payload->>'config_id' FROM jobs WHERE job_type='benchmark_tcp' AND status='queued'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		queued[id] = true
	}
	rows.Close()
	for name, id := range map[string]string{"unmeasured": fresh, "stale measurement": retest, "already queued": active} {
		if !queued[id] {
			t.Errorf("%s config has no queued benchmark", name)
		}
	}
	for name, id := range map[string]string{"recently measured": recent, "disabled": disabled, "rejected": rejected, "not seen recently": old, "manual import without source link": manual} {
		if queued[id] {
			t.Errorf("%s config must not be queued", name)
		}
	}

	var runs, audits int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM test_runs WHERE status='queued' AND region='external' AND engine='tcp-connect-v1'`).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor='scheduler' AND action='benchmark.requested'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if runs != 3 || audits != 2 {
		t.Fatalf("queued external runs=%d scheduler audits=%d, want 3 and 2", runs, audits)
	}
}

func TestSchedulerBenchmarkBackpressure(t *testing.T) {
	db := integrationDB(t)
	now := time.Now().UTC()
	for i := 0; i < 6; i++ {
		id := insertConfig(t, db, fmt.Sprintf("sched-pressure-%d", i), "candidate", now)
		linkConfigToSource(t, db, id, now)
	}
	s := newTestScheduler(t, db, func(c *SchedulerConfig) { c.MaxQueuedBenchmarks = 4; c.MaxBenchmarksPerTick = 3 })
	for i, want := range []int{3, 1, 0} {
		report, err := s.Tick(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if report.BenchmarksQueued != want {
			t.Fatalf("tick %d queued %d benchmarks, want %d", i, report.BenchmarksQueued, want)
		}
	}
	var queued int
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM jobs WHERE queue_name='benchmark' AND status='queued'`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 4 {
		t.Fatalf("queued benchmark jobs = %d, want the cap of 4", queued)
	}
}

func TestSchedulerSkipsTickWhenAnotherWorkerHoldsTheLock(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Minute)
	insertSource(t, db, "https://example.org/locked.txt", "active", &past, 0)

	holder, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", schedulerLockID); err != nil {
		t.Fatal(err)
	}
	report, err := newTestScheduler(t, db, nil).Tick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Skipped || report.SourcesQueued != 0 {
		t.Fatalf("tick must be skipped while another worker schedules: %+v", report)
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	report, err = newTestScheduler(t, db, nil).Tick(ctx)
	if err != nil || report.Skipped || report.SourcesQueued != 1 {
		t.Fatalf("tick after lock release: report=%+v err=%v", report, err)
	}
}

func TestSchedulerRescoresAndPrunesOnItsOwnCadence(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	s := newTestScheduler(t, db, func(c *SchedulerConfig) {
		c.ScoringInterval = time.Minute
		c.PruneInterval = time.Hour
	})
	report, err := s.Tick(ctx)
	if err != nil || !report.Rescored {
		t.Fatalf("first tick must rescore: report=%+v err=%v", report, err)
	}
	report, err = s.Tick(ctx)
	if err != nil || report.Rescored {
		t.Fatalf("immediate second tick must not rescore again: report=%+v err=%v", report, err)
	}
	s.now = func() time.Time { return time.Now().UTC().Add(2 * time.Minute) }
	report, err = s.Tick(ctx)
	if err != nil || !report.Rescored {
		t.Fatalf("tick after the interval must rescore: report=%+v err=%v", report, err)
	}
}

func TestEnqueueTCPBenchmarkIsIdempotentAndSkipsBlockedConfigs(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	id := insertConfig(t, db, "enqueue-helper", "candidate", now)
	blocked := insertConfig(t, db, "enqueue-helper-rejected", "rejected", now)

	jobID, runID, created, err := EnqueueTCPBenchmark(ctx, db, id, "quick", "tester")
	if err != nil || !created || jobID == "" || runID == "" {
		t.Fatalf("first enqueue: job=%q run=%q created=%v err=%v", jobID, runID, created, err)
	}
	again, _, created, err := EnqueueTCPBenchmark(ctx, db, id, "quick", "tester")
	if err != nil || created || again != jobID {
		t.Fatalf("second enqueue must return the active job: job=%q created=%v err=%v", again, created, err)
	}
	if _, _, created, err := EnqueueTCPBenchmark(ctx, db, blocked, "quick", "tester"); err != nil || created {
		t.Fatalf("rejected config must not be benchmarked: created=%v err=%v", created, err)
	}
	if _, _, created, err := EnqueueTCPBenchmark(ctx, db, "00000000-0000-0000-0000-000000000000", "quick", "tester"); err != nil || created {
		t.Fatalf("unknown config must be ignored: created=%v err=%v", created, err)
	}
	if _, _, _, err := EnqueueTCPBenchmark(ctx, db, id, "turbo", "tester"); err == nil {
		t.Fatal("an unknown profile must be rejected")
	}
}

func TestSchedulerWorksWithRuntimeRolePrivileges(t *testing.T) {
	admin := integrationDB(t)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Minute)
	insertSource(t, admin, "https://example.org/role-due.txt", "active", &past, 0)
	configID := insertConfig(t, admin, "role-config", "candidate", time.Now().UTC())
	linkConfigToSource(t, admin, configID, time.Now().UTC())

	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE confighunter_app")
		return err
	}
	rt, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	dc := DefaultSchedulerConfig()
	dc.ScoringInterval, dc.PruneInterval = time.Minute, time.Hour
	s, err := NewScheduler(rt, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.Tick(ctx)
	if err != nil {
		t.Fatalf("a full scheduler tick must work with the restricted runtime role: %v", err)
	}
	if report.SourcesQueued != 1 || report.BenchmarksQueued != 1 || !report.Rescored {
		t.Fatalf("unexpected tick report: %+v", report)
	}
}
