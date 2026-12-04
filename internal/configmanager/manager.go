package configmanager

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const manualSourceURL = "https://manual.invalid/confighunter-imports"

var (
	ErrInvalidBatch    = errors.New("configmanager: invalid config batch")
	ErrInvalidFilter   = errors.New("configmanager: invalid config filter")
	ErrInvalidMetadata = errors.New("configmanager: invalid metadata update")
)

type Manager struct {
	db       *pgxpool.Pool
	envelope *pipeline.Envelope
}

type ImportReport struct {
	TotalLines int `json:"total_lines"`
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
	Rejected   int `json:"rejected"`
	Existing   int `json:"existing"`
	New        int `json:"new"`
	Imported   int `json:"imported"`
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
		return report, fmt.Errorf("%w: %v", ErrInvalidBatch, err)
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
	return m.ImportWithActor(ctx, body, "system")
}

func (m *Manager) ImportWithActor(ctx context.Context, body []byte, actor string) (ImportReport, error) {
	if m == nil || m.db == nil || m.envelope == nil {
		return ImportReport{}, errors.New("configmanager: manager is not initialized")
	}
	parsed, err := pipeline.ParseConfigBatch(body)
	if err != nil {
		return ImportReport{}, fmt.Errorf("%w: %v", ErrInvalidBatch, err)
	}
	report := ImportReport{TotalLines: parsed.TotalLines, Accepted: parsed.Accepted,
		Duplicates: parsed.Duplicates, Rejected: parsed.Rejected}
	actor = strings.TrimSpace(actor)
	if actor == "" || len(actor) > 128 {
		return report, errors.New("configmanager: valid audit actor is required")
	}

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

	audit, err := json.Marshal(map[string]any{
		"imported": report.Imported, "accepted": report.Accepted,
		"duplicates": report.Duplicates, "rejected": report.Rejected,
	})
	if err != nil {
		return report, fmt.Errorf("configmanager: encode import audit: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_logs(actor, action, metadata) VALUES ($1, 'config.imported', $2::jsonb)", actor, string(audit)); err != nil {
		return report, fmt.Errorf("configmanager: audit import: %w", err)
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

type ConfigFilter struct {
	Protocol   string
	Status     string
	Visibility string
	Tag        string
	Limit      int
	Offset     int
}

type Config struct {
	ID           string    `json:"id"`
	Protocol     string    `json:"protocol"`
	Fingerprint  string    `json:"fingerprint"`
	Status       string    `json:"status"`
	DisplayName  string    `json:"display_name"`
	Notes        string    `json:"notes"`
	Tags         []string  `json:"tags"`
	Visibility   string    `json:"visibility"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	CreatedAt    time.Time `json:"created_at"`
	VersionCount int       `json:"version_count,omitempty"`
	SourceCount  int       `json:"source_count,omitempty"`
}

type ConfigPage struct {
	Items  []Config `json:"items"`
	Total  int      `json:"total"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}

type MetadataPatch struct {
	DisplayName *string   `json:"display_name"`
	Notes       *string   `json:"notes"`
	Tags        *[]string `json:"tags"`
	Visibility  *string   `json:"visibility"`
	Status      *string   `json:"status"`
}

func (m *Manager) List(ctx context.Context, filter ConfigFilter) (ConfigPage, error) {
	if m == nil || m.db == nil {
		return ConfigPage{}, errors.New("configmanager: manager is not initialized")
	}
	if filter.Protocol != "" && len(filter.Protocol) > 32 {
		return ConfigPage{}, ErrInvalidFilter
	}
	if filter.Status != "" && !validConfigStatus(filter.Status) {
		return ConfigPage{}, ErrInvalidFilter
	}
	if filter.Visibility != "" && !validVisibility(filter.Visibility, true) {
		return ConfigPage{}, ErrInvalidFilter
	}
	if filter.Tag != "" {
		tags, err := NormalizeTags([]string{filter.Tag})
		if err != nil || len(tags) != 1 {
			return ConfigPage{}, ErrInvalidFilter
		}
		filter.Tag = tags[0]
	}
	if filter.Limit < 1 {
		filter.Limit = 50
	} else if filter.Limit > 100 {
		filter.Limit = 100
	}
	if filter.Offset < 0 || filter.Offset > 100000 {
		return ConfigPage{}, ErrInvalidFilter
	}
	var total int
	if err := m.db.QueryRow(ctx, `
		SELECT count(*) FROM configs
		WHERE ($1 = '' OR protocol = $1)
		  AND ($2 = '' OR status = $2)
		  AND ($3 = '' OR visibility = $3)
		  AND ($4 = '' OR $4 = ANY(tags))`,
		filter.Protocol, filter.Status, filter.Visibility, filter.Tag).Scan(&total); err != nil {
		return ConfigPage{}, fmt.Errorf("configmanager: count configs: %w", err)
	}
	rows, err := m.db.Query(ctx, `
		SELECT id::text, protocol, fingerprint, status, COALESCE(display_name, ''),
			COALESCE(notes, ''), tags, visibility, first_seen_at, last_seen_at, created_at
		FROM configs
		WHERE ($1 = '' OR protocol = $1)
		  AND ($2 = '' OR status = $2)
		  AND ($3 = '' OR visibility = $3)
		  AND ($4 = '' OR $4 = ANY(tags))
		ORDER BY last_seen_at DESC, id DESC
		LIMIT $5 OFFSET $6`,
		filter.Protocol, filter.Status, filter.Visibility, filter.Tag, filter.Limit, filter.Offset)
	if err != nil {
		return ConfigPage{}, fmt.Errorf("configmanager: list configs: %w", err)
	}
	defer rows.Close()
	items := make([]Config, 0)
	for rows.Next() {
		var item Config
		if err := rows.Scan(&item.ID, &item.Protocol, &item.Fingerprint, &item.Status,
			&item.DisplayName, &item.Notes, &item.Tags, &item.Visibility,
			&item.FirstSeenAt, &item.LastSeenAt, &item.CreatedAt); err != nil {
			return ConfigPage{}, fmt.Errorf("configmanager: scan config: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return ConfigPage{}, fmt.Errorf("configmanager: iterate configs: %w", err)
	}
	return ConfigPage{Items: items, Total: total, Limit: filter.Limit, Offset: filter.Offset}, nil
}

func (m *Manager) Get(ctx context.Context, id string) (Config, error) {
	if m == nil || m.db == nil || !validUUID(id) {
		return Config{}, ErrInvalidMetadata
	}
	var item Config
	err := m.db.QueryRow(ctx, `
		SELECT c.id::text, c.protocol, c.fingerprint, c.status, COALESCE(c.display_name, ''),
			COALESCE(c.notes, ''), c.tags, c.visibility, c.first_seen_at, c.last_seen_at,
			c.created_at,
			(SELECT count(*) FROM config_versions v WHERE v.config_id=c.id),
			(SELECT count(*) FROM source_config_links l WHERE l.config_id=c.id)
		FROM configs c WHERE c.id=$1::uuid`, id).Scan(
		&item.ID, &item.Protocol, &item.Fingerprint, &item.Status, &item.DisplayName,
		&item.Notes, &item.Tags, &item.Visibility, &item.FirstSeenAt, &item.LastSeenAt,
		&item.CreatedAt, &item.VersionCount, &item.SourceCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, pgx.ErrNoRows
	}
	if err != nil {
		return Config{}, fmt.Errorf("configmanager: get config: %w", err)
	}
	return item, nil
}

func (m *Manager) UpdateMetadata(ctx context.Context, id, actor string, patch MetadataPatch) (Config, error) {
	if m == nil || m.db == nil || !validUUID(id) {
		return Config{}, errors.New("configmanager: invalid config identity")
	}
	actor = strings.TrimSpace(actor)
	if actor == "" || len(actor) > 128 {
		return Config{}, ErrInvalidMetadata
	}
	if patch.DisplayName == nil && patch.Notes == nil && patch.Tags == nil && patch.Visibility == nil && patch.Status == nil {
		return Config{}, ErrInvalidMetadata
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Config{}, fmt.Errorf("configmanager: begin metadata update: %w", err)
	}
	defer tx.Rollback(ctx)
	var item Config
	err = tx.QueryRow(ctx, `
		SELECT id::text, protocol, fingerprint, status, COALESCE(display_name, ''),
			COALESCE(notes, ''), tags, visibility, first_seen_at, last_seen_at, created_at
		FROM configs WHERE id=$1::uuid FOR UPDATE`, id).Scan(
		&item.ID, &item.Protocol, &item.Fingerprint, &item.Status, &item.DisplayName,
		&item.Notes, &item.Tags, &item.Visibility, &item.FirstSeenAt, &item.LastSeenAt, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, pgx.ErrNoRows
	}
	if err != nil {
		return Config{}, fmt.Errorf("configmanager: lock config: %w", err)
	}
	changed := make([]string, 0, 5)
	if patch.DisplayName != nil {
		value := strings.TrimSpace(*patch.DisplayName)
		if len(value) > 120 {
			return Config{}, ErrInvalidMetadata
		}
		item.DisplayName = value
		changed = append(changed, "display_name")
	}
	if patch.Notes != nil {
		value := strings.TrimSpace(*patch.Notes)
		if len(value) > 2000 {
			return Config{}, ErrInvalidMetadata
		}
		item.Notes = value
		changed = append(changed, "notes")
	}
	if patch.Tags != nil {
		tags, err := NormalizeTags(*patch.Tags)
		if err != nil {
			return Config{}, err
		}
		item.Tags = tags
		changed = append(changed, "tags")
	}
	if patch.Visibility != nil {
		value := strings.TrimSpace(*patch.Visibility)
		if !validVisibility(value, false) {
			return Config{}, ErrInvalidMetadata
		}
		item.Visibility = value
		changed = append(changed, "visibility")
	}
	if patch.Status != nil {
		value := strings.TrimSpace(*patch.Status)
		if !validManagedConfigStatus(value) {
			return Config{}, ErrInvalidMetadata
		}
		item.Status = value
		changed = append(changed, "status")
	}
	_, err = tx.Exec(ctx, `
		UPDATE configs SET display_name=NULLIF($2, ''), notes=NULLIF($3, ''),
			tags=$4, visibility=$5, status=$6
		WHERE id=$1::uuid`, id, item.DisplayName, item.Notes, item.Tags, item.Visibility, item.Status)
	if err != nil {
		return Config{}, fmt.Errorf("configmanager: update config metadata: %w", err)
	}
	audit, err := json.Marshal(map[string]any{"config_id": id, "fields": changed})
	if err != nil {
		return Config{}, fmt.Errorf("configmanager: encode metadata audit: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_logs(actor, action, metadata) VALUES ($1, 'config.metadata.updated', $2::jsonb)", actor, string(audit)); err != nil {
		return Config{}, fmt.Errorf("configmanager: audit metadata update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Config{}, fmt.Errorf("configmanager: commit metadata update: %w", err)
	}
	return m.Get(ctx, id)
}

func validConfigStatus(value string) bool {
	switch value {
	case "new", "candidate", "verified", "stale", "disabled", "rejected":
		return true
	default:
		return false
	}
}

func validManagedConfigStatus(value string) bool {
	switch value {
	case "candidate", "disabled", "rejected":
		return true
	default:
		return false
	}
}

func validVisibility(value string, allowPublic bool) bool {
	switch value {
	case "private", "curated":
		return true
	case "public":
		return allowPublic
	default:
		return false
	}
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16
}
