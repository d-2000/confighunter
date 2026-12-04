package egress

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestControlHandlerDoesNotExposeCONNECT(t *testing.T) {
	key := bytes.Repeat([]byte{0x41}, 32)
	auth, err := NewAuthenticator(key)
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	gateway := &Gateway{Registry: registry}
	handler, err := NewControlHandler(registry, gateway, auth)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodConnect, "http://gateway", nil)
	req.Host = "8.8.8.8:443"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("CONNECT on control handler = %d, want 404", rec.Code)
	}
}

func TestDataHandlerDoesNotExposeGrantIssuance(t *testing.T) {
	registry := NewRegistry()
	handler, err := NewDataHandler(&Gateway{Registry: registry})
	if err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(grantRequest{
		TargetIP: "8.8.8.8", TargetPort: 443, TTLSeconds: 60,
		MaxDurationSeconds: 20, MaxConnections: 1, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/grants", bytes.NewReader(payload))
	key := bytes.Repeat([]byte{0x52}, 32)
	if err := SignRequest(req, payload, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("grant issuance on data handler = %d, want 404", rec.Code)
	}

	connect := httptest.NewRequest(http.MethodConnect, "http://gateway", nil)
	connect.Host = "8.8.8.8:443"
	connectRec := httptest.NewRecorder()
	handler.ServeHTTP(connectRec, connect)
	if connectRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized CONNECT = %d, want 401", connectRec.Code)
	}
}
