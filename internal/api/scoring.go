package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/d-2000/confighunter/internal/scoring"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ScoringHandler struct {
	DB *pgxpool.Pool
}

func (h ScoringHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/scoring/recalculate", h.recalculate)
	mux.HandleFunc("GET /admin/scoring/configs", h.configs)
	mux.HandleFunc("GET /admin/scoring/sources", h.sources)
}

func (h ScoringHandler) recalculate(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "scoring is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 4<<10) {
		return
	}
	if r.ContentLength != 0 {
		writeAuthError(w, http.StatusBadRequest, "recalculation does not accept a request body")
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err := scoring.Recalculate(r.Context(), h.DB, time.Now().UTC()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "scores could not be recalculated")
		return
	}
	if _, err := h.DB.Exec(r.Context(),
		"INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'scoring.recalculated',jsonb_build_object('score_version',$2))",
		session.Username, scoring.ScoreVersion); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "score recalculation audit failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "score_version": scoring.ScoreVersion})
}

func (h ScoringHandler) configs(w http.ResponseWriter, r *http.Request) {
	h.list(w, r, true)
}

func (h ScoringHandler) sources(w http.ResponseWriter, r *http.Request) {
	h.list(w, r, false)
}

func (h ScoringHandler) list(w http.ResponseWriter, r *http.Request, configs bool) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "scoring is unavailable")
		return
	}
	limit, err := queryInt(r.URL.Query(), "limit", 50)
	if err != nil || limit < 1 || limit > 100 {
		writeAuthError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := queryInt(r.URL.Query(), "offset", 0)
	if err != nil || offset < 0 || offset > 100000 {
		writeAuthError(w, http.StatusBadRequest, "invalid offset")
		return
	}

	query := `
		SELECT source_id::text, NULL::text, score, confidence, status,
			observations_count, calculated_at, components
		FROM source_scores
		WHERE is_current
		ORDER BY (status='scored') DESC, score DESC NULLS LAST, confidence DESC, source_id
		LIMIT $1 OFFSET $2`
	if configs {
		query = `
			SELECT config_id::text, region, score, confidence, status,
				observations_count, calculated_at, components
			FROM config_scores
			WHERE is_current AND probe_id IS NULL
			ORDER BY (status='scored') DESC, score DESC NULLS LAST, confidence DESC, config_id
			LIMIT $1 OFFSET $2`
	}
	rows, err := h.DB.Query(r.Context(), query, limit, offset)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "scores unavailable")
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var id string
		var region *string
		var score *float64
		var confidence float64
		var status string
		var observations int
		var calculated time.Time
		var raw []byte
		if err := rows.Scan(&id, &region, &score, &confidence, &status, &observations, &calculated, &raw); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "scores unavailable")
			return
		}
		var details map[string]any
		if err := json.Unmarshal(raw, &details); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "scores unavailable")
			return
		}
		item := map[string]any{
			"score": score, "confidence": confidence, "status": status,
			"observations": observations, "calculated_at": calculated, "components": details,
		}
		if configs {
			item["config_id"] = id
			item["region"] = region
		} else {
			item["source_id"] = id
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "scores unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "limit": limit, "offset": offset})
}
