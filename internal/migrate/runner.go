package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Runner struct {
	Files fs.FS
	Dir   string
}

type migration struct {
	version int64
	name    string
	sql     []byte
	hash    string
}

func (r Runner) Apply(ctx context.Context, conn *pgx.Conn) error {
	if r.Files == nil {
		return fmt.Errorf("migration filesystem is required")
	}
	dir := r.Dir
	if dir == "" {
		dir = "."
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version BIGINT PRIMARY KEY,
		checksum TEXT,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("ensure migration table: %w", err)
	}
	if _, err := conn.Exec(ctx, "ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS checksum TEXT"); err != nil {
		return fmt.Errorf("upgrade migration metadata: %w", err)
	}

	migrations, err := r.load(dir)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		var stored pgtype.Text
		err := conn.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version = $1", m.version).Scan(&stored)
		if err == nil {
			if stored.Valid && stored.String != m.hash {
				return fmt.Errorf("migration %d checksum mismatch; refusing to continue", m.version)
			}
			if !stored.Valid {
				if _, err := conn.Exec(ctx, "UPDATE schema_migrations SET checksum = $1 WHERE version = $2 AND checksum IS NULL", m.hash, m.version); err != nil {
					return fmt.Errorf("adopt legacy migration %d checksum: %w", m.version, err)
				}
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check migration %d: %w", m.version, err)
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(ctx, string(m.sql), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("execute migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations(version, checksum) VALUES ($1, $2) ON CONFLICT (version) DO UPDATE SET checksum = EXCLUDED.checksum WHERE schema_migrations.checksum IS NULL", m.version, m.hash); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

func (r Runner) load(dir string) ([]migration, error) {
	entries, err := fs.ReadDir(r.Files, dir)
	if err != nil {
		return nil, fmt.Errorf("read migration directory: %w", err)
	}
	var result []migration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		name := entry.Name()
		prefix := strings.SplitN(name, "_", 2)[0]
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || version < 1 || !strings.Contains(name, "_") {
			return nil, fmt.Errorf("invalid migration filename %q: expected numeric prefix and description", name)
		}
		content, err := fs.ReadFile(r.Files, filepath.ToSlash(filepath.Join(dir, name)))
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", name, err)
		}
		sum := sha256.Sum256(content)
		result = append(result, migration{version: version, name: name, sql: content, hash: hex.EncodeToString(sum[:])})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].version < result[j].version })
	for i := 1; i < len(result); i++ {
		if result[i-1].version == result[i].version {
			return nil, fmt.Errorf("duplicate migration version %d", result[i].version)
		}
	}
	return result, nil
}

const LockID int64 = 0x43484D4947524154

func AcquireLock(ctx context.Context, conn *pgx.Conn) error {
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", LockID); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	return nil
}

func ReleaseLock(ctx context.Context, conn *pgx.Conn) error {
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", LockID); err != nil {
		return fmt.Errorf("release migration lock: %w", err)
	}
	return nil
}
