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
	payload, err := json.Marshal(probeTaskPayload{ConfigID: configID, TestRunID: runID})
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

	if _, err := db.Exec(ctx, "UPDATE probes SET status='disabled' WHERE id=$1::uuid", probeID); err != nil {
		t.Fatal(err)
	}
	revoked := request(http.MethodPost, "/probe/v1/heartbeat", nil, "")
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("revoked probe heartbeat status = %d, want 401", revoked.Code)
	}
}
