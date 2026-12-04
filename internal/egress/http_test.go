package egress

import (
	"bytes"
	"errors"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func signedGrantRequest(t *testing.T, key []byte, payload []byte) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/grants", bytes.NewReader(payload))
	if err := SignRequest(req, payload, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestValidateListenAddressRejectsPublicWildcardAndDNS(t *testing.T) {
	for _, address := range []string{"0.0.0.0:8090", "[::]:8090", "8.8.8.8:8090", "example.com:8090", "169.254.1.1:8090"} {
		if err := ValidateListenAddress(address); err == nil {
			t.Errorf("ValidateListenAddress(%q) unexpectedly succeeded", address)
		}
	}
	for _, address := range []string{"127.0.0.1:8090", "192.168.10.2:8090", "[fd00::2]:8090"} {
		if err := ValidateListenAddress(address); err != nil {
			t.Errorf("ValidateListenAddress(%q): %v", address, err)
		}
	}
}

func TestListenPrivateOpensOnlyValidatedAddress(t *testing.T) {
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := ListenPrivate(address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if _, ok := listener.Addr().(*net.TCPAddr); !ok {
		t.Fatalf("listener address type = %T, want TCPAddr", listener.Addr())
	}
	if _, err := ListenPrivate("0.0.0.0:8090"); err == nil {
		t.Fatal("ListenPrivate accepted a wildcard address")
	}
}

func TestGrantAPIRequiresHMACAndRejectsReplay(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	auth, err := NewAuthenticator(key)
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	handler, err := NewHTTPHandler(registry, &Gateway{Registry: registry}, auth)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(grantRequest{
		TargetIP: "8.8.8.8", TargetPort: 443, TTLSeconds: 60,
		MaxDurationSeconds: 20, MaxConnections: 2, MaxBytes: 1 << 20,
	})

	unsigned := httptest.NewRequest(http.MethodPost, "/v1/grants", bytes.NewReader(payload))
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, unsigned)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned status = %d, want 401", unauthorized.Code)
	}

	req := signedGrantRequest(t, key, payload)
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, req)
	if first.Code != http.StatusCreated {
		t.Fatalf("signed status = %d, body=%s", first.Code, first.Body.String())
	}
	var response grantResponse
	if err := json.Unmarshal(first.Body.Bytes(), &response); err != nil || response.Token == "" {
		t.Fatalf("grant response invalid: %v", err)
	}
	req.Body = io.NopCloser(bytes.NewReader(payload))
	replay := httptest.NewRecorder()
	handler.ServeHTTP(replay, req)
	if replay.Code != http.StatusConflict {
		t.Fatalf("replay status = %d, want 409", replay.Code)
	}
}

func TestGrantAPIRejectsTamperedBodyAndUnknownFields(t *testing.T) {
	key := bytes.Repeat([]byte{0x24}, 32)
	auth, _ := NewAuthenticator(key)
	registry := NewRegistry()
	handler, _ := NewHTTPHandler(registry, &Gateway{Registry: registry}, auth)
	payload := []byte(`{"target_ip":"8.8.8.8","target_port":443,"ttl_seconds":60,"max_duration_seconds":20,"max_connections":1,"max_bytes":1024,"extra":"bad"}`)
	req := signedGrantRequest(t, key, payload)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown-field status = %d, want 400", recorder.Code)
	}

	payload = []byte(`{"target_ip":"8.8.8.8","target_port":443,"ttl_seconds":60,"max_duration_seconds":20,"max_connections":1,"max_bytes":1024}`)
	req = signedGrantRequest(t, key, payload)
	req.Body = http.NoBody
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("tampered-body status = %d, want 401", recorder.Code)
	}
}

func TestGatewayConnectRouteIsRegistered(t *testing.T) {
	registry := NewRegistry()
	auth, _ := NewAuthenticator(bytes.Repeat([]byte{1}, 32))
	handler, err := NewHTTPHandler(registry, &Gateway{Registry: registry}, auth)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodConnect, "http://gateway", nil)
	req.Host = "8.8.8.8:443"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("CONNECT without grant status = %d, want 401", recorder.Code)
	}
}

func TestAuthenticatorRetainsNonceUntilSignedTimestampExpires(t *testing.T) {
	key := bytes.Repeat([]byte{0x31}, 32)
	auth, err := NewAuthenticator(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	req := httptest.NewRequest(http.MethodPost, "/v1/grants", nil)
	if err := SignRequest(req, nil, key, now.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := auth.verify(req, nil, now); err != nil {
		t.Fatalf("initial verification: %v", err)
	}
	// The signature is still within the accepted timestamp window here.
	// Its nonce must remain reserved even though 30 seconds elapsed since receipt.
	if err := auth.verify(req, nil, now.Add(31*time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("verification after receipt window = %v, want replay rejection", err)
	}
}

func TestAuthenticatorRejectsShortKey(t *testing.T) {
	if _, err := NewAuthenticator([]byte("short")); err == nil {
		t.Fatal("NewAuthenticator accepted a short key")
	}
}
