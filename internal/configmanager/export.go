package configmanager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
)

var ErrInvalidExportRequest = errors.New("configmanager: invalid export request")

type ConfigVersion struct {
	ID          string    `json:"id"`
	VersionHash string    `json:"version_hash"`
	CreatedAt   time.Time `json:"created_at"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

const maxExportConfigs = 500

// ListVersions returns metadata only. Encrypted payloads and key identifiers
// are never included in the response.
func (m *Manager) ListVersions(ctx context.Context, configID string) ([]ConfigVersion, error) {
	if m == nil || m.db == nil || !validUUID(configID) {
		return nil, ErrInvalidMetadata
	}
	configID = strings.ToLower(configID)
	var exists bool
	if err := m.db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM configs WHERE id=$1::uuid)", configID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("configmanager: check config for versions: %w", err)
	}
	if !exists {
		return nil, pgx.ErrNoRows
	}
	rows, err := m.db.Query(ctx, `
		SELECT id::text, version_hash, created_at, first_seen_at, last_seen_at
		FROM config_versions
		WHERE config_id=$1::uuid
		ORDER BY created_at DESC, id DESC`, configID)
	if err != nil {
		return nil, fmt.Errorf("configmanager: list config versions: %w", err)
	}
	defer rows.Close()
	versions := make([]ConfigVersion, 0)
	for rows.Next() {
		var item ConfigVersion
		if err := rows.Scan(&item.ID, &item.VersionHash, &item.CreatedAt, &item.FirstSeenAt, &item.LastSeenAt); err != nil {
			return nil, fmt.Errorf("configmanager: scan config version: %w", err)
		}
		versions = append(versions, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("configmanager: iterate config versions: %w", err)
	}
	return versions, nil
}

// DownloadVersion decrypts exactly the requested version and records the
// download in the same transaction. The caller must be an authenticated admin.
func (m *Manager) DownloadVersion(ctx context.Context, configID, versionID, actor string) ([]byte, error) {
	if m == nil || m.db == nil || m.envelope == nil || !validUUID(configID) || !validUUID(versionID) {
		return nil, ErrInvalidMetadata
	}
	configID = strings.ToLower(configID)
	versionID = strings.ToLower(versionID)
	actor = strings.TrimSpace(actor)
	if actor == "" || len(actor) > 128 {
		return nil, ErrInvalidMetadata
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("configmanager: begin version download: %w", err)
	}
	defer tx.Rollback(ctx)

	var protocol, versionHash, keyID string
	var ciphertext []byte
	err = tx.QueryRow(ctx, `
		SELECT c.protocol, v.version_hash, COALESCE(v.encryption_key_id, ''), v.encrypted_payload
		FROM config_versions v
		JOIN configs c ON c.id=v.config_id
		WHERE c.id=$1::uuid AND v.id=$2::uuid
		FOR SHARE OF c, v`, configID, versionID).Scan(&protocol, &versionHash, &keyID, &ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, pgx.ErrNoRows
	}
	if err != nil {
		return nil, fmt.Errorf("configmanager: load encrypted config version: %w", err)
	}
	if keyID == "" {
		return nil, errors.New("configmanager: config version has no encryption key identifier")
	}
	plaintext, err := m.envelope.OpenWithKeyID(keyID, ciphertext, []byte(configID))
	if err != nil {
		return nil, fmt.Errorf("configmanager: decrypt config version: %w", err)
	}
	content, err := formatExportContent(protocol, versionHash, plaintext)
	if err != nil {
		return nil, err
	}
	metadata, err := json.Marshal(map[string]string{"config_id": configID, "version_id": versionID})
	if err != nil {
		return nil, fmt.Errorf("configmanager: encode version download audit: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_logs(actor, action, metadata) VALUES ($1, 'config.version.downloaded', $2::jsonb)", actor, string(metadata)); err != nil {
		return nil, fmt.Errorf("configmanager: audit version download: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("configmanager: commit version download: %w", err)
	}
	return content, nil
}

// ExportLatest exports the latest stored version for each explicitly selected
// config ID as a newline-delimited subscription file. It fails closed if any
// selected config or decrypting key is unavailable.
func (m *Manager) ExportLatest(ctx context.Context, configIDs []string, actor string) ([]byte, error) {
	if m == nil || m.db == nil || m.envelope == nil || len(configIDs) == 0 || len(configIDs) > maxExportConfigs {
		return nil, ErrInvalidExportRequest
	}
	actor = strings.TrimSpace(actor)
	if actor == "" || len(actor) > 128 {
		return nil, ErrInvalidExportRequest
	}
	seen := make(map[string]struct{}, len(configIDs))
	normalizedIDs := make([]string, len(configIDs))
	for i, id := range configIDs {
		if !validUUID(id) {
			return nil, ErrInvalidExportRequest
		}
		id = strings.ToLower(id)
		normalizedIDs[i] = id
		if _, exists := seen[id]; exists {
			return nil, ErrInvalidExportRequest
		}
		seen[id] = struct{}{}
	}
	configIDs = normalizedIDs

	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("configmanager: begin config export: %w", err)
	}
	defer tx.Rollback(ctx)

	type exportRow struct {
		protocol string
		hash     string
		keyID    string
		cipher   []byte
	}
	selected := make(map[string]exportRow, len(configIDs))
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (c.id)
			c.id::text, c.protocol, v.version_hash, v.encryption_key_id, v.encrypted_payload
		FROM configs c
		JOIN config_versions v ON v.config_id=c.id
		WHERE c.id::text = ANY($1::text[])
		ORDER BY c.id, v.created_at DESC, v.id DESC`, configIDs)
	if err != nil {
		return nil, fmt.Errorf("configmanager: query config export: %w", err)
	}
	for rows.Next() {
		var id string
		var item exportRow
		if err := rows.Scan(&id, &item.protocol, &item.hash, &item.keyID, &item.cipher); err != nil {
			rows.Close()
			return nil, fmt.Errorf("configmanager: scan config export: %w", err)
		}
		selected[id] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("configmanager: iterate config export: %w", err)
	}
	rows.Close()
	if len(selected) != len(configIDs) {
		return nil, pgx.ErrNoRows
	}

	var output bytes.Buffer
	for _, id := range configIDs {
		item := selected[id]
		if item.keyID == "" {
			return nil, errors.New("configmanager: selected config version has no encryption key identifier")
		}
		plaintext, err := m.envelope.OpenWithKeyID(item.keyID, item.cipher, []byte(id))
		if err != nil {
			return nil, fmt.Errorf("configmanager: decrypt selected config version: %w", err)
		}
		content, err := formatExportContent(item.protocol, item.hash, plaintext)
		if err != nil {
			return nil, err
		}
		output.Write(content)
		output.WriteByte('\n')
	}
	metadata, err := json.Marshal(map[string]any{"config_count": len(configIDs), "config_ids": configIDs})
	if err != nil {
		return nil, fmt.Errorf("configmanager: encode config export audit: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_logs(actor, action, metadata) VALUES ($1, 'config.exported', $2::jsonb)", actor, string(metadata)); err != nil {
		return nil, fmt.Errorf("configmanager: audit config export: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("configmanager: commit config export: %w", err)
	}
	return output.Bytes(), nil
}

func formatExportContent(protocol, expectedHash string, plaintext []byte) ([]byte, error) {
	sum := sha256.Sum256(plaintext)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), expectedHash) {
		return nil, errors.New("configmanager: decrypted config version failed integrity verification")
	}
	if len(plaintext) == 0 || bytes.ContainsAny(plaintext, "\r\n") && protocol != "vmess" {
		return nil, errors.New("configmanager: decrypted config version has invalid export content")
	}
	if protocol == "vmess" {
		return []byte("vmess://" + base64.StdEncoding.EncodeToString(plaintext)), nil
	}
	return append([]byte(nil), plaintext...), nil
}
