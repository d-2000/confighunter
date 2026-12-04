package configmanager

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const manualSourceURL = "https://manual.invalid/confighunter-imports"

type Manager struct {
	db       *pgxpool.Pool
	envelope *pipeline.Envelope
}

type ImportReport struct {
	TotalLines int
	Accepted   int
	Duplicates int
	Rejected   int
	Existing   int
	New        int
	Imported   int
}

func New(db *pgxpool.Pool, envelope *pipeline.Envelope) (*Manager, error) {
	if db == nil || envelope == nil || envelope.KeyID() == "" {
		return nil, errors.New("configmanager: database and active encryption envelope are required")
	}
	return &Manager{db: db, envelope: envelope}, nil
}

// Preview parses an import without writing to the database or retaining the
// submitted payload. It reports in-batch duplicates; use PreviewContext when
// the caller also needs to distinguish configs already stored in the database.
func (m *Manager) Preview(body []byte) (ImportReport, error) {
	if m == nil {
		return ImportReport{}, errors.New("configmanager: manager is not initialized")
	}
	parsed, err := pipeline.ParseConfigBatch(body)
	report := ImportReport{TotalLines: parsed.TotalLines, Accepted: parsed.Accepted,
		Duplicates: parsed.Duplicates, Rejected: parsed.Rejected, New: parsed.Accepted}
	if err != nil {
		return report, err
	}
	return report, nil
}

// PreviewContext is read-only and adds database-level duplicate detection.
func (m *Manager) PreviewContext(ctx context.Context, body []byte) (ImportReport, error) {
	if m == nil || m.db == nil {
		return ImportReport{}, errors.New("configmanager: manager is not initialized")
	}
	report, err := m.Preview(body)
	if err != nil {
		return report, err
	}
	parsed, err := pipeline.ParseConfigBatch(body)
	if err != nil {
		return report, err
	}
	fingerprints := make([]string, 0, len(parsed.Configs))
	for _, cfg := range parsed.Configs {
		fingerprints = append(fingerprints, cfg.Fingerprint)
	}
	rows, err := m.db.Query(ctx, `SELECT fingerprint FROM configs WHERE fingerprint = ANY($1)`, fingerprints)
	if err != nil {
		return ImportReport{}, fmt.Errorf("configmanager: preview existing configs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fingerprint string
		if err := rows.Scan(&fingerprint); err != nil {
			return ImportReport{}, fmt.Errorf("configmanager: scan existing config: %w", err)
		}
		report.Existing++
	}
	if err := rows.Err(); err != nil {
		return ImportReport{}, fmt.Errorf("configmanager: iterate existing configs: %w", err)
	}
	report.New = report.Accepted - report.Existing
	return report, nil
}

// Import reparses and persists the batch atomically. Manual entries are linked
// to a disabled synthetic source and remain private until reviewed for publication.
func (m *Manager) Import(ctx context.Context, body []byte) (ImportReport, error) {
	if m == nil || m.db == nil || m.envelope == nil {
		return ImportReport{}, errors.New("configmanager: manager is not initialized")
	}
	parsed, err := pipeline.ParseConfigBatch(body)
	if err != nil {
		return ImportReport{}, err
	}
	report := ImportReport{TotalLines: parsed.TotalLines, Accepted: parsed.Accepted,
		Duplicates: parsed.Duplicates, Rejected: parsed.Rejected}

	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return report, fmt.Errorf("configmanager: begin import: %w", err)
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO sources (source_type, canonical_url, status, discovered_by, display_name, description)
		VALUES ('manual', $1, 'disabled', 'manual', 'Manual imports',
			'Internal origin for manager-submitted configs; never fetched by the collector')
		ON CONFLICT (canonical_url) DO NOTHING`, manualSourceURL)
	if err != nil {
		return report, fmt.Errorf("configmanager: ensure manual source: %w", err)
	}
	var sourceID, sourceType, sourceStatus string
	if err := tx.QueryRow(ctx, `SELECT id::text, source_type, status FROM sources WHERE canonical_url=$1`, manualSourceURL).
		Scan(&sourceID, &sourceType, &sourceStatus); err != nil {
		return report, fmt.Errorf("configmanager: load manual source: %w", err)
	}
	if sourceType != "manual" || sourceStatus != "disabled" {
		return report, errors.New("configmanager: reserved manual source is not in the expected disabled state")
	}

	for _, cfg := range parsed.Configs {
		if len(cfg.Canonical) == 0 || len(cfg.Fingerprint) != 64 {
			return report, errors.New("configmanager: parser returned an invalid canonical config")
		}
		if _, err := hex.DecodeString(cfg.Fingerprint); err != nil {
			return report, errors.New("configmanager: parser returned an invalid fingerprint")
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM configs WHERE fingerprint=$1)`, cfg.Fingerprint).Scan(&exists); err != nil {
			return report, fmt.Errorf("configmanager: check existing config: %w", err)
		}
		if exists {
			report.Existing++
		} else {
			report.New++
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO configs
				(protocol, fingerprint, status, fingerprint_algorithm, canonicalization_version,
				 first_seen_at, last_seen_at, visibility, display_name)
			VALUES ($1, $2, 'candidate', 'sha256', $4, now(), now(), 'private', $3)
			ON CONFLICT (fingerprint) DO UPDATE SET
				last_seen_at=now(), canonicalization_version=GREATEST(configs.canonicalization_version, EXCLUDED.canonicalization_version)`,
			cfg.Protocol, cfg.Fingerprint, "manual-"+cfg.Fingerprint[:8], pipeline.CanonicalizationVersion)
		if err != nil {
			return report, fmt.Errorf("configmanager: upsert config: %w", err)
		}
		var configID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM configs WHERE fingerprint=$1`, cfg.Fingerprint).Scan(&configID); err != nil {
			return report, fmt.Errorf("configmanager: load config identity: %w", err)
		}
		ciphertext, err := m.envelope.Seal(cfg.Canonical, []byte(configID))
		if err != nil {
			return report, fmt.Errorf("configmanager: encrypt config: %w", err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO config_versions
				(config_id, version_hash, encrypted_payload, encryption_key_id,
				 payload_format_version, first_seen_at, last_seen_at)
			VALUES ($1, $2, $3, $4, 1, now(), now())
			ON CONFLICT (config_id, version_hash) DO UPDATE SET last_seen_at=now()`,
			configID, cfg.Fingerprint, ciphertext, m.envelope.KeyID())
		if err != nil {
			return report, fmt.Errorf("configmanager: persist encrypted version: %w", err)
		}
		var versionID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM config_versions WHERE config_id=$1 AND version_hash=$2`,
			configID, cfg.Fingerprint).Scan(&versionID); err != nil {
			return report, fmt.Errorf("configmanager: load version identity: %w", err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO source_config_links
				(source_id, config_id, first_seen_at, last_seen_at, config_version_id, sightings)
			VALUES ($1, $2, now(), now(), $3, 1)
			ON CONFLICT (source_id, config_id) DO UPDATE SET
				last_seen_at=now(), config_version_id=EXCLUDED.config_version_id,
				sightings=source_config_links.sightings+1`,
			sourceID, configID, versionID)
		if err != nil {
			return report, fmt.Errorf("configmanager: link manual origin: %w", err)
		}
		report.Imported++
	}

	if err := tx.Commit(ctx); err != nil {
		return report, fmt.Errorf("configmanager: commit import: %w", err)
	}
	return report, nil
}

func NormalizeTags(tags []string) ([]string, error) {
	if len(tags) > 32 {
		return nil, errors.New("configmanager: at most 32 tags are allowed")
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || len(tag) > 32 {
			return nil, errors.New("configmanager: tag length is invalid")
		}
		for _, r := range tag {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' {
				return nil, errors.New("configmanager: tags may contain only letters, numbers, dash, and underscore")
			}
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out, nil
}
