package api

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgconn"
)

// auditExecer is satisfied by both *pgxpool.Pool and pgx.Tx.
type auditExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// writeAudit records an administrative event. Metadata is marshalled in Go and
// cast to jsonb, because PostgreSQL cannot infer parameter types inside
// jsonb_build_object(...) and rejects such statements at prepare time.
func writeAudit(ctx context.Context, db auditExecer, actor, action string, metadata map[string]any) error {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,$2,$3::jsonb)", actor, action, string(raw))
	return err
}
