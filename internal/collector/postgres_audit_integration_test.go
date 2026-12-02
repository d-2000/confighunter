package collector

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
)

func TestPostgresAuditLoggerPersistsRedactedEvent(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := storage.Open(ctx, dsn, 2, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	const integrationLockID int64 = 0x4348494E54454752
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		_ = conn.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(unlockCtx)
	})
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		_ = conn.Close(ctx)
		t.Fatal(err)
	}

	sourceID := fmt.Sprintf("audit-integration-%d", time.Now().UnixNano())
	logger := NewPostgresAuditLogger(db)
	if err := logger.Record(ctx, AuditEvent{
		SourceID: sourceID, Type: "ops_smoke",
		Host: "ops-smoke.invalid", ErrorCode: "sentinel_job_processed",
	}); err != nil {
		t.Fatal(err)
	}
	var eventType, host, code string
	var occurredAt time.Time
	err = db.QueryRow(ctx, "SELECT event_type, host, error_code, occurred_at "+
		"FROM collector_audit_events WHERE source_id = $1", sourceID).
		Scan(&eventType, &host, &code, &occurredAt)
	if err != nil {
		t.Fatal(err)
	}
	if eventType != "ops_smoke" || host != "ops-smoke.invalid" || code != "sentinel_job_processed" || occurredAt.IsZero() {
		t.Fatalf("unexpected persisted audit event: %q %q %q %v", eventType, host, code, occurredAt)
	}
}
