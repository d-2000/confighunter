package discovery

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type SourceBatchReport struct {
	Total      int      `json:"total"`
	Accepted   int      `json:"accepted"`
	Duplicates int      `json:"duplicates"`
	Rejected   int      `json:"rejected"`
	Sources    []Source `json:"sources,omitempty"`
}

type SourceBatchManager struct {
	repository *SourceRepository
	providers  map[SourceType]BatchProvider
}

func NewSourceBatchManager(repository *SourceRepository, providers ...BatchProvider) (*SourceBatchManager, error) {
	if repository == nil || repository.db == nil {
		return nil, errors.New("discovery: source repository is required")
	}
	manager := &SourceBatchManager{repository: repository, providers: make(map[SourceType]BatchProvider)}
	for _, provider := range providers {
		if provider == nil || provider.Type() == "" {
			return nil, errors.New("discovery: provider is invalid")
		}
		if _, exists := manager.providers[provider.Type()]; exists {
			return nil, fmt.Errorf("discovery: duplicate provider type %q", provider.Type())
		}
		manager.providers[provider.Type()] = provider
	}
	return manager, nil
}

// Preview is read-only. It validates each line and checks existing canonical
// URLs without creating source rows or scheduling collection jobs.
func (m *SourceBatchManager) Preview(ctx context.Context, sourceType SourceType, input string, limit int) (SourceBatchReport, error) {
	if m == nil || m.repository == nil {
		return SourceBatchReport{}, errors.New("discovery: batch manager is not initialized")
	}
	provider := m.providers[sourceType]
	if provider == nil {
		return SourceBatchReport{}, errors.New("discovery: unsupported source provider")
	}
	result, err := provider.DiscoverBatch(Context{Query: input, Limit: limit, RequestContext: ctx})
	if err != nil {
		return SourceBatchReport{}, err
	}
	report, err := m.repository.previewCandidates(ctx, result.Candidates)
	if err != nil {
		return SourceBatchReport{}, err
	}
	report.Total += result.Rejected + result.Duplicates
	report.Rejected += result.Rejected
	report.Duplicates += result.Duplicates
	return report, nil
}

// Register confirms and inserts a batch atomically. It does not enqueue fetch
// jobs; collection remains a separate, explicit workflow.
func (m *SourceBatchManager) Register(ctx context.Context, sourceType SourceType, input string, limit int) (SourceBatchReport, error) {
	if m == nil || m.repository == nil {
		return SourceBatchReport{}, errors.New("discovery: batch manager is not initialized")
	}
	provider := m.providers[sourceType]
	if provider == nil {
		return SourceBatchReport{}, errors.New("discovery: unsupported source provider")
	}
	result, err := provider.DiscoverBatch(Context{Query: input, Limit: limit, RequestContext: ctx})
	if err != nil {
		return SourceBatchReport{}, err
	}
	report, err := m.repository.registerCandidates(ctx, result.Candidates)
	if err != nil {
		return SourceBatchReport{}, err
	}
	report.Total += result.Rejected + result.Duplicates
	report.Rejected += result.Rejected
	report.Duplicates += result.Duplicates
	return report, nil
}

func (r *SourceRepository) previewCandidates(ctx context.Context, candidates []Candidate) (SourceBatchReport, error) {
	report := SourceBatchReport{Total: len(candidates)}
	seen := make(map[string]SourceType, len(candidates))
	urls := make([]string, 0, len(candidates))
	types := make(map[string]SourceType, len(candidates))
	for _, candidate := range candidates {
		normalized, err := NormalizeCandidate(candidate)
		if err != nil {
			report.Rejected++
			continue
		}
		if existingType, ok := seen[normalized.URL]; ok {
			if existingType == normalized.Type {
				report.Duplicates++
			} else {
				report.Rejected++
			}
			continue
		}
		seen[normalized.URL] = normalized.Type
		urls = append(urls, normalized.URL)
		types[normalized.URL] = normalized.Type
	}
	rows, err := r.db.Query(ctx, `SELECT canonical_url, source_type FROM sources WHERE canonical_url = ANY($1)`, urls)
	if err != nil {
		return SourceBatchReport{}, fmt.Errorf("discovery: preview source batch: %w", err)
	}
	defer rows.Close()
	existing := make(map[string]SourceType)
	for rows.Next() {
		var rawURL string
		var sourceType SourceType
		if err := rows.Scan(&rawURL, &sourceType); err != nil {
			return SourceBatchReport{}, fmt.Errorf("discovery: scan existing source: %w", err)
		}
		existing[rawURL] = sourceType
	}
	if err := rows.Err(); err != nil {
		return SourceBatchReport{}, err
	}
	for rawURL, sourceType := range types {
		if oldType, ok := existing[rawURL]; ok {
			if oldType == sourceType {
				report.Duplicates++
			} else {
				report.Rejected++
			}
		} else {
			report.Accepted++
		}
	}
	return report, nil
}

func (r *SourceRepository) registerCandidates(ctx context.Context, candidates []Candidate) (SourceBatchReport, error) {
	report := SourceBatchReport{Total: len(candidates), Sources: make([]Source, 0)}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return report, fmt.Errorf("discovery: begin source batch: %w", err)
	}
	defer tx.Rollback(ctx)
	seen := make(map[string]SourceType, len(candidates))
	for _, candidate := range candidates {
		normalized, err := NormalizeCandidate(candidate)
		if err != nil {
			report.Rejected++
			continue
		}
		if oldType, ok := seen[normalized.URL]; ok {
			if oldType == normalized.Type {
				report.Duplicates++
			} else {
				report.Rejected++
			}
			continue
		}
		seen[normalized.URL] = normalized.Type
		discoveredBy := normalized.DiscoveredBy
		if discoveredBy == "" {
			discoveredBy = "manual"
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO sources (source_type, canonical_url, status, discovered_by, display_name, description)
			VALUES ($1, $2, 'pending', $3, NULLIF($4, ''), NULLIF($5, ''))
			ON CONFLICT (canonical_url) DO NOTHING`,
			string(normalized.Type), normalized.URL, discoveredBy, normalized.Name, normalized.Description)
		if err != nil {
			return SourceBatchReport{}, fmt.Errorf("discovery: register source batch: %w", err)
		}
		source, err := scanSource(tx.QueryRow(ctx, `
			SELECT id::text, source_type, canonical_url, COALESCE(display_name, ''),
				COALESCE(description, ''), status, discovered_by, polling_interval_seconds
			FROM sources WHERE canonical_url=$1`, normalized.URL))
		if err != nil {
			return SourceBatchReport{}, err
		}
		if source.Type != normalized.Type {
			report.Rejected++
			continue
		}
		if tag.RowsAffected() == 1 {
			report.Accepted++
			report.Sources = append(report.Sources, source)
		} else {
			report.Duplicates++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SourceBatchReport{}, fmt.Errorf("discovery: commit source batch: %w", err)
	}
	return report, nil
}

type sourceScanner interface {
	Scan(dest ...any) error
}

func scanSource(row sourceScanner) (Source, error) {
	var source Source
	if err := row.Scan(&source.ID, &source.Type, &source.URL, &source.Name,
		&source.Description, &source.Status, &source.DiscoveredBy, &source.PollingIntervalSeconds); err != nil {
		return Source{}, fmt.Errorf("discovery: load registered source: %w", err)
	}
	return source, nil
}
