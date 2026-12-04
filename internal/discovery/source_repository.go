package discovery

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Source struct {
	ID                     string     `json:"id"`
	Type                   SourceType `json:"type"`
	URL                    string     `json:"url"`
	Name                   string     `json:"name"`
	Description            string     `json:"description"`
	Status                 string     `json:"status"`
	DiscoveredBy           string     `json:"discovered_by"`
	PollingIntervalSeconds int        `json:"polling_interval_seconds"`
}

type SourceRepository struct {
	db *pgxpool.Pool
}

func NewSourceRepository(db *pgxpool.Pool) (*SourceRepository, error) {
	if db == nil {
		return nil, errors.New("discovery: database is required")
	}
	return &SourceRepository{db: db}, nil
}

// RegisterCandidate validates and deduplicates a provider candidate. It never
// schedules collection; source registration and fetching are separate actions.
func (r *SourceRepository) RegisterCandidate(ctx context.Context, candidate Candidate) (Source, bool, error) {
	if r == nil || r.db == nil {
		return Source{}, false, errors.New("discovery: repository is not initialized")
	}
	normalized, err := NormalizeCandidate(candidate)
	if err != nil {
		return Source{}, false, err
	}
	discoveredBy := normalized.DiscoveredBy
	if discoveredBy == "" {
		discoveredBy = "manual"
	}
	tag, err := r.db.Exec(ctx, `
		INSERT INTO sources (source_type, canonical_url, status, discovered_by, display_name, description)
		VALUES ($1, $2, 'pending', $3, NULLIF($4, ''), NULLIF($5, ''))
		ON CONFLICT (canonical_url) DO NOTHING`,
		string(normalized.Type), normalized.URL, discoveredBy, normalized.Name, normalized.Description)
	if err != nil {
		return Source{}, false, fmt.Errorf("discovery: register source: %w", err)
	}
	source, err := r.getByURL(ctx, normalized.URL)
	if err != nil {
		return Source{}, false, err
	}
	if source.Type != normalized.Type {
		return Source{}, false, errors.New("discovery: canonical URL is already registered with a different source type")
	}
	return source, tag.RowsAffected() == 1, nil
}

func (r *SourceRepository) getByURL(ctx context.Context, rawURL string) (Source, error) {
	var source Source
	err := r.db.QueryRow(ctx, `
		SELECT id::text, source_type, canonical_url, COALESCE(display_name, ''),
			COALESCE(description, ''), status, discovered_by, polling_interval_seconds
		FROM sources WHERE canonical_url=$1`, rawURL).Scan(
		&source.ID, &source.Type, &source.URL, &source.Name, &source.Description,
		&source.Status, &source.DiscoveredBy, &source.PollingIntervalSeconds)
	if err != nil {
		return Source{}, fmt.Errorf("discovery: load registered source: %w", err)
	}
	return source, nil
}

func (r *SourceRepository) List(ctx context.Context, sourceType, status string, limit int) ([]Source, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("discovery: repository is not initialized")
	}
	if sourceType != "" {
		switch SourceType(sourceType) {
		case SourceGitHub, SourceTelegram, SourceWeb, SourceManual:
		default:
			return nil, errors.New("discovery: invalid source type filter")
		}
	}
	if status != "" {
		switch status {
		case "pending", "active", "paused", "disabled", "blocked", "retired":
		default:
			return nil, errors.New("discovery: invalid source status filter")
		}
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := r.db.Query(ctx, `
		SELECT id::text, source_type, canonical_url, COALESCE(display_name, ''),
			COALESCE(description, ''), status, discovered_by, polling_interval_seconds
		FROM sources
		WHERE ($1 = '' OR source_type = $1) AND ($2 = '' OR status = $2)
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, sourceType, status, limit)
	if err != nil {
		return nil, fmt.Errorf("discovery: list sources: %w", err)
	}
	defer rows.Close()
	result := make([]Source, 0)
	for rows.Next() {
		var source Source
		if err := rows.Scan(&source.ID, &source.Type, &source.URL, &source.Name,
			&source.Description, &source.Status, &source.DiscoveredBy, &source.PollingIntervalSeconds); err != nil {
			return nil, fmt.Errorf("discovery: scan source: %w", err)
		}
		result = append(result, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("discovery: iterate sources: %w", err)
	}
	return result, nil
}

// SetStatus supports manager-controlled pause/disable/retire and re-queueing.
// A source cannot be marked active until it has a recorded successful fetch.
func (r *SourceRepository) SetStatus(ctx context.Context, sourceID, status string) error {
	if r == nil || r.db == nil || strings.TrimSpace(sourceID) == "" {
		return errors.New("discovery: repository and source id are required")
	}
	switch status {
	case "pending", "active", "paused", "disabled", "blocked", "retired":
	default:
		return errors.New("discovery: invalid source status")
	}
	tag, err := r.db.Exec(ctx, `
		UPDATE sources SET status=$2,
			disabled_at=CASE WHEN $2 IN ('disabled','blocked','retired') THEN now() ELSE NULL END,
			updated_at=now()
		WHERE id=$1
			AND ($2 <> 'active' OR last_success_at IS NOT NULL)`,
		sourceID, status)
	if err != nil {
		return fmt.Errorf("discovery: update source status: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return nil
}
