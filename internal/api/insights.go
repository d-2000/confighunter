package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// InsightsHandler serves read-only aggregates for the admin console. Nothing here
// changes state, and nothing returns config secrets: only ids, protocols,
// display names, scores and counters.
type InsightsHandler struct{ DB *pgxpool.Pool }

func (h InsightsHandler) Register(m *http.ServeMux) {
	m.HandleFunc("GET /admin/overview", h.overview)
	m.HandleFunc("GET /admin/audit", h.audit)
	m.HandleFunc("GET /admin/sources/health", h.sourceHealth)
	m.HandleFunc("GET /admin/configs/insights", h.configInsights)
}

// untestedConfigPredicate is used only for the dashboard's informational count.
// It is deliberately not connected to any enqueue path.
const untestedConfigPredicate = `
	c.status NOT IN ('disabled','rejected')
	AND NOT EXISTS (SELECT 1 FROM test_runs tr WHERE tr.config_id = c.id AND tr.region = 'external' AND tr.finished_at IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.job_type = 'benchmark_tcp' AND j.status IN ('queued','running') AND j.payload->>'config_id' = c.id::text)`

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// parseIDs reads a comma-separated list of UUIDs. It returns ok=false for an
// empty list, more than max entries, or any malformed entry.
func parseIDs(raw string, max int) ([]string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	if len(parts) > max {
		return nil, false
	}
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if !uuidPattern.MatchString(part) {
			return nil, false
		}
		ids = append(ids, part)
	}
	return ids, true
}

func countBy(ctx context.Context, db *pgxpool.Pool, query string) (map[string]int, int, error) {
	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := map[string]int{}
	total := 0
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, 0, err
		}
		out[key] = n
		total += n
	}
	return out, total, rows.Err()
}

func (h InsightsHandler) overview(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "overview is unavailable")
		return
	}
	ctx := r.Context()
	fail := func() { writeAuthError(w, http.StatusInternalServerError, "overview is unavailable") }

	sourcesBy, sourcesTotal, err := countBy(ctx, h.DB, `SELECT status, count(*)::int FROM sources GROUP BY status`)
	if err != nil {
		fail()
		return
	}
	configsBy, configsTotal, err := countBy(ctx, h.DB, `SELECT status, count(*)::int FROM configs GROUP BY status`)
	if err != nil {
		fail()
		return
	}
	protocols, _, err := countBy(ctx, h.DB, `SELECT protocol, count(*)::int FROM configs GROUP BY protocol ORDER BY 2 DESC`)
	if err != nil {
		fail()
		return
	}
	jobsBy, jobsTotal, err := countBy(ctx, h.DB, `SELECT status, count(*)::int FROM jobs GROUP BY status`)
	if err != nil {
		fail()
		return
	}
	queued, _, err := countBy(ctx, h.DB, `SELECT queue_name, count(*)::int FROM jobs WHERE status='queued' GROUP BY queue_name`)
	if err != nil {
		fail()
		return
	}

	var seen7d, failed24h, tcp24h, untested int
	var successRate *float64
	var lastScored *time.Time
	var schedulerAt, oldestQueued, lastCompleted *time.Time
	if err := h.DB.QueryRow(ctx, `SELECT count(*)::int FROM configs WHERE last_seen_at >= now() - interval '7 days'`).Scan(&seen7d); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `SELECT count(*)::int FROM jobs WHERE status='failed' AND updated_at >= now() - interval '24 hours'`).Scan(&failed24h); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `
		SELECT count(*)::int, (100.0 * sum(success_count) / NULLIF(sum(sample_count), 0))::float8
		FROM test_results WHERE stage='tcp_connect' AND measured_at >= now() - interval '24 hours'`).Scan(&tcp24h, &successRate); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `SELECT max(calculated_at) FROM config_scores WHERE is_current`).Scan(&lastScored); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `SELECT max(created_at) FROM audit_logs WHERE actor='scheduler'`).Scan(&schedulerAt); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `SELECT count(*)::int FROM configs c WHERE `+untestedConfigPredicate).Scan(&untested); err != nil {
		fail()
		return
	}
	if err := h.DB.QueryRow(ctx, `SELECT min(created_at) FILTER (WHERE status='queued'), max(completed_at) FROM jobs`).Scan(&oldestQueued, &lastCompleted); err != nil {
		fail()
		return
	}
	configScoreStatus, _, err := countBy(ctx, h.DB, `SELECT status, count(DISTINCT config_id)::int FROM config_scores WHERE is_current AND probe_id IS NULL GROUP BY status`)
	if err != nil {
		fail()
		return
	}
	sourceScoreStatus, _, err := countBy(ctx, h.DB, `SELECT status, count(*)::int FROM source_scores WHERE is_current GROUP BY status`)
	if err != nil {
		fail()
		return
	}

	hourly := make([]map[string]any, 0, 24)
	rows, err := h.DB.Query(ctx, `
		SELECT g.h, COALESCE(c.n, 0)::int
		FROM generate_series(date_trunc('hour', now()) - interval '23 hours', date_trunc('hour', now()), interval '1 hour') AS g(h)
		LEFT JOIN (SELECT date_trunc('hour', measured_at) AS h, count(*) AS n FROM test_results
		           WHERE stage='tcp_connect' AND measured_at >= now() - interval '24 hours' GROUP BY 1) c ON c.h = g.h
		ORDER BY g.h`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var at time.Time
		var n int
		if err := rows.Scan(&at, &n); err != nil {
			rows.Close()
			fail()
			return
		}
		hourly = append(hourly, map[string]any{"hour": at, "count": n})
	}
	rows.Close()

	topSources := make([]map[string]any, 0, 5)
	rows, err = h.DB.Query(ctx, `
		SELECT s.id::text, COALESCE(NULLIF(s.display_name, ''), s.canonical_url), s.canonical_url, s.source_type,
		       ss.score::float8, ss.confidence::float8, ss.observations_count
		FROM source_scores ss JOIN sources s ON s.id = ss.source_id
		WHERE ss.is_current AND ss.status = 'scored'
		ORDER BY ss.score DESC, ss.confidence DESC, s.id LIMIT 5`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var id, name, url, typ string
		var score, confidence float64
		var observations int
		if err := rows.Scan(&id, &name, &url, &typ, &score, &confidence, &observations); err != nil {
			rows.Close()
			fail()
			return
		}
		topSources = append(topSources, map[string]any{"id": id, "name": name, "url": url, "type": typ,
			"score": score, "confidence": confidence, "observations": observations})
	}
	rows.Close()

	topConfigs := make([]map[string]any, 0, 8)
	rows, err = h.DB.Query(ctx, `
		WITH pref AS (
			SELECT DISTINCT ON (cs.config_id) cs.config_id, cs.region, cs.score::float8 AS score,
			       cs.confidence::float8 AS confidence, cs.components
			FROM config_scores cs
			WHERE cs.is_current AND cs.probe_id IS NULL AND cs.status = 'scored'
			ORDER BY cs.config_id, (cs.region = 'iran-vps') DESC, (cs.region <> 'external') DESC, cs.calculated_at DESC
		)
		SELECT c.id::text, c.protocol, COALESCE(c.display_name, ''), c.status, p.region, p.score, p.confidence,
		       CASE WHEN (p.components->>'latency_available') = 'true' THEN (p.components->>'median_latency_ms')::float8 END
		FROM pref p JOIN configs c ON c.id = p.config_id
		WHERE c.status NOT IN ('disabled', 'rejected')
		ORDER BY p.score DESC, p.confidence DESC, c.id LIMIT 8`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var id, protocol, name, status, region string
		var score, confidence float64
		var latency *float64
		if err := rows.Scan(&id, &protocol, &name, &status, &region, &score, &confidence, &latency); err != nil {
			rows.Close()
			fail()
			return
		}
		topConfigs = append(topConfigs, map[string]any{"id": id, "protocol": protocol, "display_name": name, "status": status,
			"region": region, "score": score, "confidence": confidence, "median_latency_ms": latency})
	}
	rows.Close()

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": time.Now().UTC(),
		"sources":      map[string]any{"total": sourcesTotal, "by_status": sourcesBy, "scores": sourceScoreStatus},
		"configs":      map[string]any{"total": configsTotal, "by_status": configsBy, "by_protocol": protocols, "seen_last_7d": seen7d, "scores": configScoreStatus},
		"jobs":         map[string]any{"total": jobsTotal, "by_status": jobsBy, "queued_by_queue": queued, "failed_24h": failed24h, "oldest_queued_at": oldestQueued, "last_completed_at": lastCompleted},
		"benchmarks":   map[string]any{"tcp_results_24h": tcp24h, "tcp_success_rate_24h": successRate, "hourly": hourly, "untested_configs": untested},
		"scores":       map[string]any{"last_calculated_at": lastScored},
		"scheduler":    map[string]any{"last_activity_at": schedulerAt},
		"top_sources":  topSources,
		"top_configs":  topConfigs,
	})
}

func (h InsightsHandler) audit(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "audit log is unavailable")
		return
	}
	q := r.URL.Query()
	limit, err := queryInt(q, "limit", 30)
	if err != nil || limit < 1 || limit > 100 {
		writeAuthError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := queryInt(q, "offset", 0)
	if err != nil || offset < 0 || offset > 100000 {
		writeAuthError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	actor := strings.TrimSpace(q.Get("actor"))
	if len(actor) > 128 {
		writeAuthError(w, http.StatusBadRequest, "invalid actor")
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		SELECT id, actor, action, metadata, created_at FROM audit_logs
		WHERE ($1 = '' OR actor = $1)
		ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, actor, limit, offset)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "audit log is unavailable")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0, limit)
	for rows.Next() {
		var id int64
		var who, action string
		var raw []byte
		var created time.Time
		if err := rows.Scan(&id, &who, &action, &raw, &created); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "audit log is unavailable")
			return
		}
		var metadata map[string]any
		if err := json.Unmarshal(raw, &metadata); err != nil {
			metadata = map[string]any{}
		}
		items = append(items, map[string]any{"id": id, "actor": who, "action": action, "metadata": metadata, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "audit log is unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "limit": limit, "offset": offset})
}

// sourceHealth returns collection health and score for the given source ids.
func (h InsightsHandler) sourceHealth(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "source health is unavailable")
		return
	}
	ids, ok := parseIDs(r.URL.Query().Get("ids"), 100)
	if !ok {
		writeAuthError(w, http.StatusBadRequest, "ids must be 1 to 100 comma-separated UUIDs")
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		WITH fetches AS (
			SELECT source_id, count(*)::int AS observations,
			       (100.0 * count(*) FILTER (WHERE fetch_status IN ('success','not_modified')) / count(*))::float8 AS success_rate,
			       (array_agg(error_code ORDER BY fetched_at DESC) FILTER (WHERE error_code IS NOT NULL))[1] AS last_error
			FROM source_snapshots WHERE fetched_at >= now() - interval '30 days' GROUP BY source_id
		), links AS (
			SELECT source_id, count(*)::int AS n FROM source_config_links GROUP BY source_id
		)
		SELECT s.id::text, s.last_checked_at, s.last_success_at, s.next_fetch_at, s.consecutive_failures,
		       COALESCE(l.n, 0), COALESCE(f.observations, 0), f.success_rate, f.last_error,
		       sc.score::float8, sc.confidence::float8, sc.status
		FROM sources s
		LEFT JOIN fetches f ON f.source_id = s.id
		LEFT JOIN links l ON l.source_id = s.id
		LEFT JOIN source_scores sc ON sc.source_id = s.id AND sc.is_current
		WHERE s.id::text = ANY($1)`, ids)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "source health is unavailable")
		return
	}
	defer rows.Close()
	items := map[string]any{}
	for rows.Next() {
		var id string
		var checked, success, next *time.Time
		var failures, links, observations int
		var rate, score, confidence *float64
		var lastError, scoreStatus *string
		if err := rows.Scan(&id, &checked, &success, &next, &failures, &links, &observations, &rate, &lastError, &score, &confidence, &scoreStatus); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "source health is unavailable")
			return
		}
		items[id] = map[string]any{
			"last_checked_at": checked, "last_success_at": success, "next_fetch_at": next,
			"consecutive_failures": failures, "config_count": links, "fetch_observations_30d": observations,
			"fetch_success_rate_30d": rate, "last_error_code": lastError,
			"score": score, "confidence": confidence, "score_status": scoreStatus,
		}
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "source health is unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// configInsights returns per-region scores and measurement counters for the given
// config ids, so a list page can show them without one request per row.
func (h InsightsHandler) configInsights(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config insights are unavailable")
		return
	}
	ids, ok := parseIDs(r.URL.Query().Get("ids"), 100)
	if !ok {
		writeAuthError(w, http.StatusBadRequest, "ids must be 1 to 100 comma-separated UUIDs")
		return
	}
	items := map[string]map[string]any{}
	rows, err := h.DB.Query(r.Context(), `
		SELECT c.id::text,
		       (SELECT count(*)::int FROM source_config_links l WHERE l.config_id = c.id),
		       (SELECT max(measured_at) FROM test_results t WHERE t.config_id = c.id),
		       (SELECT j.status FROM jobs j WHERE j.job_type = 'benchmark_tcp' AND j.status IN ('queued','running')
		        AND j.payload->>'config_id' = c.id::text ORDER BY (j.status = 'running') DESC LIMIT 1)
		FROM configs c WHERE c.id::text = ANY($1)`, ids)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config insights are unavailable")
		return
	}
	for rows.Next() {
		var id string
		var sources int
		var measured *time.Time
		var state *string
		if err := rows.Scan(&id, &sources, &measured, &state); err != nil {
			rows.Close()
			writeAuthError(w, http.StatusInternalServerError, "config insights are unavailable")
			return
		}
		items[id] = map[string]any{"source_count": sources, "last_measured_at": measured, "benchmark_state": state, "regions": []map[string]any{}}
	}
	rows.Close()

	rows, err = h.DB.Query(r.Context(), `
		SELECT config_id::text, region, score::float8, confidence::float8, status, observations_count, components
		FROM config_scores
		WHERE is_current AND probe_id IS NULL AND config_id::text = ANY($1)
		ORDER BY config_id, (region = 'iran-vps') DESC, region`, ids)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config insights are unavailable")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, region, status string
		var score *float64
		var confidence float64
		var observations int
		var raw []byte
		if err := rows.Scan(&id, &region, &score, &confidence, &status, &observations, &raw); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "config insights are unavailable")
			return
		}
		var components map[string]any
		if err := json.Unmarshal(raw, &components); err != nil {
			components = map[string]any{}
		}
		entry, exists := items[id]
		if !exists {
			continue
		}
		entry["regions"] = append(entry["regions"].([]map[string]any), map[string]any{
			"region": region, "score": score, "confidence": confidence, "status": status,
			"observations": observations, "components": components,
		})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config insights are unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
