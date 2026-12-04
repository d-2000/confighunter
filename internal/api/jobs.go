package api

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

type JobHandler struct{ DB *pgxpool.Pool }

func (h JobHandler) Register(m *http.ServeMux) {
	m.HandleFunc("GET /admin/jobs", h.list)
}

func (h JobHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "job manager is unavailable")
		return
	}
	q := r.URL.Query()
	limit, err := queryInt(q, "limit", 50)
	if err != nil || limit < 1 || limit > 100 {
		writeAuthError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := queryInt(q, "offset", 0)
	if err != nil || offset < 0 || offset > 100000 {
		writeAuthError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	status, jobType := q.Get("status"), q.Get("type")
	var total int
	if err := h.DB.QueryRow(r.Context(), `SELECT count(*) FROM jobs WHERE ($1='' OR status=$1) AND ($2='' OR job_type=$2)`, status, jobType).Scan(&total); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "job count unavailable")
		return
	}
	rows, err := h.DB.Query(r.Context(), `SELECT id::text, job_type, status, attempts, max_attempts,
		COALESCE(last_error_code,''), created_at, updated_at, started_at, completed_at
		FROM jobs WHERE ($1='' OR status=$1) AND ($2='' OR job_type=$2)
		ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`, status, jobType, limit, offset)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "job list unavailable")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, typ, state, errorCode string
		var attempts, maxAttempts int
		var created, updated, started, completed any
		if err := rows.Scan(&id, &typ, &state, &attempts, &maxAttempts, &errorCode, &created, &updated, &started, &completed); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "job list unavailable")
			return
		}
		items = append(items, map[string]any{
			"id": id, "job_type": typ, "status": state, "attempts": attempts,
			"max_attempts": maxAttempts, "last_error_code": errorCode,
			"created_at": created, "updated_at": updated, "started_at": started, "completed_at": completed,
		})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "job list unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}
