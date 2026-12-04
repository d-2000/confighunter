package egress

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestClientIssuesSignedGrant(t *testing.T) {
	key := bytes.Repeat([]byte{0x71}, 32)
	registry := NewRegistry()
	gateway := &Gateway{Registry: registry}
	auth, err := NewAuthenticator(key)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewControlHandler(registry, gateway, auth)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	client, err := NewClient(server.URL, key, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.IssueGrant(context.Background(), GrantRequest{
		TargetIP:       netip.MustParseAddr("8.8.8.8"),
		TargetPort:     443,
		TTL:            time.Minute,
		MaxDuration:    30 * time.Second,
		MaxConnections: 2,
		MaxBytes:       1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := base64.RawURLEncoding.DecodeString(got.Token)
	if err != nil || len(decoded) != tokenBytes {
		t.Fatalf("invalid token: %v", err)
	}
	if !got.ExpiresAt.After(time.Now()) {
		t.Fatal("grant expired")
	}
}

func TestClientRejectsInvalidGrantRequest(t *testing.T) {
	client, err := NewClient("http://egress-control:8091", bytes.Repeat([]byte{0x72}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.IssueGrant(context.Background(), GrantRequest{
		TargetIP:       netip.MustParseAddr("127.0.0.1"),
		TargetPort:     443,
		TTL:            time.Minute,
		MaxDuration:    time.Second,
		MaxConnections: 1,
		MaxBytes:       1024,
	})
	if !errors.Is(err, ErrInvalidGrantRequest) {
		t.Fatalf("error=%v", err)
	}
}

func TestClientRejectsMalformedGrantResponse(t *testing.T) {
	key := bytes.Repeat([]byte{0x73}, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(grantResponse{
			Token:     "not-a-token",
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}))
	defer server.Close()

	client, err := NewClient(server.URL, key, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.IssueGrant(context.Background(), GrantRequest{
		TargetIP:       netip.MustParseAddr("1.1.1.1"),
		TargetPort:     443,
		TTL:            time.Minute,
		MaxDuration:    time.Second,
		MaxConnections: 1,
		MaxBytes:       1024,
	})
	if !errors.Is(err, ErrInvalidGrantReply) {
		t.Fatalf("error=%v", err)
	}
}


func TestClientDoesNotFollowSignedGrantRedirects(t *testing.T) {
	key := bytes.Repeat([]byte{0x75}, 32)
	var redirectedRequests int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectedRequests++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(grantResponse{
			Token:     base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, tokenBytes)),
			ExpiresAt: time.Now().Add(time.Minute),
		})
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, nil, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	client, err := NewClient(redirector.URL, key, redirector.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.IssueGrant(context.Background(), GrantRequest{
		TargetIP:       netip.MustParseAddr("1.1.1.1"),
		TargetPort:     443,
		TTL:            time.Minute,
		MaxDuration:    time.Second,
		MaxConnections: 1,
		MaxBytes:       1024,
	})
	if !errors.Is(err, ErrGrantRejected) {
		t.Fatalf("error=%v, want ErrGrantRejected", err)
	}
	if redirectedRequests != 0 {
		t.Fatalf("redirect target received %d requests", redirectedRequests)
	}
}

func TestNewClientRejectsUnsafeEndpointShape(t *testing.T) {
	key := bytes.Repeat([]byte{0x74}, 32)
	for _, endpoint := range []string{
		"ftp://gateway",
		"***gateway",
		"http://gateway/path",
		"http://gateway?token=x",
		"http://gateway/#fragment",
	} {
		if _, err := NewClient(endpoint, key, nil); !errors.Is(err, ErrInvalidClient) {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
}
