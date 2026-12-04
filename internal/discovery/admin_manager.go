package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidSource      = errors.New("discovery: invalid source")
	ErrUnsupportedRefresh = errors.New("discovery: source type does not support collector refresh")
	ErrInvalidSourceBatch = errors.New("discovery: invalid source batch")
	ErrSourcePersistence  = errors.New("discovery: source persistence failed")
)

type SourceFilter struct {
	Type   string
	Status string
	Limit  int
	Offset int
}

type SourcePage struct {
	Items  []Source `json:"items"`
	Total  int      `json:"total"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}

type SourcePatch struct {
	Name                   *string `json:"name"`
	Description            *string `json:"description"`
	PollingIntervalSeconds *int    `json:"polling_interval_seconds"`
}

type AdminSourceManager struct {
	db        *pgxpool.Pool
	providers map[SourceType]BatchProvider
}

func NewAdminSourceManager(db *pgxpool.Pool, providers ...BatchProvider) (*AdminSourceManager, error) {
	if db == nil {
		return nil, errors.New("discovery: database is required")
	}
	m := &AdminSourceManager{db: db, providers: make(map[SourceType]BatchProvider)}
	for _, p := range providers {
		if p == nil {
			return nil, errors.New("discovery: nil source provider")
		}
		if _, exists := m.providers[p.Type()]; exists {
			return nil, fmt.Errorf("discovery: duplicate provider %q", p.Type())
		}
		m.providers[p.Type()] = p
	}
	return m, nil
}

func (m *AdminSourceManager) List(ctx context.Context, filter SourceFilter) (SourcePage, error) {
	if m == nil || m.db == nil {
		return SourcePage{}, errors.New("discovery: manager unavailable")
	}
	if filter.Type != "" {
		switch SourceType(filter.Type) {
		case SourceGitHub, SourceTelegram, SourceWeb, SourceManual:
		default:
			return SourcePage{}, ErrInvalidSource
		}
	}
	if filter.Status != "" && !validSourceStatus(filter.Status) {
		return SourcePage{}, ErrInvalidSource
	}
	if filter.Limit < 1 {
		filter.Limit = 50
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	if filter.Offset < 0 || filter.Offset > 100000 {
		return SourcePage{}, ErrInvalidSource
	}
	var page SourcePage
	page.Limit, page.Offset = filter.Limit, filter.Offset
	if err := m.db.QueryRow(ctx, `SELECT count(*) FROM sources WHERE ($1='' OR source_type=$1) AND ($2='' OR status=$2)`, filter.Type, filter.Status).Scan(&page.Total); err != nil {
		return SourcePage{}, fmt.Errorf("discovery: count sources: %w", err)
	}
	rows, err := m.db.Query(ctx, `
		SELECT id::text, source_type, canonical_url, COALESCE(display_name,''), COALESCE(description,''),
			status, discovered_by, polling_interval_seconds
		FROM sources WHERE ($1='' OR source_type=$1) AND ($2='' OR status=$2)
		ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`, filter.Type, filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return SourcePage{}, fmt.Errorf("discovery: list sources: %w", err)
	}
	defer rows.Close()
	page.Items = make([]Source, 0)
	for rows.Next() {
		var s Source
		if err := rows.Scan(&s.ID, &s.Type, &s.URL, &s.Name, &s.Description, &s.Status, &s.DiscoveredBy, &s.PollingIntervalSeconds); err != nil {
			return SourcePage{}, err
		}
		page.Items = append(page.Items, s)
	}
	if err := rows.Err(); err != nil {
		return SourcePage{}, err
	}
	return page, nil
}

func (m *AdminSourceManager) Get(ctx context.Context, id string) (Source, error) {
	if m == nil || m.db == nil || strings.TrimSpace(id) == "" {
		return Source{}, ErrInvalidSource
	}
	var s Source
	err := m.db.QueryRow(ctx, `
		SELECT id::text, source_type, canonical_url, COALESCE(display_name,''), COALESCE(description,''),
			status, discovered_by, polling_interval_seconds
		FROM sources WHERE id::text=$1`, id).Scan(&s.ID, &s.Type, &s.URL, &s.Name, &s.Description, &s.Status, &s.DiscoveredBy, &s.PollingIntervalSeconds)
	if err != nil {
		return Source{}, err
	}
	return s, nil
}

func (m *AdminSourceManager) Create(ctx context.Context, candidate Candidate, actor string) (Source, bool, error) {
	if m == nil || m.db == nil || !validActor(actor) {
		return Source{}, false, ErrInvalidSource
	}
	if candidate.Type == SourceGitHub {
		provider := m.providers[SourceGitHub]
		if provider == nil {
			return Source{}, false, ErrInvalidSource
		}
		result, discoverErr := provider.DiscoverBatch(Context{Query: candidate.URL, Limit: 1, RequestContext: ctx})
		if discoverErr != nil || len(result.Candidates) != 1 || result.Rejected != 0 || result.Duplicates != 0 {
			return Source{}, false, fmt.Errorf("%w: unsupported GitHub source URL", ErrInvalidSource)
		}
		normalized := result.Candidates[0]
		normalized.Name = candidate.Name
		normalized.Description = candidate.Description
		normalized.DiscoveredBy = candidate.DiscoveredBy
		candidate = normalized
	}
	normalized, err := NormalizeCandidate(candidate)
	if err != nil {
		return Source{}, false, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	if normalized.DiscoveredBy == "" {
		normalized.DiscoveredBy = "manual"
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Source{}, false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO sources(source_type,canonical_url,status,discovered_by,display_name,description)
		VALUES($1,$2,'pending',$3,NULLIF($4,''),NULLIF($5,'')) ON CONFLICT(canonical_url) DO NOTHING`,
		string(normalized.Type), normalized.URL, normalized.DiscoveredBy, normalized.Name, normalized.Description)
	if err != nil {
		return Source{}, false, fmt.Errorf("discovery: create source: %w", err)
	}
	s, err := scanSource(tx.QueryRow(ctx, `SELECT id::text,source_type,canonical_url,COALESCE(display_name,''),COALESCE(description,''),status,discovered_by,polling_interval_seconds FROM sources WHERE canonical_url=$1`, normalized.URL))
	if err != nil {
		return Source{}, false, err
	}
	if s.Type != normalized.Type {
		return Source{}, false, ErrInvalidSource
	}
	created := tag.RowsAffected() == 1
	action := "source.duplicate"
	if created {
		action = "source.created"
	}
	if err := auditSource(ctx, tx, actor, action, s.ID, nil); err != nil {
		return Source{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Source{}, false, err
	}
	return s, created, nil
}

func (m *AdminSourceManager) Update(ctx context.Context, id, actor string, patch SourcePatch) (Source, error) {
	if m == nil || m.db == nil || strings.TrimSpace(id) == "" || !validActor(actor) {
		return Source{}, ErrInvalidSource
	}
	if patch.Name == nil && patch.Description == nil && patch.PollingIntervalSeconds == nil {
		return Source{}, ErrInvalidSource
	}
	if patch.Name != nil && (len(strings.TrimSpace(*patch.Name)) > 120) {
		return Source{}, ErrInvalidSource
	}
	if patch.Description != nil && len(strings.TrimSpace(*patch.Description)) > 2000 {
		return Source{}, ErrInvalidSource
	}
	if patch.PollingIntervalSeconds != nil && (*patch.PollingIntervalSeconds < 300 || *patch.PollingIntervalSeconds > 604800) {
		return Source{}, ErrInvalidSource
	}
	fields := make([]string, 0, 3)
	if patch.Name != nil {
		fields = append(fields, "name")
	}
	if patch.Description != nil {
		fields = append(fields, "description")
	}
	if patch.PollingIntervalSeconds != nil {
		fields = append(fields, "polling_interval_seconds")
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Source{}, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE sources SET
		display_name=CASE WHEN $2 THEN NULLIF($3,'') ELSE display_name END,
		description=CASE WHEN $4 THEN NULLIF($5,'') ELSE description END,
		polling_interval_seconds=CASE WHEN $6 THEN $7 ELSE polling_interval_seconds END,
		updated_at=now() WHERE id::text=$1`,
		id, patch.Name != nil, valueString(patch.Name), patch.Description != nil, valueString(patch.Description),
		patch.PollingIntervalSeconds != nil, valueInt(patch.PollingIntervalSeconds))
	if err != nil {
		return Source{}, err
	}
	if tag.RowsAffected() != 1 {
		return Source{}, pgx.ErrNoRows
	}
	s, err := scanSource(tx.QueryRow(ctx, `SELECT id::text,source_type,canonical_url,COALESCE(display_name,''),COALESCE(description,''),status,discovered_by,polling_interval_seconds FROM sources WHERE id::text=$1`, id))
	if err != nil {
		return Source{}, err
	}
	if err := auditSource(ctx, tx, actor, "source.updated", id, fields); err != nil {
		return Source{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Source{}, err
	}
	return s, nil
}

func (m *AdminSourceManager) SetStatus(ctx context.Context, id, status, actor string) error {
	if m == nil || m.db == nil || strings.TrimSpace(id) == "" || !validActor(actor) || !validSourceStatus(status) {
		return ErrInvalidSource
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE sources SET status=$2,
		disabled_at=CASE WHEN $2 IN ('disabled','blocked','retired') THEN now() ELSE NULL END,updated_at=now()
		WHERE id::text=$1 AND ($2<>'active' OR last_success_at IS NOT NULL)`, id, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if err := auditSource(ctx, tx, actor, "source.status.changed", id, []string{"status"}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (m *AdminSourceManager) PreviewBatch(ctx context.Context, sourceType SourceType, input string, limit int) (SourceBatchReport, error) {
	repo, err := NewSourceRepository(m.db)
	if err != nil {
		return SourceBatchReport{}, err
	}
	manager, err := NewSourceBatchManager(repo, m.providers[sourceType])
	if err != nil {
		return SourceBatchReport{}, err
	}
	return manager.Preview(ctx, sourceType, input, limit)
}

func (m *AdminSourceManager) RegisterBatch(ctx context.Context, sourceType SourceType, input, actor string, limit int) (SourceBatchReport, error) {
	if m == nil || m.db == nil || !validActor(actor) {
		return SourceBatchReport{}, ErrInvalidSource
	}
	provider := m.providers[sourceType]
	if provider == nil {
		return SourceBatchReport{}, ErrInvalidSource
	}
	result, err := provider.DiscoverBatch(Context{Query: input, Limit: limit, RequestContext: ctx})
	if err != nil {
		return SourceBatchReport{}, fmt.Errorf("%w: %v", ErrInvalidSourceBatch, err)
	}
	report := SourceBatchReport{Total: len(result.Candidates) + result.Rejected + result.Duplicates, Sources: make([]Source, 0)}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return report, fmt.Errorf("%w: begin batch transaction: %v", ErrSourcePersistence, err)
	}
	defer tx.Rollback(ctx)
	seen := make(map[string]SourceType, len(result.Candidates))
	for _, candidate := range result.Candidates {
		n, err := NormalizeCandidate(candidate)
		if err != nil {
			report.Rejected++
			continue
		}
		if old, ok := seen[n.URL]; ok {
			if old == n.Type {
				report.Duplicates++
			} else {
				report.Rejected++
			}
			continue
		}
		seen[n.URL] = n.Type
		by := n.DiscoveredBy
		if by == "" {
			by = string(sourceType)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO sources(source_type,canonical_url,status,discovered_by,display_name,description)
			VALUES($1,$2,'pending',$3,NULLIF($4,''),NULLIF($5,'')) ON CONFLICT(canonical_url) DO NOTHING`, string(n.Type), n.URL, by, n.Name, n.Description)
		if err != nil {
			return SourceBatchReport{}, fmt.Errorf("%w: insert batch source: %v", ErrSourcePersistence, err)
		}
		s, err := scanSource(tx.QueryRow(ctx, `SELECT id::text,source_type,canonical_url,COALESCE(display_name,''),COALESCE(description,''),status,discovered_by,polling_interval_seconds FROM sources WHERE canonical_url=$1`, n.URL))
		if err != nil {
			return SourceBatchReport{}, fmt.Errorf("%w: read batch source: %v", ErrSourcePersistence, err)
		}
		if s.Type != n.Type {
			report.Rejected++
			continue
		}
		if tag.RowsAffected() == 1 {
			report.Accepted++
			report.Sources = append(report.Sources, s)
		} else {
			report.Duplicates++
		}
	}
	report.Rejected += result.Rejected
	report.Duplicates += result.Duplicates
	if err := auditSource(ctx, tx, actor, "source.batch.registered", "", map[string]int{"accepted": report.Accepted, "duplicates": report.Duplicates, "rejected": report.Rejected}); err != nil {
		return SourceBatchReport{}, fmt.Errorf("%w: audit batch registration: %v", ErrSourcePersistence, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return SourceBatchReport{}, fmt.Errorf("%w: commit batch registration: %v", ErrSourcePersistence, err)
	}
	return report, nil
}

// Refresh explicitly queues collection for collector-supported public URL sources.
// Telegram ingestion and manual imports use separate pipelines and are rejected here.
func (m *AdminSourceManager) Refresh(ctx context.Context, id, actor string) error {
	if m == nil || m.db == nil || strings.TrimSpace(id) == "" || !validActor(actor) {
		return ErrInvalidSource
	}
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var sourceType, status string
	err = tx.QueryRow(ctx, `SELECT source_type,status FROM sources WHERE id::text=$1 FOR UPDATE`, id).Scan(&sourceType, &status)
	if err != nil {
		return err
	}
	if sourceType != "github" && sourceType != "web" {
		return ErrUnsupportedRefresh
	}
	if status != "pending" && status != "active" {
		return ErrInvalidSource
	}
	payload, _ := json.Marshal(map[string]string{"source_id": id})
	_, err = tx.Exec(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key)
		VALUES('collect_source','queued',$1,'collector',10,5,$2)
		ON CONFLICT(queue_name,dedupe_key) WHERE dedupe_key IS NOT NULL AND status IN ('queued','running') DO NOTHING`, payload, "collect:"+id)
	if err != nil {
		return err
	}
	if err := auditSource(ctx, tx, actor, "source.refresh.requested", id, nil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func auditSource(ctx context.Context, tx pgx.Tx, actor, action, sourceID string, details any) error {
	meta := map[string]any{}
	if sourceID != "" {
		meta["source_id"] = sourceID
	}
	if details != nil {
		meta["details"] = details
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor,action,metadata) VALUES($1,$2,$3::jsonb)`, actor, action, string(raw))
	if err != nil {
		return fmt.Errorf("discovery: audit source action: %w", err)
	}
	return nil
}
func validActor(actor string) bool { return strings.TrimSpace(actor) != "" && len(actor) <= 128 }
func validSourceStatus(s string) bool {
	switch s {
	case "pending", "active", "paused", "disabled", "blocked", "retired":
		return true
	}
	return false
}
func valueString(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}
func valueInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
