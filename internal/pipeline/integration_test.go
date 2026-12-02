package pipeline

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixtureFetcher struct {
	body   []byte
	gotURL string
}

func (f *fixtureFetcher) Fetch(_ context.Context, _ string, rawURL string, _ int64) (collector.FetchResult, error) {
	f.gotURL = rawURL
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
	_, err = db.Exec(ctx, `TRUNCATE collector_audit_events, job_events, job_attempts, jobs, source_config_links, config_versions, configs, source_snapshots, sources CASCADE`)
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
