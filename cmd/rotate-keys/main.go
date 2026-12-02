package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
)

const batchSize = 100

type versionRow struct {
	id, configID, keyID string
	ciphertext          []byte
}

func main() {
	apply := flag.Bool("apply", false, "write re-encrypted payloads; without this flag the command is read-only")
	flag.Parse()
	if err := run(!*apply); err != nil {
		log.Fatal(err)
	}
}

func run(dryRun bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	activeID := os.Getenv("CONFIG_ENCRYPTION_ACTIVE_KEY_ID")
	keyringPath := os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE")
	if activeID == "" || keyringPath == "" {
		return fmt.Errorf("CONFIG_ENCRYPTION_ACTIVE_KEY_ID and CONFIG_ENCRYPTION_KEYS_FILE are required")
	}
	envelope, err := pipeline.LoadKeyringFile(activeID, keyringPath)
	if err != nil {
		return fmt.Errorf("load encryption keyring: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	db, err := storage.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns, cfg.DatabaseConnectTTL)
	if err != nil {
		return err
	}
	defer db.Close()

	var cursor string
	var total int64
	for {
		tx, err := db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin rotation batch: %w", err)
		}
		query := "SELECT id::text, config_id::text, encrypted_payload, COALESCE(encryption_key_id, '') " +
			"FROM config_versions " +
			"WHERE (NULLIF($1, '')::uuid IS NULL OR id > NULLIF($1, '')::uuid) " +
			"AND encryption_key_id IS DISTINCT FROM $2 " +
			"ORDER BY id LIMIT $3"
		if !dryRun {
			query += " FOR UPDATE"
		}
		rows, err := tx.Query(ctx, query, cursor, activeID, batchSize)
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("read rotation batch: %w", err)
		}
		batch := make([]versionRow, 0, batchSize)
		for rows.Next() {
			var row versionRow
			if err := rows.Scan(&row.id, &row.configID, &row.ciphertext, &row.keyID); err != nil {
				rows.Close()
				_ = tx.Rollback(ctx)
				return fmt.Errorf("scan config version: %w", err)
			}
			batch = append(batch, row)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("read config versions: %w", rowsErr)
		}
		if len(batch) == 0 {
			if err := tx.Commit(ctx); err != nil {
				return err
			}
			break
		}
		for _, row := range batch {
			plain, err := envelope.OpenWithKeyID(row.keyID, row.ciphertext, []byte(row.configID))
			if err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("decrypt config version %s with key ID %q: %w", row.id, row.keyID, err)
			}
			if !dryRun {
				sealed, err := envelope.Seal(plain, []byte(row.configID))
				if err != nil {
					_ = tx.Rollback(ctx)
					return fmt.Errorf("encrypt config version %s with active key: %w", row.id, err)
				}
				tag, err := tx.Exec(ctx, "UPDATE config_versions "+
					"SET encrypted_payload = $1, encryption_key_id = $2 "+
					"WHERE id = $3::uuid AND encryption_key_id IS NOT DISTINCT FROM NULLIF($4, '')",
					sealed, activeID, row.id, row.keyID)
				if err != nil {
					_ = tx.Rollback(ctx)
					return fmt.Errorf("update config version %s: %w", row.id, err)
				}
				if tag.RowsAffected() != 1 {
					_ = tx.Rollback(ctx)
					return fmt.Errorf("config version %s changed during key rotation; refusing to continue", row.id)
				}
			}
			cursor = row.id
			total++
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit rotation batch: %w", err)
		}
	}
	mode := "rotated"
	if dryRun {
		mode = "validated; no rows changed"
	}
	log.Printf("encryption key rotation %s: %d config versions", mode, total)
	return nil
}
