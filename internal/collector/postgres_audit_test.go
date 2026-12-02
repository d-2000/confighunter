package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type auditDBFunc func(context.Context, string, ...any) (pgconn.CommandTag, error)

func (f auditDBFunc) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	return f(ctx, query, args...)
}

func TestPostgresAuditLoggerPersistsOnlyRedactedFields(t *testing.T) {
	called := false
	db := auditDBFunc(func(_ context.Context, query string, args ...any) (pgconn.CommandTag, error) {
		called = true
		if strings.Contains(query, "url") || strings.Contains(query, "body") {
			t.Fatalf("audit query includes forbidden fields: %s", query)
		}
		if len(args) != 5 {
			t.Fatalf("got %d args, want 5", len(args))
		}
		if args[1] != "source-1" || args[2] != "security_rejected" ||
			args[3] != "source.example.com" || args[4] != "unsafe_url" {
			t.Fatalf("unexpected audit args: %#v", args)
		}
		if args[0].(time.Time).IsZero() {
			t.Fatal("event timestamp must be set")
		}
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	})
	logger := NewPostgresAuditLogger(db)
	err := logger.Record(context.Background(), AuditEvent{
		SourceID: "source-1", Type: "security_rejected",
		Host: "source.example.com", ErrorCode: "unsafe_url",
	})
	if err != nil || !called {
		t.Fatalf("Record() err=%v called=%v", err, called)
	}
}

func TestPostgresAuditLoggerPropagatesPersistenceFailure(t *testing.T) {
	want := errors.New("database unavailable")
	logger := NewPostgresAuditLogger(auditDBFunc(func(context.Context, string, ...any) (pgconn.CommandTag, error) {
		return pgconn.CommandTag{}, want
	}))
	err := logger.Record(context.Background(), AuditEvent{
		SourceID: "source-1", Type: "fetch_started",
	})
	if !errors.Is(err, want) {
		t.Fatalf("Record() error = %v, want wrapped database error", err)
	}
}

func TestPostgresAuditLoggerRejectsInvalidEvents(t *testing.T) {
	logger := NewPostgresAuditLogger(auditDBFunc(func(context.Context, string, ...any) (pgconn.CommandTag, error) {
		t.Fatal("invalid audit event must not reach database")
		return pgconn.CommandTag{}, nil
	}))
	for _, event := range []AuditEvent{
		{SourceID: "bad source", Type: "fetch_started"},
		{SourceID: "source-1", Type: "unknown"},
		{SourceID: "source-1", Type: "fetch_started", Host: strings.Repeat("a", 254)},
	} {
		if err := logger.Record(context.Background(), event); err == nil {
			t.Errorf("expected invalid event rejection: %#v", event)
		}
	}
}
