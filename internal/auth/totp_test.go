package auth

import (
	"testing"
	"bytes"
	"time"
)

func TestTOTPProvisioningAndVerification(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	now := time.Unix(59, 0)
	step, ok := VerifyTOTPAt(secret, "287082", now)
	if !ok || step != 1 {
		t.Fatalf("expected RFC 6238 test vector at step 1, got %d/%v", step, ok)
	}
	if VerifyTOTP(secret, "287083", now) {
		t.Fatal("invalid code accepted")
	}
	uri, err := TOTPProvisioningURI("ConfigHunter", "admin@example.invalid", secret)
	if err != nil {
		t.Fatal(err)
	}
	if uri == "" || uri[:14] != "otpauth://totp" {
		t.Fatalf("unexpected provisioning URI: %q", uri)
	}
}

func TestNewTOTPSecretAndRecoveryCodes(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeTOTPSecret(secret); err != nil {
		t.Fatal(err)
	}
	codes, hashes, err := NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 10 || len(hashes) != 10 {
		t.Fatalf("unexpected recovery code count: %d/%d", len(codes), len(hashes))
	}
	for i, code := range codes {
		if len(code) != 23 || len(hashes[i]) != 32 {
			t.Fatalf("invalid recovery code shape: %q", code)
		}
		if !bytes.Equal(hashes[i], HashRecoveryCode(code)) {
			t.Fatalf("recovery code %d hash does not match displayed code", i)
		}
	}
}
