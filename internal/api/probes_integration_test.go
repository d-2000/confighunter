package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
)

func TestProbeAuthenticatedClaimAndResultLifecycle(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()

	token := "chp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('integration-probe','iran-vps',$1,'pending') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','probe-lifecycle-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',NULL,'queued','iran-vps') RETURNING id::text`,
		configID, probeID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: runID, Host: "1.1.1.1", Port: 443})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,probe_id)
		VALUES('probe_tcp','queued',$1,'probe',0,2,$2::uuid) RETURNING id::text`, payload, probeID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	(ProbeHandler{DB: db}).RegisterAgent(mux)
	request := func(method, path string, body []byte, lease string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if lease != "" {
			req.Header.Set("X-Probe-Lease", lease)
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	heartbeat := request(http.MethodPost, "/probe/v1/heartbeat", nil, "")
	if heartbeat.Code != http.StatusOK {
		t.Fatalf("heartbeat status = %d, body=%s", heartbeat.Code, heartbeat.Body.String())
	}

	claim := request(http.MethodGet, "/probe/v1/jobs/claim", nil, "")
	if claim.Code != http.StatusOK {
		t.Fatalf("claim status = %d, body=%s", claim.Code, claim.Body.String())
	}
	var claimed struct {
		Job *struct {
			ID         string `json:"id"`
			LeaseToken string `json:"lease_token"`
		} `json:"job"`
	}
	if err := json.Unmarshal(claim.Body.Bytes(), &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.Job == nil || claimed.Job.ID != jobID || claimed.Job.LeaseToken == "" {
		t.Fatalf("claimed job = %#v", claimed.Job)
	}

	resultBody := []byte(`{"status":"success","latency_ms":12.5}`)
	result := request(http.MethodPost, "/probe/v1/jobs/"+jobID+"/result", resultBody, claimed.Job.LeaseToken)
	if result.Code != http.StatusNoContent {
		t.Fatalf("result status = %d, body=%s", result.Code, result.Body.String())
	}
	var attemptOutcome string
	var attemptFinished time.Time
	if err := db.QueryRow(ctx, "SELECT outcome,finished_at FROM job_attempts WHERE job_id=$1::uuid AND attempt_number=1", jobID).Scan(&attemptOutcome, &attemptFinished); err != nil {
		t.Fatal(err)
	}
	if attemptOutcome != "succeeded" || attemptFinished.IsZero() {
		t.Fatalf("completed attempt outcome=%s finished_at=%v", attemptOutcome, attemptFinished)
	}
	replay := request(http.MethodPost, "/probe/v1/jobs/"+jobID+"/result", resultBody, claimed.Job.LeaseToken)
	if replay.Code != http.StatusConflict {
		t.Fatalf("replayed result status = %d, want 409", replay.Code)
	}

	var jobStatus, runStatus, region string
	var resultCount int
	var lastSeen time.Time
	if err := db.QueryRow(ctx, "SELECT status FROM jobs WHERE id=$1::uuid", jobID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT status,region FROM test_runs WHERE id=$1::uuid", runID).Scan(&runStatus, &region); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT last_seen_at FROM probes WHERE id=$1::uuid", probeID).Scan(&lastSeen); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM test_results WHERE run_id=$1::uuid AND config_id=$2::uuid AND stage='tcp_connect' AND status='success'", runID, configID).Scan(&resultCount); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "succeeded" || runStatus != "succeeded" || region != "iran-vps" || resultCount != 1 || lastSeen.IsZero() {
		t.Fatalf("lifecycle state job=%s run=%s region=%s results=%d last_seen=%v", jobStatus, runStatus, region, resultCount, lastSeen)
	}

	// A failed TCP measurement must fail the job and attempt, not mark them succeeded.
	var failedRunID, failedJobID string
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',NULL,'queued','iran-vps') RETURNING id::text`,
		configID, probeID).Scan(&failedRunID); err != nil {
		t.Fatal(err)
	}
	failedPayload, err := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: failedRunID, Host: "1.1.1.1", Port: 443})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,probe_id)
		VALUES('probe_tcp','queued',$1,'probe',0,2,$2::uuid) RETURNING id::text`, failedPayload, probeID).Scan(&failedJobID); err != nil {
		t.Fatal(err)
	}
	failedClaim := request(http.MethodGet, "/probe/v1/jobs/claim", nil, "")
	if failedClaim.Code != http.StatusOK {
		t.Fatalf("failed-task claim status = %d, body=%s", failedClaim.Code, failedClaim.Body.String())
	}
	var failedClaimed struct {
		Job *struct {
			ID         string `json:"id"`
			LeaseToken string `json:"lease_token"`
		} `json:"job"`
	}
	if err := json.Unmarshal(failedClaim.Body.Bytes(), &failedClaimed); err != nil {
		t.Fatal(err)
	}
	if failedClaimed.Job == nil || failedClaimed.Job.ID != failedJobID {
		t.Fatalf("claimed failed-test job = %#v", failedClaimed.Job)
	}
	failedBody := []byte(`{"status":"failed","error_code":"tcp_connect_failed"}`)
	failedResult := request(http.MethodPost, "/probe/v1/jobs/"+failedJobID+"/result", failedBody, failedClaimed.Job.LeaseToken)
	if failedResult.Code != http.StatusNoContent {
		t.Fatalf("failed result status = %d, body=%s", failedResult.Code, failedResult.Body.String())
	}
	var failedJobStatus, failedRunStatus, failedAttemptOutcome, failedEvent string
	if err := db.QueryRow(ctx, "SELECT status FROM jobs WHERE id=$1::uuid", failedJobID).Scan(&failedJobStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT status FROM test_runs WHERE id=$1::uuid", failedRunID).Scan(&failedRunStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT outcome FROM job_attempts WHERE job_id=$1::uuid AND attempt_number=1", failedJobID).Scan(&failedAttemptOutcome); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT event_type FROM job_events WHERE job_id=$1::uuid ORDER BY created_at DESC LIMIT 1", failedJobID).Scan(&failedEvent); err != nil {
		t.Fatal(err)
	}
	if failedJobStatus != "succeeded" || failedRunStatus != "failed" || failedAttemptOutcome != "succeeded" || failedEvent != "succeeded" {
		t.Fatalf("failed measurement lifecycle job=%s run=%s attempt=%s event=%s", failedJobStatus, failedRunStatus, failedAttemptOutcome, failedEvent)
	}

	if _, err := db.Exec(ctx, "UPDATE probes SET status='disabled' WHERE id=$1::uuid", probeID); err != nil {
		t.Fatal(err)
	}
	revoked := request(http.MethodPost, "/probe/v1/heartbeat", nil, "")
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("revoked probe heartbeat status = %d, want 401", revoked.Code)
	}
}

// Lease recovery must preserve attempt history and close exhausted runs.
func TestProbeClaimRequeuesExpiredLeaseAndRecordsAttempts(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('expired-retry-probe','iran-vps',$1,'active') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','probe-expired-retry-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',now(),'running','iran-vps') RETURNING id::text`,
		configID, probeID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: runID, Host: "1.1.1.1", Port: 443})
	if err := db.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,attempts,probe_id,lease_owner,lease_token,lease_until)
		VALUES('probe_tcp','running',$1,'probe',0,2,1,$2::uuid,'probe:'||$2::text,gen_random_uuid(),now()-interval '1 second')
		RETURNING id::text`, payload, probeID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO job_attempts(job_id,attempt_number,worker_id) VALUES($1::uuid,1,$2)", jobID, "probe:"+probeID); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	(ProbeHandler{DB: db}).RegisterAgent(mux)
	req := httptest.NewRequest(http.MethodGet, "/probe/v1/jobs/claim", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var claimed struct {
		Job *struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.Job == nil || claimed.Job.ID != jobID {
		t.Fatalf("expired job was not reclaimed: %#v", claimed.Job)
	}

	var status string
	var attempts int
	if err := db.QueryRow(ctx, "SELECT status,attempts FROM jobs WHERE id=$1::uuid", jobID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "running" || attempts != 2 {
		t.Fatalf("reclaimed job state = %s/%d, want running/2", status, attempts)
	}
	var expiredOutcome string
	var attemptCount int
	if err := db.QueryRow(ctx, "SELECT outcome FROM job_attempts WHERE job_id=$1::uuid AND attempt_number=1", jobID).Scan(&expiredOutcome); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM job_attempts WHERE job_id=$1::uuid", jobID).Scan(&attemptCount); err != nil {
		t.Fatal(err)
	}
	if expiredOutcome != "lease_expired" || attemptCount != 2 {
		t.Fatalf("attempt history outcome=%s count=%d", expiredOutcome, attemptCount)
	}
	var runStatus string
	if err := db.QueryRow(ctx, "SELECT status FROM test_runs WHERE id=$1::uuid", runID).Scan(&runStatus); err != nil {
		t.Fatal(err)
	}
	if runStatus != "running" {
		t.Fatalf("reclaimed run status = %s, want running", runStatus)
	}
}

func TestProbeClaimFailsRunAfterExpiredLeaseExhaustsAttempts(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('expired-final-probe','iran-vps',$1,'active') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','probe-expired-final-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',now(),'running','iran-vps') RETURNING id::text`,
		configID, probeID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: runID, Host: "1.1.1.1", Port: 443})
	if err := db.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,attempts,probe_id,lease_owner,lease_token,lease_until)
		VALUES('probe_tcp','running',$1,'probe',0,2,2,$2::uuid,'probe:'||$2::text,gen_random_uuid(),now()-interval '1 second')
		RETURNING id::text`, payload, probeID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO job_attempts(job_id,attempt_number,worker_id) VALUES($1::uuid,2,$2)", jobID, "probe:"+probeID); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	(ProbeHandler{DB: db}).RegisterAgent(mux)
	req := httptest.NewRequest(http.MethodGet, "/probe/v1/jobs/claim", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var claimed struct {
		Job any `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.Job != nil {
		t.Fatalf("exhausted expired job was offered again: %#v", claimed.Job)
	}

	var jobStatus, runStatus, errorCode, attemptOutcome string
	var resultCount int
	if err := db.QueryRow(ctx, "SELECT status,last_error_code FROM jobs WHERE id=$1::uuid", jobID).Scan(&jobStatus, &errorCode); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT status,error_code FROM test_runs WHERE id=$1::uuid", runID).Scan(&runStatus, &errorCode); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT outcome FROM job_attempts WHERE job_id=$1::uuid AND attempt_number=2", jobID).Scan(&attemptOutcome); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM test_results WHERE run_id=$1::uuid AND config_id=$2::uuid AND stage='tcp_connect' AND status='failed' AND error_code='probe_lease_expired'", runID, configID).Scan(&resultCount); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "failed" || runStatus != "failed" || errorCode != "probe_lease_expired" || attemptOutcome != "lease_expired" || resultCount != 1 {
		t.Fatalf("exhausted state job=%s run=%s error=%s attempt=%s results=%d", jobStatus, runStatus, errorCode, attemptOutcome, resultCount)
	}
}

// The main worker also reaps probe jobs; exhausted probe runs must not remain running.
func TestWorkerQueueReaperFinalizesExhaustedProbeRun(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('worker-reaper-probe','iran-vps',$1,'active') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','worker-reaper-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',now(),'running','iran-vps') RETURNING id::text`,
		configID, probeID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: runID, Host: "1.1.1.1", Port: 443})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO jobs(job_type,status,payload,queue_name,priority,max_attempts,attempts,probe_id,lease_owner,lease_token,lease_until)
		VALUES('probe_tcp','running',$1,'probe',0,2,2,$2::uuid,'probe:'||$2::text,gen_random_uuid(),now()-interval '1 second')
		RETURNING id::text`, payload, probeID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO job_attempts(job_id,attempt_number,worker_id) VALUES($1::uuid,2,$2)", jobID, "probe:"+probeID); err != nil {
		t.Fatal(err)
	}

	queue, err := pipeline.NewQueue(db, "worker-reaper-test", 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	job, err := queue.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if job != nil {
		t.Fatalf("worker unexpectedly claimed probe queue job: %#v", job)
	}

	var jobStatus, runStatus, runError, attemptOutcome string
	var resultCount int
	if err := db.QueryRow(ctx, "SELECT status FROM jobs WHERE id=$1::uuid", jobID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT status,error_code FROM test_runs WHERE id=$1::uuid", runID).Scan(&runStatus, &runError); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT outcome FROM job_attempts WHERE job_id=$1::uuid AND attempt_number=2", jobID).Scan(&attemptOutcome); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM test_results WHERE run_id=$1::uuid AND config_id=$2::uuid AND stage='tcp_connect' AND status='failed' AND error_code='probe_lease_expired'", runID, configID).Scan(&resultCount); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "failed" || runStatus != "failed" || runError != "probe_lease_expired" || attemptOutcome != "lease_expired" || resultCount != 1 {
		t.Fatalf("reaper state job=%s run=%s error=%s attempt=%s results=%d", jobStatus, runStatus, runError, attemptOutcome, resultCount)
	}
}
