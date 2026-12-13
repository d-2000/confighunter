package api

import (
	"net/http"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PendingBenchmarkHandler queues quick TCP tests for configs that have never been
// measured. It is the one-click "start testing" action of the console.
type PendingBenchmarkHandler struct{ DB *pgxpool.Pool }

func (h PendingBenchmarkHandler) Register(m *http.ServeMux) {
	m.HandleFunc("POST /admin/benchmarks/run-pending", h.run)
}

type runPendingRequest struct {
	Limit int `json:"limit"`
}

func (h PendingBenchmarkHandler) run(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "benchmark manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 4<<10) {
		return
	}
	var in runPendingRequest
	if !decodeAdminJSON(w, r, &in, 4<<10) {
		return
	}
	if in.Limit == 0 {
		in.Limit = 100
	}
	if in.Limit < 1 || in.Limit > 500 {
		writeAuthError(w, http.StatusUnprocessableEntity, "limit must be between 1 and 500")
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		SELECT c.id::text FROM configs c
		WHERE `+untestedConfigPredicate+`
		ORDER BY c.last_seen_at DESC, c.id LIMIT $1`, in.Limit)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
		return
	}
	queued := 0
	for _, id := range ids {
		_, _, created, err := pipeline.EnqueueTCPBenchmark(r.Context(), h.DB, id, "quick", session.Username)
		if err != nil {
			writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
			return
		}
		if created {
			queued++
		}
	}
	var remaining int
	if err := h.DB.QueryRow(r.Context(), `SELECT count(*)::int FROM configs c WHERE `+untestedConfigPredicate).Scan(&remaining); err != nil {
		remaining = -1
	}
	writeJSON(w, http.StatusOK, map[string]any{"considered": len(ids), "queued": queued, "remaining_untested": remaining})
}

// untestedConfigPredicate selects configs that could be tested but have neither a
// finished external measurement nor a benchmark job already waiting.
const untestedConfigPredicate = `
	c.status NOT IN ('disabled','rejected')
	AND NOT EXISTS (SELECT 1 FROM test_runs tr WHERE tr.config_id = c.id AND tr.region = 'external' AND tr.finished_at IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.job_type = 'benchmark_tcp' AND j.status IN ('queued','running') AND j.payload->>'config_id' = c.id::text)`
