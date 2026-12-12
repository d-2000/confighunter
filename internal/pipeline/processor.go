package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SourceFetcher interface {
	Fetch(context.Context, string, string, int64) (collector.FetchResult, error)
}

type Processor struct {
	db       *pgxpool.Pool
	fetcher  SourceFetcher
	envelope *Envelope
	maxBody  int64
}

// NewProcessor accepts only the production guarded Collector.Fetcher. Tests in
// this package may inject a fake behind the private SourceFetcher interface.
func NewProcessor(db *pgxpool.Pool, fetcher *collector.Fetcher, envelope *Envelope, maxBody int64) (*Processor, error) {
	if db == nil || fetcher == nil || envelope == nil {
		return nil, errors.New("pipeline: database, guarded collector fetcher, and encryption envelope are required")
	}
	return newProcessor(db, fetcher, envelope, maxBody), nil
}

func newProcessor(db *pgxpool.Pool, fetcher SourceFetcher, envelope *Envelope, maxBody int64) *Processor {
	if maxBody <= 0 || maxBody > 8<<20 {
		maxBody = 2 << 20
	}
	return &Processor{db: db, fetcher: fetcher, envelope: envelope, maxBody: maxBody}
}

func (p *Processor) ProcessSource(ctx context.Context, sourceID string) error {
	var canonicalURL, status string
	err := p.db.QueryRow(ctx, `SELECT canonical_url, status FROM sources WHERE id = $1`, sourceID).Scan(&canonicalURL, &status)
	if err != nil {
		return fmt.Errorf("pipeline: load source: %w", err)
	}
	if status != "pending" && status != "active" {
		return permanentJobFailure("source_not_collectable", errors.New("pipeline: source is not collectable"))
	}

	started := time.Now()
	fetched, fetchErr := p.fetcher.Fetch(ctx, sourceID, canonicalURL, p.maxBody)
	if fetchErr != nil {
		snapshotStatus := "network_error"
		var statusErr *collector.HTTPStatusError
		if errors.As(fetchErr, &statusErr) {
			snapshotStatus = "http_error"
		} else if collector.IsPermanentFetchError(fetchErr) {
			snapshotStatus = "rejected"
		}
		errorCode := safeErrorCode(fetchErr)
		if recordErr := p.recordFailure(ctx, sourceID, snapshotStatus, errorCode, time.Since(started)); recordErr != nil {
			// A failed persistence operation remains retryable even if the
			// original fetch error was permanent.
			return fmt.Errorf("pipeline: record fetch failure (%s): %w", errorCode, recordErr)
		}
		if collector.IsPermanentFetchError(fetchErr) {
			return permanentJobFailure(errorCode, fetchErr)
		}
		return fetchErr
	}
	report, parseErr := ParseConfigBatch(fetched.Body)
	configs := report.Configs
	bodyHash := sha256.Sum256(fetched.Body)
	fetchStatus, errorCode := "success", ""
	if parseErr != nil {
		fetchStatus, errorCode = "rejected", "no_valid_configs"
	} else if report.Truncated {
		// Informational warning on a successful fetch: the feed exceeded the
		// per-source config limit and only the first configs were imported.
		errorCode = "truncated_at_limit"
	}
	tx, err := p.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("pipeline: begin persistence: %w", err)
	}
	defer tx.Rollback(ctx)

	var snapshotID string
	err = tx.QueryRow(ctx, `
		INSERT INTO source_snapshots
			(source_id, fetched_at, fetch_status, http_status, content_type, body_sha256, body_bytes, item_count, error_code, duration_ms)
		VALUES ($1, now(), $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id`,
		sourceID, fetchStatus, fetched.StatusCode, fetched.ContentType, hex.EncodeToString(bodyHash[:]),
		len(fetched.Body), len(configs), nullableString(errorCode), time.Since(started).Milliseconds()).Scan(&snapshotID)
	if err != nil {
		return fmt.Errorf("pipeline: persist source snapshot: %w", err)
	}

	if parseErr == nil {
		for _, cfg := range configs {
			if err := p.persistConfig(ctx, tx, sourceID, snapshotID, cfg); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE sources SET
			status = CASE WHEN status = 'pending' AND $2 = 'success' THEN 'active' ELSE status END,
			last_checked_at = now(),
			last_success_at = CASE WHEN $2 = 'success' THEN now() ELSE last_success_at END,
			consecutive_failures = CASE WHEN $2 = 'success' THEN 0 ELSE consecutive_failures + 1 END,
			next_fetch_at = now() + make_interval(secs => polling_interval_seconds),
			updated_at = now()
		WHERE id = $1`, sourceID, fetchStatus)
	if err != nil {
		return fmt.Errorf("pipeline: update source lifecycle: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pipeline: commit source result: %w", err)
	}
	// A rejected body is a successfully recorded observation, not a failed
	// queue operation. Retrying it would fetch the same content repeatedly.
	return nil
}

func (p *Processor) persistConfig(ctx context.Context, tx pgx.Tx, sourceID, snapshotID string, cfg ParsedConfig) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO configs (protocol, fingerprint, status, fingerprint_algorithm, canonicalization_version, first_seen_at, last_seen_at)
		VALUES ($1, $2, 'candidate', 'sha256', $3, now(), now())
		ON CONFLICT (fingerprint) DO UPDATE SET
			last_seen_at = now(), canonicalization_version = GREATEST(configs.canonicalization_version, EXCLUDED.canonicalization_version)`,
		cfg.Protocol, cfg.Fingerprint, CanonicalizationVersion)
	if err != nil {
		return fmt.Errorf("pipeline: upsert config: %w", err)
	}
	var configID string
	if err := tx.QueryRow(ctx, `SELECT id FROM configs WHERE fingerprint = $1`, cfg.Fingerprint).Scan(&configID); err != nil {
		return fmt.Errorf("pipeline: load config identity: %w", err)
	}
	encrypted, err := p.envelope.Seal(cfg.Canonical, []byte(configID))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO config_versions
			(config_id, version_hash, encrypted_payload, encryption_key_id, payload_format_version, first_seen_at, last_seen_at)
		VALUES ($1, $2, $3, $4, 1, now(), now())
		ON CONFLICT (config_id, version_hash) DO UPDATE SET last_seen_at = now()`,
		configID, cfg.Fingerprint, encrypted, p.envelope.KeyID())
	if err != nil {
		return fmt.Errorf("pipeline: upsert encrypted config version: %w", err)
	}
	var versionID string
	if err := tx.QueryRow(ctx, `SELECT id FROM config_versions WHERE config_id = $1 AND version_hash = $2`, configID, cfg.Fingerprint).Scan(&versionID); err != nil {
		return fmt.Errorf("pipeline: load config version identity: %w", err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO source_config_links
			(source_id, config_id, first_seen_at, last_seen_at, config_version_id, last_snapshot_id, sightings)
		VALUES ($1, $2, now(), now(), $3, $4, 1)
		ON CONFLICT (source_id, config_id) DO UPDATE SET
			last_seen_at = now(), config_version_id = EXCLUDED.config_version_id,
			last_snapshot_id = EXCLUDED.last_snapshot_id, sightings = source_config_links.sightings + 1`,
		sourceID, configID, versionID, snapshotID)
	if err != nil {
		return fmt.Errorf("pipeline: link source config: %w", err)
	}
	return nil
}

func (p *Processor) recordFailure(ctx context.Context, sourceID, status, code string, elapsed time.Duration) error {
	tx, err := p.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("pipeline: begin failed-fetch persistence: %w", err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
		INSERT INTO source_snapshots (source_id, fetch_status, error_code, duration_ms)
		VALUES ($1, $2, $3, $4)`, sourceID, status, code, elapsed.Milliseconds())
	if err != nil {
		return fmt.Errorf("pipeline: persist failed fetch snapshot: %w", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE sources SET last_checked_at = now(), consecutive_failures = consecutive_failures + 1,
			next_fetch_at = now() + make_interval(secs => polling_interval_seconds), updated_at = now()
		WHERE id = $1`, sourceID)
	if err != nil {
		return fmt.Errorf("pipeline: update failed source lifecycle: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pipeline: commit failed-fetch persistence: %w", err)
	}
	return nil
}

func safeErrorCode(err error) string {
	return collector.FetchErrorCode(err)
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
