package auth

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestLoginIdentifiersNormalizeRemotePort(t *testing.T) {
	first := loginIdentifiers("admin", "192.0.2.10:12345")
	second := loginIdentifiers("admin", "192.0.2.10:54321")
	if !bytes.Equal(first[0], second[0]) || !bytes.Equal(first[1], second[1]) {
		t.Fatal("login rate-limit identifiers must not vary with the source port")
	}
	otherIP := loginIdentifiers("admin", "192.0.2.11:12345")
	if bytes.Equal(first[1], otherIP[1]) {
		t.Fatal("different source IPs must have different IP rate-limit identifiers")
	}
}

func TestVerifyCSRF(t *testing.T) {
	raw, digest, err := NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	session := Session{CSRFHash: digest}
	if !VerifyCSRF(session, raw) {
		t.Fatal("valid CSRF token was rejected")
	}
	if VerifyCSRF(session, raw+"x") {
		t.Fatal("invalid CSRF token was accepted")
	}
	if VerifyCSRF(session, "") {
		t.Fatal("empty CSRF token was accepted")
	}
}

func TestKDFConcurrencyLimit(t *testing.T) {
	service := &Service{kdfSlots: make(chan struct{}, argonConcurrency)}
	if err := service.acquireKDFSlot(context.Background()); err != nil {
		t.Fatalf("first slot: %v", err)
	}
	if err := service.acquireKDFSlot(context.Background()); err != nil {
		t.Fatalf("second slot: %v", err)
	}
	if err := service.acquireKDFSlot(context.Background()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("third slot error = %v, want ErrRateLimited", err)
	}
	service.releaseKDFSlot()
	if err := service.acquireKDFSlot(context.Background()); err != nil {
		t.Fatalf("slot after release: %v", err)
	}
	service.releaseKDFSlot()
	service.releaseKDFSlot()
}

func TestKDFConcurrencyLimitHonorsCanceledContext(t *testing.T) {
	service := &Service{kdfSlots: make(chan struct{}, argonConcurrency)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := service.acquireKDFSlot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire error = %v, want context.Canceled", err)
	}
}
