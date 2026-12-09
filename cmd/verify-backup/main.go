package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	activeKeyID := os.Getenv("CONFIG_ENCRYPTION_ACTIVE_KEY_ID")
	keyringPath := os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE")
	if activeKeyID == "" || keyringPath == "" {
		return fmt.Errorf("CONFIG_ENCRYPTION_ACTIVE_KEY_ID and CONFIG_ENCRYPTION_KEYS_FILE are required")
	}
	envelope, err := pipeline.LoadKeyringFile(activeKeyID, keyringPath)
	if err != nil {
		return fmt.Errorf("load recovered keyring: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	db, err := storage.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns, cfg.DatabaseConnectTTL)
	if err != nil {
		return err
	}
	defer db.Close()

	rows, err := db.Query(ctx, "SELECT id::text, config_id::text, version_hash, COALESCE(encryption_key_id, ''), encrypted_payload FROM config_versions ORDER BY id")
	if err != nil {
		return fmt.Errorf("query restored config versions: %w", err)
	}
	defer rows.Close()

	var checked int64
	for rows.Next() {
		var versionID, configID, expectedHash, keyID string
		var ciphertext []byte
		if err := rows.Scan(&versionID, &configID, &expectedHash, &keyID, &ciphertext); err != nil {
			return fmt.Errorf("scan restored config version: %w", err)
		}
		if keyID == "" {
			return fmt.Errorf("config version %s has no encryption key identifier", versionID)
		}
		plaintext, err := envelope.OpenWithKeyID(keyID, ciphertext, []byte(configID))
		if err != nil {
			return fmt.Errorf("decrypt restored config version %s: %w", versionID, err)
		}
		sum := sha256.Sum256(plaintext)
		if hex.EncodeToString(sum[:]) != expectedHash {
			return fmt.Errorf("restored config version %s failed SHA-256 integrity verification", versionID)
		}
		checked++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate restored config versions: %w", err)
	}
	log.Printf("backup verification succeeded: %d encrypted config versions decrypted and integrity-checked", checked)
	return nil
}
