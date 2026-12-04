package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IsolatedBenchmarkHandler exposes a separately gated producer. The gate is
// disabled by default and must not be enabled until the runner sandbox and
// rootless egress non-bypass tests are complete.
type IsolatedBenchmarkHandler struct {
	DB      *pgxpool.Pool
	Enabled bool
}

func (h IsolatedBenchmarkHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/configs/{id}/benchmark-isolated", h.enqueue)
}

func (h IsolatedBenchmarkHandler) enqueue(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "isolated benchmark manager is unavailable")
		return
	}
	if !h.Enabled {
		writeAuthError(w, http.StatusServiceUnavailable, "isolated benchmark scheduling is disabled")
		return
	}
	if !requireAdminJSON(w, r, 1024) {
		return
	}
	var input struct{}
	if !decodeAdminJSON(w, r, &input, 1024) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	configID := strings.TrimSpace(r.PathValue("id"))
	if !validBenchmarkUUID(configID) {
		writeAuthError(w, http.StatusBadRequest, "invalid config id")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "isolated benchmark could not be queued")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "isolated-benchmark:"+configID); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "isolated benchmark could not be queued")
		return
	}
	var configStatus string
	err = tx.QueryRow(r.Context(), "SELECT status FROM configs WHERE id=$1::uuid FOR UPDATE", configID).Scan(&configStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config not found")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config could not be loaded")
		return
	}
	if configStatus == "disabled" || configStatus == "rejected" {
		writeAuthError(w, http.StatusConflict, "disabled or rejected configs cannot be benchmarked")
		return
	}
	const dedupeKey = "isolated-benchmark:"
	var jobID, runID string
	err = tx.QueryRow(r.Context(), `SELECT id::text,payload->>'test_run_id' FROM jobs
		WHERE job_type='benchmark_isolated' AND status IN ('queued','running') AND dedupe_key=$1 LIMIT 1`,
		dedupeKey+configID).Scan(&jobID, &runID)
	if err == nil {
		if err := tx.Commit(r.Context()); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "benchmark request could not be confirmed")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID, "test_run_id": runID, "status": "already_queued", "profile": "isolated"})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusInternalServerError, "benchmark queue unavailable")
		return
	}
	err = tx.QueryRow(r.Context(), `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,NULL,'isolated','isolated-runner-v1',NULL,'queued','external') RETURNING id::text`, configID).Scan(&runID)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark run could not be created")
		return
	}
	payload, _ := json.Marshal(map[string]string{"config_id": configID, "test_run_id": runID})
	err = tx.QueryRow(r.Context(), `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key)
		VALUES('benchmark_isolated','queued',$1,'benchmark',0,2,$2) RETURNING id::text`, payload, dedupeKey+configID).Scan(&jobID)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark job could not be queued")
		return
	}
	if _, err := tx.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'benchmark.isolated_requested',jsonb_build_object('config_id',$2,'test_run_id',$3))", session.Username, configID, runID); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark audit failed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark request could not be confirmed")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID, "test_run_id": runID, "status": "queued", "profile": "isolated"})
}

func validBenchmarkUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16
}
