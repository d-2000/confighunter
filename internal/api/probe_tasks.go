package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ProbeTaskHandler struct {
	DB       *pgxpool.Pool
	Envelope *pipeline.Envelope
}
type probeTaskRequest struct {
	ConfigID string `json:"config_id"`
	Profile  string `json:"profile"`
}
type queuedProbeTask struct {
	ConfigID  string `json:"config_id"`
	TestRunID string `json:"test_run_id"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
}

func (h ProbeTaskHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/probes/{id}/benchmark", h.enqueue)
}
func (h ProbeTaskHandler) enqueue(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil || h.Envelope == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "probe task manager unavailable")
		return
	}
	if !requireAdminJSON(w, r, 4<<10) {
		return
	}
	var in probeTaskRequest
	if !decodeAdminJSON(w, r, &in, 4<<10) {
		return
	}
	in.ConfigID = strings.TrimSpace(in.ConfigID)
	if in.Profile == "" {
		in.Profile = "quick"
	}
	if in.ConfigID == "" || in.Profile != "quick" {
		writeAuthError(w, http.StatusUnprocessableEntity, "config_id is required; probe agent currently supports quick profile only")
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var region string
	err = tx.QueryRow(r.Context(), "SELECT region FROM probes WHERE id=$1::uuid AND status='active' FOR UPDATE", r.PathValue("id")).Scan(&region)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusConflict, "probe is not active")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe unavailable")
		return
	}

	// Only approved configs may enter the benchmark stage. Lock the config row
	// so its approval state cannot change before the task is committed.
	var configStatus string
	err = tx.QueryRow(r.Context(), "SELECT status FROM configs WHERE id=$1::uuid FOR SHARE", in.ConfigID).Scan(&configStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config not found")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	if configStatus != "verified" {
		writeAuthError(w, http.StatusConflict, "config must be approved before benchmarking")
		return
	}

	var cipher []byte
	var keyID string
	err = tx.QueryRow(r.Context(), "SELECT encrypted_payload,encryption_key_id FROM config_versions WHERE config_id=$1::uuid ORDER BY created_at DESC,id DESC LIMIT 1", in.ConfigID).Scan(&cipher, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config version not found")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	plain, err := h.Envelope.OpenWithKeyID(keyID, cipher, []byte(in.ConfigID))
	if err != nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "config could not be decrypted")
		return
	}
	host, port, err := pipeline.ExtractBenchmarkEndpoint(plain)
	clear(plain)
	if err != nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "config endpoint is unsupported")
		return
	}
	if !pipeline.ValidateBenchmarkTarget(host, port) {
		writeAuthError(w, http.StatusUnprocessableEntity, "config endpoint is invalid")
		return
	}
	var runID, jobID string
	err = tx.QueryRow(r.Context(), `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,$3,'tcp-connect-v1',NULL,'queued',$4) RETURNING id::text`, in.ConfigID, r.PathValue("id"), in.Profile, region).Scan(&runID)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "test run could not be created")
		return
	}
	payload, _ := json.Marshal(queuedProbeTask{ConfigID: in.ConfigID, TestRunID: runID, Host: host, Port: port})
	dedupe := "probe:" + r.PathValue("id") + ":" + in.ConfigID + ":" + in.Profile
	err = tx.QueryRow(r.Context(), `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,dedupe_key,probe_id)
		VALUES('probe_tcp','queued',$1,'probe',0,2,$2,$3::uuid) RETURNING id::text`, payload, dedupe, r.PathValue("id")).Scan(&jobID)
	if err != nil {
		writeAuthError(w, http.StatusConflict, "an equivalent probe task may already be active")
		return
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'probe.benchmark.queued',jsonb_build_object('probe_id',$2,'config_id',$3,'test_run_id',$4,'profile',$5))", session.Username, r.PathValue("id"), in.ConfigID, runID, in.Profile)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task audit failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task could not be committed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID, "test_run_id": runID, "status": "queued", "profile": in.Profile})
}
