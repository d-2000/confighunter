package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BenchmarkHandler struct{ DB *pgxpool.Pool }

type benchmarkRequest struct {
	Profile string `json:"profile"`
}

func (h BenchmarkHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/configs/{id}/benchmark", h.enqueue)
	mux.HandleFunc("GET /admin/configs/{id}/benchmarks", h.list)
}

func (h BenchmarkHandler) enqueue(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "benchmark manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 4<<10) {
		return
	}
	var input benchmarkRequest
	if !decodeAdminJSON(w, r, &input, 4<<10) {
		return
	}
	if input.Profile == "" {
		input.Profile = "quick"
	}
	if input.Profile != "quick" && input.Profile != "standard" && input.Profile != "deep" {
		writeAuthError(w, http.StatusUnprocessableEntity, "profile must be quick, standard, or deep")
		return
	}
	dedupeKey := "benchmark:" + r.PathValue("id") + ":" + input.Profile
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	configID := r.PathValue("id")
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "benchmark:"+configID); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark could not be queued")
		return
	}
	var configStatus string
	err = tx.QueryRow(r.Context(), "SELECT status FROM configs WHERE id::text=$1 FOR UPDATE", configID).Scan(&configStatus)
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
	var jobID, runID string
	err = tx.QueryRow(r.Context(), `SELECT id::text,payload->>'test_run_id' FROM jobs
		WHERE job_type='benchmark_tcp' AND status IN ('queued','running') AND dedupe_key=$1 LIMIT 1`,
		dedupeKey).Scan(&jobID, &runID)
	if err == nil {
		if err := tx.Commit(r.Context()); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "benchmark request could not be confirmed")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{
			"job_id": jobID, "test_run_id": runID, "status": "already_queued", "profile": input.Profile,
		})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusInternalServerError, "benchmark queue unavailable")
		return
	}
	err = tx.QueryRow(r.Context(), `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,NULL,$2,'tcp-connect-v1',NULL,'queued','external') RETURNING id::text`, configID, input.Profile).Scan(&runID)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark run could not be created")
		return
	}
	payload, _ := json.Marshal(map[string]string{"config_id": configID, "test_run_id": runID})
	err = tx.QueryRow(r.Context(), `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key)
		VALUES('benchmark_tcp','queued',$1,'benchmark',0,2,$2) RETURNING id::text`,
		payload, dedupeKey).Scan(&jobID)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark job could not be queued")
		return
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'benchmark.requested',jsonb_build_object('config_id',$2,'test_run_id',$3,'profile',$4))", session.Username, configID, runID, input.Profile)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark audit failed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark request could not be confirmed")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"job_id": jobID, "test_run_id": runID, "status": "queued", "profile": input.Profile,
	})
}

func (h BenchmarkHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "benchmark manager is unavailable")
		return
	}
	rows, err := h.DB.Query(r.Context(), `SELECT tr.id::text,tr.profile,tr.engine,tr.status,tr.region,tr.started_at,tr.finished_at,tr.error_code,
		rs.stage,rs.status,rs.latency_ms,rs.jitter_ms,rs.sample_count,rs.success_count,rs.reliability_pct,rs.execution_duration_ms,rs.error_code,rs.measured_at
		FROM test_runs tr LEFT JOIN test_results rs ON rs.run_id=tr.id AND rs.config_id::text=$1
		WHERE tr.config_id::text=$1 ORDER BY tr.started_at DESC NULLS LAST, tr.finished_at DESC NULLS LAST LIMIT 20`, r.PathValue("id"))
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark results unavailable")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, profile, engine, status, region string
		var started, finished, runError, stage, resultStatus, latency, jitter, sampleCount, successCount, reliability, executionDuration, errorCode, measured any
		if err := rows.Scan(&id, &profile, &engine, &status, &region, &started, &finished, &runError, &stage, &resultStatus, &latency, &jitter, &sampleCount, &successCount, &reliability, &executionDuration, &errorCode, &measured); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "benchmark results unavailable")
			return
		}
		items = append(items, map[string]any{
			"id": id, "profile": profile, "engine": engine, "status": status, "region": region,
			"started_at": started, "finished_at": finished, "stage": stage,
			"result_status": resultStatus, "latency_ms": latency, "jitter_ms": jitter, "sample_count": sampleCount, "success_count": successCount, "reliability_pct": reliability, "execution_duration_ms": executionDuration, "error_code": errorCode,
			"run_error_code": runError, "measured_at": measured,
		})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "benchmark results unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
