package pipeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/runner"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixtureFetcher struct {
	body    []byte
	gotURL  string
	fetchFn func(context.Context, string, string, int64) (collector.FetchResult, error)
}

func (f *fixtureFetcher) Fetch(ctx context.Context, sourceID, rawURL string, maxBytes int64) (collector.FetchResult, error) {
	f.gotURL = rawURL
	if f.fetchFn != nil {
		return f.fetchFn(ctx, sourceID, rawURL, maxBytes)
	}
	return collector.FetchResult{StatusCode: 200, ContentType: "text/plain; charset=utf-8", Body: f.body}, nil
}

func integrationDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := storage.Open(ctx, dsn, 4, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	const integrationLockID int64 = 0x4348494E54454752
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(unlockCtx)
	})
	_, err = db.Exec(ctx, `TRUNCATE collector_audit_events, job_events, job_attempts, jobs, test_results, test_runs, source_config_links, config_versions, configs, source_snapshots, sources CASCADE`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func TestSourceJobEndToEndPersistsEncryptedConfigAndHistory(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	registeredURL := "https://feed.example.org/subscription"
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url, status) VALUES ('web', $1, 'active') RETURNING id::text`, registeredURL).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}

	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	envelope, err := NewEnvelope("integration-key", key)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := &fixtureFetcher{body: []byte("vless://private-token@node.example.org:443?security=tls#edge\n")}
	processor := newProcessor(db, fetcher, envelope, 2<<20)
	queue, err := NewQueue(db, "integration-worker", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(ctx, db, sourceID); err != nil {
		t.Fatal(err)
	}
	job, err := queue.Claim(ctx)
	if err != nil || job == nil {
		t.Fatalf("Claim() = %#v, %v", job, err)
	}
	worker, err := NewWorker(queue, processor, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.handle(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := queue.Complete(ctx, job, "", "", time.Second); err != nil {
		t.Fatal(err)
	}

	if fetcher.gotURL != registeredURL {
		t.Fatalf("fetcher URL = %q, want registered source URL %q", fetcher.gotURL, registeredURL)
	}
	var snapshotCount, configCount, versionCount, linkCount int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM source_snapshots WHERE source_id=$1 AND fetch_status='success'`, sourceID).Scan(&snapshotCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM configs`).Scan(&configCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM config_versions`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM source_config_links WHERE source_id=$1 AND config_version_id IS NOT NULL AND last_snapshot_id IS NOT NULL`, sourceID).Scan(&linkCount); err != nil {
		t.Fatal(err)
	}
	if snapshotCount != 1 || configCount != 1 || versionCount != 1 || linkCount != 1 {
		t.Fatalf("snapshot/config/version/link counts = %d/%d/%d/%d", snapshotCount, configCount, versionCount, linkCount)
	}

	var ciphertext []byte
	var keyID string
	var configID string
	if err := db.QueryRow(ctx, `SELECT cv.encrypted_payload, cv.encryption_key_id, c.id::text FROM config_versions cv JOIN configs c ON c.id=cv.config_id`).Scan(&ciphertext, &keyID, &configID); err != nil {
		t.Fatal(err)
	}
	if keyID != "integration-key" {
		t.Fatalf("key id = %q", keyID)
	}
	if strings.Contains(string(ciphertext), "private-token") {
		t.Fatal("database payload contains plaintext credential")
	}
	plain, err := envelope.Open(ciphertext, []byte(configID))
	if err != nil || !strings.Contains(string(plain), "private-token") {
		t.Fatalf("decrypt payload = %q, %v", plain, err)
	}

	var jobStatus, attemptOutcome string
	if err := db.QueryRow(ctx, `SELECT status FROM jobs WHERE id=$1`, job.ID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT outcome FROM job_attempts WHERE job_id=$1 AND attempt_number=$2`, job.ID, job.Attempts).Scan(&attemptOutcome); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "succeeded" || attemptOutcome != "succeeded" {
		t.Fatalf("job/attempt = %s/%s", jobStatus, attemptOutcome)
	}
}

func TestSourceJobRejectsInactiveSourceBeforeFetching(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url, status) VALUES ('web', 'https://feed.example.org/paused', 'paused') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	env, err := NewEnvelope("test", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("z", 32))))
	if err != nil {
		t.Fatal(err)
	}
	fetcher := &fixtureFetcher{body: []byte("vless://x@node.example.org:443")}
	p := newProcessor(db, fetcher, env, 2<<20)
	if err := p.ProcessSource(ctx, sourceID); err == nil {
		t.Fatal("expected inactive source rejection")
	}
	if fetcher.gotURL != "" {
		t.Fatal("inactive source reached fetcher")
	}
}

func TestQueueCompletionRejectsStaleLease(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url) VALUES ('web', 'https://feed.example.org/stale') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(ctx, db, sourceID); err != nil {
		t.Fatal(err)
	}
	queue, err := NewQueue(db, "worker-a", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	job, err := queue.Claim(ctx)
	if err != nil || job == nil {
		t.Fatalf("Claim() = %#v, %v", job, err)
	}
	job.LeaseToken = "00000000-0000-0000-0000-000000000001"
	err = queue.Complete(ctx, job, "", "", time.Millisecond)
	if err == nil {
		t.Fatal("expected stale lease rejection")
	}
}

func TestQueueRetryTracksAttemptsAndEventuallySucceeds(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url) VALUES ('web', 'https://feed.example.org/retry') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(ctx, db, sourceID); err != nil {
		t.Fatal(err)
	}
	queue, err := NewQueue(db, "retry-worker", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	first, err := queue.Claim(ctx)
	if err != nil || first == nil {
		t.Fatalf("first Claim() = %#v, %v", first, err)
	}
	if err := queue.Complete(ctx, first, "retryable", "network_error", time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE jobs SET available_at = now() WHERE id = $1", first.ID); err != nil {
		t.Fatal(err)
	}
	second, err := queue.Claim(ctx)
	if err != nil || second == nil {
		t.Fatalf("second Claim() = %#v, %v", second, err)
	}
	if second.Attempts != 2 {
		t.Fatalf("second attempt number = %d, want 2", second.Attempts)
	}
	if err := queue.Complete(ctx, second, "", "", time.Second); err != nil {
		t.Fatal(err)
	}
	var status string
	var attempts, events int
	if err := db.QueryRow(ctx, "SELECT status, attempts FROM jobs WHERE id = $1", second.ID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM job_attempts WHERE job_id = $1", second.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" || attempts != 2 || events != 2 {
		t.Fatalf("job status/attempts/history = %s/%d/%d", status, attempts, events)
	}
}

func TestQueueRenewLeaseExtendsOnlyCurrentLease(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url) VALUES ('web', 'https://feed.example.org/heartbeat') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(ctx, db, sourceID); err != nil {
		t.Fatal(err)
	}
	queue, err := NewQueue(db, "heartbeat-worker", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	job, err := queue.Claim(ctx)
	if err != nil || job == nil {
		t.Fatalf("Claim() = %#v, %v", job, err)
	}
	var before time.Time
	if err := db.QueryRow(ctx, `SELECT lease_until FROM jobs WHERE id=$1`, job.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := queue.RenewLease(ctx, job); err != nil {
		t.Fatal(err)
	}
	var after time.Time
	if err := db.QueryRow(ctx, `SELECT lease_until FROM jobs WHERE id=$1`, job.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.After(before) {
		t.Fatalf("renewed lease %s is not later than original %s", after, before)
	}
	stale := *job
	stale.LeaseToken = "00000000-0000-0000-0000-000000000001"
	if err := queue.RenewLease(ctx, &stale); err == nil {
		t.Fatal("expected renewal with stale token to fail")
	}
	if err := queue.Complete(ctx, job, "", "", time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestQueueReapsExpiredLeaseAndRejectsOldWorker(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url) VALUES ('web', 'https://feed.example.org/expired') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(ctx, db, sourceID); err != nil {
		t.Fatal(err)
	}
	oldQueue, err := NewQueue(db, "old-worker", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	oldJob, err := oldQueue.Claim(ctx)
	if err != nil || oldJob == nil {
		t.Fatalf("old Claim() = %#v, %v", oldJob, err)
	}
	if _, err := db.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second' WHERE id=$1`, oldJob.ID); err != nil {
		t.Fatal(err)
	}
	newQueue, err := NewQueue(db, "new-worker", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	newJob, err := newQueue.Claim(ctx)
	if err != nil || newJob == nil {
		t.Fatalf("new Claim() = %#v, %v", newJob, err)
	}
	if newJob.ID != oldJob.ID || newJob.Attempts != 2 {
		t.Fatalf("reclaimed job = %s attempt %d; want same job attempt 2", newJob.ID, newJob.Attempts)
	}
	if err := oldQueue.Complete(ctx, oldJob, "", "", time.Millisecond); err == nil {
		t.Fatal("old worker unexpectedly completed a reclaimed job")
	}
	var firstOutcome string
	if err := db.QueryRow(ctx, `SELECT outcome FROM job_attempts WHERE job_id=$1 AND attempt_number=1`, oldJob.ID).Scan(&firstOutcome); err != nil {
		t.Fatal(err)
	}
	if firstOutcome != "lease_expired" {
		t.Fatalf("first attempt outcome = %q, want lease_expired", firstOutcome)
	}
	if err := newQueue.Complete(ctx, newJob, "", "", time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestProcessorPersistsRejectedBodyWithoutReturningRetryableError(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var sourceID string
	if err := db.QueryRow(ctx, `INSERT INTO sources (source_type, canonical_url, status) VALUES ('web', 'https://feed.example.org/rejected', 'active') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("r", 32)))
	envelope, err := NewEnvelope("rejection-test", key)
	if err != nil {
		t.Fatal(err)
	}
	processor := newProcessor(db, &fixtureFetcher{body: []byte("this page has no supported configs")}, envelope, 2<<20)
	if err := processor.ProcessSource(ctx, sourceID); err != nil {
		t.Fatalf("persisted rejection returned an error: %v", err)
	}
	var fetchStatus, errorCode string
	var failures int
	if err := db.QueryRow(ctx, `SELECT ss.fetch_status, ss.error_code, s.consecutive_failures
		FROM source_snapshots ss JOIN sources s ON s.id=ss.source_id
		WHERE ss.source_id=$1 ORDER BY ss.fetched_at DESC LIMIT 1`, sourceID).Scan(&fetchStatus, &errorCode, &failures); err != nil {
		t.Fatal(err)
	}
	if fetchStatus != "rejected" || errorCode != "no_valid_configs" || failures != 1 {
		t.Fatalf("rejection state = %s/%s failures=%d", fetchStatus, errorCode, failures)
	}
}

func TestWorkerShutdownDrainsCurrentJobAndHeartbeatsLease(t *testing.T) {
	db := integrationDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var sourceID string
	if err := db.QueryRow(context.Background(), `INSERT INTO sources (source_type, canonical_url, status) VALUES ('web', 'https://feed.example.org/drain', 'active') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(context.Background(), db, sourceID); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	fetcher := &fixtureFetcher{fetchFn: func(fetchCtx context.Context, _, _ string, _ int64) (collector.FetchResult, error) {
		close(started)
		select {
		case <-release:
			return collector.FetchResult{StatusCode: 200, ContentType: "text/plain", Body: []byte("vless://id@node.example.org:443")}, nil
		case <-fetchCtx.Done():
			return collector.FetchResult{}, fetchCtx.Err()
		}
	}}
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("d", 32)))
	envelope, err := NewEnvelope("drain-test", key)
	if err != nil {
		t.Fatal(err)
	}
	processor := newProcessor(db, fetcher, envelope, 2<<20)
	queue, err := NewQueue(db, "drain-worker", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := NewWorker(queue, processor, nil)
	if err != nil {
		t.Fatal(err)
	}
	worker.pollInterval = 5 * time.Millisecond
	worker.heartbeatInterval = 10 * time.Millisecond
	worker.shutdownGrace = 500 * time.Millisecond
	runDone := make(chan error, 1)
	go func() { runDone <- worker.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start fetching")
	}
	var before time.Time
	if err := db.QueryRow(context.Background(), `SELECT lease_until FROM jobs WHERE dedupe_key=$1`, "collect:"+sourceID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	var after time.Time
	if err := db.QueryRow(context.Background(), `SELECT lease_until FROM jobs WHERE dedupe_key=$1`, "collect:"+sourceID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.After(before) {
		t.Fatalf("worker heartbeat did not extend lease: before=%s after=%s", before, after)
	}
	cancel()
	close(release)
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Worker.Run() = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit after draining current job")
	}
	var status string
	if err := db.QueryRow(context.Background(), `SELECT status FROM jobs WHERE dedupe_key=$1`, "collect:"+sourceID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" {
		t.Fatalf("drained job status = %q, want succeeded", status)
	}
}

func TestWorkerShutdownDeadlineCancelsAndRetriesJob(t *testing.T) {
	db := integrationDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var sourceID string
	if err := db.QueryRow(context.Background(), `INSERT INTO sources (source_type, canonical_url, status) VALUES ('web', 'https://feed.example.org/drain-timeout', 'active') RETURNING id::text`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueSource(context.Background(), db, sourceID); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	fetcher := &fixtureFetcher{fetchFn: func(fetchCtx context.Context, _, _ string, _ int64) (collector.FetchResult, error) {
		close(started)
		<-fetchCtx.Done()
		return collector.FetchResult{}, fetchCtx.Err()
	}}
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("t", 32)))
	envelope, err := NewEnvelope("drain-timeout-test", key)
	if err != nil {
		t.Fatal(err)
	}
	processor := newProcessor(db, fetcher, envelope, 2<<20)
	queue, err := NewQueue(db, "timeout-worker", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := NewWorker(queue, processor, nil)
	if err != nil {
		t.Fatal(err)
	}
	worker.pollInterval = 5 * time.Millisecond
	worker.heartbeatInterval = 10 * time.Millisecond
	worker.shutdownGrace = 40 * time.Millisecond
	runDone := make(chan error, 1)
	go func() { runDone <- worker.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start fetching")
	}
	cancel()
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Worker.Run() = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit after shutdown deadline")
	}
	var status, errorCode, attemptOutcome string
	if err := db.QueryRow(context.Background(), `SELECT j.status, j.last_error_code, a.outcome
		FROM jobs j JOIN job_attempts a ON a.job_id=j.id AND a.attempt_number=1
		WHERE j.dedupe_key=$1`, "collect:"+sourceID).Scan(&status, &errorCode, &attemptOutcome); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || errorCode != "shutdown_timeout" || attemptOutcome != "retryable_failure" {
		t.Fatalf("shutdown result = %s/%s/%s; want queued/shutdown_timeout/retryable_failure", status, errorCode, attemptOutcome)
	}
}

func TestBenchmarkTCPJobUsesPinnedPublicDestinationPolicy(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	envelope, err := NewEnvelope("benchmark-integration", key)
	if err != nil {
		t.Fatal(err)
	}
	var configID string
	if err := db.QueryRow(ctx, `INSERT INTO configs(protocol,fingerprint,status)
		VALUES('vless','benchmark-integration-fingerprint','candidate') RETURNING id::text`).Scan(&configID); err != nil {
		t.Fatal(err)
	}
	plain := []byte("vless://private-credential@127.0.0.1:443?security=tls")
	ciphertext, err := envelope.Seal(plain, []byte(configID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO config_versions(config_id,version_hash,encrypted_payload,encryption_key_id,payload_format_version)
		VALUES($1::uuid,'benchmark-integration-version',$2,'benchmark-integration',1)`, configID, ciphertext); err != nil {
		t.Fatal(err)
	}
	var runID string
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,NULL,'quick','tcp-connect-v1',NULL,'queued','external') RETURNING id::text`, configID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]string{"config_id": configID, "test_run_id": runID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key)
		VALUES('benchmark_tcp','queued',$1,'benchmark',5,2,'benchmark-integration')`, payload); err != nil {
		t.Fatal(err)
	}
	queue, err := NewQueue(db, "benchmark-integration-worker", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	job, err := queue.Claim(ctx)
	if err != nil || job == nil || job.Type != "benchmark_tcp" {
		t.Fatalf("Claim() = %#v, %v", job, err)
	}
	processor := newProcessor(db, nil, envelope, 2<<20)
	worker, err := NewWorker(queue, processor, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.handle(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := queue.Complete(ctx, job, "", "", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var runStatus, resultStatus, errorCode string
	if err := db.QueryRow(ctx, `SELECT tr.status,rs.status,rs.error_code
		FROM test_runs tr JOIN test_results rs ON rs.run_id=tr.id WHERE tr.id=$1::uuid`, runID).
		Scan(&runStatus, &resultStatus, &errorCode); err != nil {
		t.Fatal(err)
	}
	if runStatus != "succeeded" || resultStatus != "failed" || errorCode != "destination_rejected" {
		t.Fatalf("run/result = %s/%s/%s", runStatus, resultStatus, errorCode)
	}
	var stored []byte
	if err := db.QueryRow(ctx, "SELECT encrypted_payload FROM config_versions WHERE config_id=$1::uuid", configID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "private-credential") {
		t.Fatal("encrypted config version contains plaintext credential")
	}
}

func TestIsolatedBenchmarkStorePersistsMetadataAndGuardsTerminalRuns(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	var configID, runID string
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','isolated-store-test') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region) VALUES($1::uuid,NULL,'isolated','isolated-runner-v1',NULL,'queued','external') RETURNING id::text", configID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("i", 32)))
	envelope, err := NewEnvelope("isolated-store-key", key)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewIsolatedBenchmarkStore(db, envelope)
	if err != nil {
		t.Fatal(err)
	}
	active, err := store.IsolatedRunActive(ctx, runID, configID)
	if err != nil || !active {
		t.Fatalf("queued run active = %v, %v", active, err)
	}
	result := runner.Result{Duration: 250 * time.Millisecond}
	if err := store.RecordIsolatedResult(ctx, runID, configID, result, nil); err != nil {
		t.Fatal(err)
	}
	active, err = store.IsolatedRunActive(ctx, runID, configID)
	if err != nil || active {
		t.Fatalf("completed run active = %v, %v", active, err)
	}
	// A recovered queue lease must not duplicate or overwrite a committed result.
	if err := store.RecordIsolatedResult(ctx, runID, configID, result, nil); err != nil {
		t.Fatalf("idempotent result retry: %v", err)
	}
	var runStatus, resultStatus, stage string
	var count int
	var duration int64
	if err := db.QueryRow(ctx, "SELECT status FROM test_runs WHERE id=$1::uuid", runID).Scan(&runStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*),max(stage),max(status),max(execution_duration_ms) FROM test_results WHERE run_id=$1::uuid", runID).Scan(&count, &stage, &resultStatus, &duration); err != nil {
		t.Fatal(err)
	}
	if runStatus != "succeeded" || count != 1 || stage != "isolated_proxy" || resultStatus != "success" || duration != 250 {
		t.Fatalf("persisted isolated result = run:%s count:%d stage:%s status:%s duration_ms:%v", runStatus, count, stage, resultStatus, duration)
	}
}
