package collector

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// AuditDB is implemented by pgxpool.Pool and keeps the audit sink easy to test.
type AuditDB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// PostgresAuditLogger persists only the redacted fields defined by AuditEvent.
type PostgresAuditLogger struct {
	db AuditDB
}

func NewPostgresAuditLogger(db AuditDB) *PostgresAuditLogger {
	return &PostgresAuditLogger{db: db}
}

func (l *PostgresAuditLogger) Record(ctx context.Context, event AuditEvent) error {
	if l == nil || l.db == nil {
		return fmt.Errorf("collector: postgres audit database is nil")
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if !validSourceID(event.SourceID) {
		return ErrInvalidSourceID
	}
	switch event.Type {
	case "fetch_started", "fetch_succeeded", "fetch_failed", "fetch_rejected",
		"security_rejected", "rate_limited", "concurrency_limited", "ops_smoke":
	default:
		return fmt.Errorf("collector: invalid audit event type")
	}
	if len(event.Host) > 253 || len(event.ErrorCode) > 64 {
		return fmt.Errorf("collector: audit field exceeds limit")
	}
	_, err := l.db.Exec(ctx, `
		INSERT INTO collector_audit_events
			(occurred_at, source_id, event_type, host, error_code)
		VALUES ($1, $2, $3, $4, $5)`,
		event.At.UTC(), event.SourceID, event.Type, event.Host, event.ErrorCode)
	if err != nil {
		return fmt.Errorf("collector: persist audit event: %w", err)
	}
	return nil
}
