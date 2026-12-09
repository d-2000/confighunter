package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var probeRegionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type ProbeHandler struct{ DB *pgxpool.Pool }

type createProbeRequest struct {
	Name     string `json:"name"`
	Region   string `json:"region"`
	Provider string `json:"provider"`
	ASN      string `json:"asn"`
}

type probeTaskPayload struct {
	ConfigID  string `json:"config_id"`
	TestRunID string `json:"test_run_id"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
}

type probeResultRequest struct {
	Status    string   `json:"status"`
	LatencyMS *float64 `json:"latency_ms"`
	ErrorCode string   `json:"error_code"`
}

func (h ProbeHandler) RegisterAdmin(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/probes", h.create)
	mux.HandleFunc("GET /admin/probes", h.list)
	mux.HandleFunc("DELETE /admin/probes/{id}", h.revoke)
}

func (h ProbeHandler) RegisterAgent(mux *http.ServeMux) {
	mux.HandleFunc("POST /probe/v1/heartbeat", h.heartbeat)
	mux.HandleFunc("GET /probe/v1/jobs/claim", h.claim)
	mux.HandleFunc("POST /probe/v1/jobs/{id}/result", h.complete)
}

func (h ProbeHandler) create(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "probe manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 4<<10) {
		return
	}
	var input createProbeRequest
	if !decodeAdminJSON(w, r, &input, 4<<10) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Region = strings.TrimSpace(strings.ToLower(input.Region))
	input.Provider = strings.TrimSpace(input.Provider)
	input.ASN = strings.TrimSpace(input.ASN)
	if input.Name == "" || len(input.Name) > 120 || !probeRegionPattern.MatchString(input.Region) ||
		len(input.Provider) > 120 || len(input.ASN) > 32 {
		writeAuthError(w, http.StatusUnprocessableEntity, "invalid probe metadata")
		return
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe credential could not be generated")
		return
	}
	token := "chp_" + base64.RawURLEncoding.EncodeToString(tokenBytes)
	clear(tokenBytes)
	digest := sha256.Sum256([]byte(token))
	var id string
	err := h.DB.QueryRow(r.Context(), `INSERT INTO probes(name,region,provider,asn,credential_hash,status)
		VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),$5,'pending') RETURNING id::text`,
		input.Name, input.Region, input.Provider, input.ASN, hex.EncodeToString(digest[:])).Scan(&id)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe could not be registered")
		return
	}
	if session, ok := AdminSessionFromContext(r.Context()); ok {
		if _, err := h.DB.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'probe.created',jsonb_build_object('probe_id',$2,'region',$3))", session.Username, id, input.Region); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "probe registration audit failed")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "name": input.Name, "region": input.Region, "token": token})
}

func (h ProbeHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "probe manager is unavailable")
		return
	}
	rows, err := h.DB.Query(r.Context(), `SELECT id::text,name,region,COALESCE(provider,''),COALESCE(asn,''),status,last_seen_at,created_at
		FROM probes ORDER BY created_at DESC,id DESC LIMIT 200`)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe list unavailable")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, name, region, provider, asn, status string
		var lastSeen, created any
		if err := rows.Scan(&id, &name, &region, &provider, &asn, &status, &lastSeen, &created); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "probe list unavailable")
			return
		}
		items = append(items, map[string]any{"id": id, "name": name, "region": region, "provider": provider, "asn": asn, "status": status, "last_seen_at": lastSeen, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe list unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h ProbeHandler) revoke(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "probe manager is unavailable")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe could not be revoked")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), "UPDATE probes SET status='disabled' WHERE id=$1::uuid AND status<>'disabled'", r.PathValue("id"))
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe could not be revoked")
		return
	}
	if tag.RowsAffected() == 0 {
		writeAuthError(w, http.StatusNotFound, "probe not found")
		return
	}
	if session, ok := AdminSessionFromContext(r.Context()); ok {
		if _, err := tx.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'probe.revoked',jsonb_build_object('probe_id',$2))", session.Username, r.PathValue("id")); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "probe revocation audit failed")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe could not be revoked")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Probe row locks inside claim/result transactions serialize those writes with revocation.
func probeBearerToken(r *http.Request) string {
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	token := strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
	if len(token) < 40 || len(token) > 128 || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}

func (h ProbeHandler) authenticate(r *http.Request) (string, string, bool) {
	token := probeBearerToken(r)
	if token == "" || h.DB == nil {
		return "", "", false
	}
	digest := sha256.Sum256([]byte(token))
	var id, stored, status, region string
	err := h.DB.QueryRow(r.Context(), "SELECT id::text,credential_hash,status,region FROM probes WHERE credential_hash=$1", hex.EncodeToString(digest[:])).Scan(&id, &stored, &status, &region)
	if err != nil || status == "disabled" || status == "revoked" {
		return "", "", false
	}
	expected, err := hex.DecodeString(stored)
	if err != nil || len(expected) != sha256.Size || subtle.ConstantTimeCompare(expected, digest[:]) != 1 {
		return "", "", false
	}
	return id, region, true
}

func (h ProbeHandler) heartbeat(w http.ResponseWriter, r *http.Request) {
	id, _, ok := h.authenticate(r)
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "probe authentication required")
		return
	}
	tag, err := h.DB.Exec(r.Context(), "UPDATE probes SET status='active',last_seen_at=now() WHERE id=$1::uuid AND status IN ('pending','active')", id)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe heartbeat failed")
		return
	}
	if tag.RowsAffected() != 1 {
		writeAuthError(w, http.StatusUnauthorized, "probe is not active")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"status": "active"})
}

func (h ProbeHandler) claim(w http.ResponseWriter, r *http.Request) {
	id, _, ok := h.authenticate(r)
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "probe authentication required")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe queue unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// Serialize claims with administrative revocation. A token authenticated
	// before this transaction is not sufficient once the probe is disabled.
	var probeStatus string
	if err := tx.QueryRow(r.Context(), "SELECT status FROM probes WHERE id=$1::uuid FOR UPDATE", id).Scan(&probeStatus); err != nil {
		writeAuthError(w, http.StatusUnauthorized, "probe authentication required")
		return
	}
	if probeStatus != "active" {
		writeAuthError(w, http.StatusUnauthorized, "active probe required")
		return
	}
	// Recover this probe's expired leases before looking for new work. A task is
	// retried until max_attempts, then its run is closed as failed.
	_, err = tx.Exec(r.Context(), `WITH expired AS (
		UPDATE jobs SET
			status=CASE WHEN attempts>=max_attempts THEN 'failed' ELSE 'queued' END,
			lease_owner=NULL,lease_token=NULL,lease_until=NULL,available_at=now(),
			last_error_code='lease_expired',
			completed_at=CASE WHEN attempts>=max_attempts THEN now() ELSE NULL END,
			updated_at=now()
		WHERE probe_id=$1::uuid AND queue_name='probe' AND job_type='probe_tcp'
			AND status='running' AND lease_until<=now()
		RETURNING id,payload,attempts,status
	), closed_attempts AS (
		UPDATE job_attempts a SET finished_at=now(),outcome='lease_expired',error_code='lease_expired'
		FROM expired e
		WHERE a.job_id=e.id AND a.attempt_number=e.attempts AND a.finished_at IS NULL
		RETURNING a.job_id
	), failed_runs AS (
		UPDATE test_runs tr SET status='failed',finished_at=now(),error_code='probe_lease_expired'
		FROM expired e
		WHERE e.status='failed' AND tr.id=(e.payload->>'test_run_id')::uuid
			AND tr.status IN ('queued','running')
		RETURNING tr.id,tr.config_id
	), failed_results AS (
		INSERT INTO test_results(run_id,config_id,stage,status,error_code)
		SELECT id,config_id,'tcp_connect','failed','probe_lease_expired' FROM failed_runs
		RETURNING run_id
	)
	INSERT INTO job_events(job_id,event_type,actor,metadata)
	SELECT id,'lease_expired','probe-lease-reaper',jsonb_build_object('attempt',attempts,'status',status)
	FROM expired`, id)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe lease recovery failed")
		return
	}

	var jobID, rawPayload, leaseToken string
	var attempt int
	err = tx.QueryRow(r.Context(), `WITH candidate AS (
		SELECT id FROM jobs WHERE probe_id=$1::uuid AND queue_name='probe' AND job_type='probe_tcp'
			AND status='queued' AND available_at<=now()
		ORDER BY priority DESC,available_at,created_at LIMIT 1 FOR UPDATE SKIP LOCKED
	) UPDATE jobs j SET status='running',attempts=attempts+1,lease_owner='probe:'||$1,
		lease_token=gen_random_uuid(),lease_until=now()+interval '2 minutes',started_at=COALESCE(started_at,now()),updated_at=now()
		FROM candidate c WHERE j.id=c.id
		RETURNING j.id::text,j.payload::text,j.lease_token::text,j.attempts`, id).Scan(&jobID, &rawPayload, &leaseToken, &attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(r.Context()); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "probe queue unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"job": nil})
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe queue unavailable")
		return
	}
	var payload probeTaskPayload
	if err := json.Unmarshal([]byte(rawPayload), &payload); err != nil ||
		payload.ConfigID == "" || payload.TestRunID == "" ||
		!pipeline.ValidateBenchmarkTarget(payload.Host, payload.Port) {
		writeAuthError(w, http.StatusInternalServerError, "probe task payload is invalid")
		return
	}
	if _, err := tx.Exec(r.Context(), "INSERT INTO job_attempts(job_id,attempt_number,worker_id) VALUES($1::uuid,$2,$3)", jobID, attempt, "probe:"+id); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task attempt could not be recorded")
		return
	}
	runTag, err := tx.Exec(r.Context(), "UPDATE test_runs SET status='running',started_at=COALESCE(started_at,now()) WHERE id=$1::uuid AND config_id=$2::uuid AND probe_id=$3::uuid AND status IN ('queued','running')", payload.TestRunID, payload.ConfigID, id)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe test run could not be started")
		return
	}
	if runTag.RowsAffected() != 1 {
		writeAuthError(w, http.StatusConflict, "probe test run is no longer claimable")
		return
	}
	if _, err := tx.Exec(r.Context(), "INSERT INTO job_events(job_id,event_type,actor,metadata) VALUES($1,'claimed',$2,jsonb_build_object('attempt',$3::int))", jobID, "probe:"+id, attempt); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task could not be claimed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe task could not be claimed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"job": map[string]any{"id": jobID, "lease_token": leaseToken, "host": payload.Host, "port": payload.Port, "lease_seconds": 120}})
}

func (h ProbeHandler) complete(w http.ResponseWriter, r *http.Request) {
	id, region, ok := h.authenticate(r)
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "probe authentication required")
		return
	}
	if !requireProbeLease(r) {
		writeAuthError(w, http.StatusUnauthorized, "valid probe lease token required")
		return
	}
	var input probeResultRequest
	if !decodeProbeJSON(w, r, &input, 4<<10) {
		return
	}
	if (input.Status != "success" && input.Status != "failed") || !validProbeErrorCode(input.ErrorCode) ||
		(input.Status == "success" && (input.LatencyMS == nil || *input.LatencyMS < 0 || *input.LatencyMS > 60000 || input.ErrorCode != "")) ||
		(input.Status == "failed" && (input.LatencyMS != nil || input.ErrorCode == "")) {
		writeAuthError(w, http.StatusUnprocessableEntity, "invalid probe result")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe result unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// Lock the probe before the job so revocation and result submission have a
	// single serialization point. If revocation commits first, no result lands.
	var probeStatus string
	err = tx.QueryRow(r.Context(), "SELECT status FROM probes WHERE id=$1::uuid FOR UPDATE", id).Scan(&probeStatus)
	if err != nil || probeStatus != "active" {
		writeAuthError(w, http.StatusUnauthorized, "active probe required")
		return
	}
	var configID, runID string
	err = tx.QueryRow(r.Context(), `SELECT payload->>'config_id',payload->>'test_run_id' FROM jobs
		WHERE id=$1::uuid AND probe_id=$2::uuid AND queue_name='probe' AND job_type='probe_tcp'
		AND status='running' AND lease_owner=$3 AND lease_token=$4::uuid AND lease_until>now() FOR UPDATE`,
		r.PathValue("id"), id, "probe:"+id, strings.TrimSpace(r.Header.Get("X-Probe-Lease"))).Scan(&configID, &runID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusConflict, "probe job lease is invalid or expired")
		return
	}
	if err != nil || configID == "" || runID == "" {
		writeAuthError(w, http.StatusInternalServerError, "probe job could not be loaded")
		return
	}
	status := "failed"
	if input.Status == "success" {
		status = "success"
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO test_results(run_id,config_id,stage,status,latency_ms,error_code)
		VALUES($1::uuid,$2::uuid,'tcp_connect',$3,$4,NULLIF($5,''))`,
		runID, configID, status, input.LatencyMS, input.ErrorCode)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe result could not be saved")
		return
	}
	runStatus := "failed"
	if input.Status == "success" {
		runStatus = "succeeded"
	}
	// The job succeeded when the agent completed the measurement, even when
	// the measured endpoint itself was unreachable. The test run stores that result.
	tag, err := tx.Exec(r.Context(), "UPDATE test_runs SET status=$1,started_at=COALESCE(started_at,now()),finished_at=now(),error_code=NULLIF($2,''),region=$6 WHERE id=$3::uuid AND probe_id=$4::uuid AND config_id=$5::uuid AND status='running'", runStatus, input.ErrorCode, runID, id, configID, region)
	if err != nil || tag.RowsAffected() != 1 {
		writeAuthError(w, http.StatusConflict, "probe run is no longer active")
		return
	}
	tag, err = tx.Exec(r.Context(), `UPDATE jobs SET status='succeeded',completed_at=now(),lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE id=$1::uuid AND status='running' AND lease_owner=$2 AND lease_token=$3::uuid AND lease_until>now()`, r.PathValue("id"), "probe:"+id, strings.TrimSpace(r.Header.Get("X-Probe-Lease")))
	if err != nil || tag.RowsAffected() != 1 {
		writeAuthError(w, http.StatusConflict, "probe job lease was lost before completion")
		return
	}
	tag, err = tx.Exec(r.Context(), `UPDATE job_attempts a SET finished_at=now(),outcome='succeeded',
		error_code=NULLIF($1,''),duration_ms=GREATEST(0,floor(extract(epoch FROM (now()-a.started_at))*1000))::bigint
		FROM jobs j WHERE a.job_id=j.id AND a.job_id=$2::uuid AND a.attempt_number=j.attempts AND a.finished_at IS NULL`,
		input.ErrorCode, r.PathValue("id"))
	if err != nil || tag.RowsAffected() != 1 {
		writeAuthError(w, http.StatusInternalServerError, "probe attempt history could not be completed")
		return
	}
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe job could not be completed")
		return
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO job_events(job_id,event_type,actor,metadata) VALUES($1,'succeeded',$2,jsonb_build_object('region',$3::text))", r.PathValue("id"), "probe:"+id, region)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe result audit failed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "probe result could not be committed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func requireProbeLease(r *http.Request) bool {
	value := strings.TrimSpace(r.Header.Get("X-Probe-Lease"))
	if len(value) != 36 {
		return false
	}
	if _, err := hex.DecodeString(strings.ReplaceAll(value, "-", "")); err != nil {
		return false
	}
	return true
}

func decodeProbeJSON(w http.ResponseWriter, r *http.Request, target any, max int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAuthError(w, http.StatusBadRequest, "request must contain exactly one JSON value")
		return false
	}
	return true
}

func validProbeErrorCode(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 64 {
		return false
	}
	for _, ch := range value {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '_' {
			return false
		}
	}
	return true
}
