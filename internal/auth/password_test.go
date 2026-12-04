package auth

import (
	"strings"
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("a-long-admin-password-2026")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	ok, err := VerifyPassword(hash, "a-long-admin-password-2026")
	if err != nil || !ok {
		t.Fatalf("verify = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong-password-2026")
	if err != nil || ok {
		t.Fatalf("wrong password verify = %v, %v", ok, err)
	}
}

func TestPasswordPolicyAndMalformedHashes(t *testing.T) {
	for _, password := range []string{"short", strings.Repeat("x", 1025)} {
		if _, err := HashPassword(password); err == nil {
			t.Fatalf("expected policy rejection for %d bytes", len(password))
		}
	}
	for _, hash := range []string{"", "$argon2id$bad", "$argon2id$v=19$m=1,t=1,p=1$c2FsdA$a2V5"} {
		if _, err := VerifyPassword(hash, "anything"); err == nil {
			t.Fatalf("expected malformed hash rejection: %q", hash)
		}
	}
}
