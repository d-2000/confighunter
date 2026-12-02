package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/d-2000/confighunter/internal/config"
	"github.com/jackc/pgx/v5"
)

const migrationVersion int64 = 1
const advisoryLockID int64 = 0x43484D4947524154 // "CHMIGRAT"

func main() {
	cfg, err := config.Load()
	if err != nil { log.Fatal(err) }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil { log.Fatalf("connect database: %v", err) }
	defer conn.Close(context.Background())

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisoryLockID); err != nil {
		log.Fatalf("acquire migration lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", advisoryLockID)
	}()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version BIGINT PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		log.Fatalf("ensure migration table: %v", err)
	}

	var applied bool
	err = conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", migrationVersion).Scan(&applied)
	if err != nil { log.Fatalf("check migration version: %v", err) }
	if applied {
		fmt.Printf("migration %d already applied; nothing to do\n", migrationVersion)
		return
	}

	sql, err := os.ReadFile("migrations/000001_initial.sql")
	if err != nil { log.Fatalf("read migration: %v", err) }

	tx, err := conn.Begin(ctx)
	if err != nil { log.Fatalf("begin migration: %v", err) }
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, string(sql), pgx.QueryExecModeSimpleProtocol); err != nil {
		if errors.Is(err, context.DeadlineExceeded) { log.Fatalf("migration timed out: %v", err) }
		log.Fatalf("apply migration %d: %v", migrationVersion, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES ($1) ON CONFLICT DO NOTHING", migrationVersion); err != nil {
		log.Fatalf("record migration: %v", err)
	}
	if err := tx.Commit(ctx); err != nil { log.Fatalf("commit migration: %v", err) }
	fmt.Printf("migration %d applied successfully\n", migrationVersion)
}
