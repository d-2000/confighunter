package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbeClaimRollsBackWhenRunIsNoLongerClaimable(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('terminal-run-probe','external',$1,'active') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','terminal-run-probe-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,started_at,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1',now(),'succeeded','external') RETURNING id::text`,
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
	req := httptest.NewRequest(http.MethodGet, "/probe/v1/jobs/claim", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("claim status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}

	var jobStatus string
	var attempts, attemptRows int
	if err := db.QueryRow(ctx, "SELECT status,attempts FROM jobs WHERE id=$1::uuid", jobID).Scan(&jobStatus, &attempts); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM job_attempts WHERE job_id=$1::uuid", jobID).Scan(&attemptRows); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "queued" || attempts != 0 || attemptRows != 0 {
		t.Fatalf("claim was not rolled back: job=%s attempts=%d attempt_rows=%d", jobStatus, attempts, attemptRows)
	}
}

// A claim authenticated before revocation must observe the committed disabled state.
func TestProbeClaimCannotPassConcurrentRevocation(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"
	digest := sha256.Sum256([]byte(token))
	var probeID, configID, runID, jobID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('revocation-race-probe','external',$1,'active') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO configs(protocol,fingerprint) VALUES('vless','probe-revocation-race-fixture') RETURNING id::text").Scan(&configID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO test_runs(config_id,probe_id,profile,engine,status,region)
		VALUES($1::uuid,$2::uuid,'quick','tcp-connect-v1','queued','external') RETURNING id::text`, configID, probeID).Scan(&runID); err != nil {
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

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var status string
	if err := tx.QueryRow(ctx, "SELECT status FROM probes WHERE id=$1::uuid FOR UPDATE", probeID).Scan(&status); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(ProbeHandler{DB: db}).RegisterAgent(mux)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/probe/v1/jobs/claim", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		done <- rec
	}()
	// Wait until the handler has authenticated and is blocked on the probe-row
	// lock. This makes the test exercise the race rather than only the final state.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var blocked bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE wait_event_type='Lock' AND query LIKE '%SELECT status FROM probes%'
		)`).Scan(&blocked); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if blocked {
			break
		}
		if time.Now().After(deadline) {
			_ = tx.Rollback(ctx)
			t.Fatal("claim handler did not block on the probe-row lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := tx.Exec(ctx, "UPDATE probes SET status='disabled' WHERE id=$1::uuid", probeID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	rec := <-done
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("claim after revocation status = %d, want 401; body=%s", rec.Code, rec.Body.String())
	}
	var jobStatus string
	var attempts int
	if err := db.QueryRow(ctx, "SELECT status,attempts FROM jobs WHERE id=$1::uuid", jobID).Scan(&jobStatus, &attempts); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "queued" || attempts != 0 {
		t.Fatalf("revoked probe claimed work: job=%s attempts=%d", jobStatus, attempts)
	}
}

func TestProbeHeartbeatCannotReactivateRevokedProbe(t *testing.T) {
	db := scoringIntegrationDB(t)
	ctx := context.Background()
	token := "chp_GGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGGG"
	digest := sha256.Sum256([]byte(token))
	var probeID string
	if err := db.QueryRow(ctx, `INSERT INTO probes(name,region,credential_hash,status)
		VALUES('revoked-heartbeat-probe','external',$1,'revoked') RETURNING id::text`,
		hex.EncodeToString(digest[:])).Scan(&probeID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(ProbeHandler{DB: db}).RegisterAgent(mux)
	req := httptest.NewRequest(http.MethodPost, "/probe/v1/heartbeat", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked heartbeat status = %d, want 401", rec.Code)
	}
	var status string
	if err := db.QueryRow(ctx, "SELECT status FROM probes WHERE id=$1::uuid", probeID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "revoked" {
		t.Fatalf("revoked probe status changed to %q", status)
	}
}
