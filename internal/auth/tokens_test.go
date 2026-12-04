package auth

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestOpaqueTokensPersistOnlyDigest(t *testing.T) {
	raw, digest, err := NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	if raw == "" || len(digest) != 32 {
		t.Fatalf("unexpected token output: %q/%d", raw, len(digest))
	}
	sum := sha256.Sum256([]byte(raw))
	if !bytes.Equal(digest, sum[:]) {
		t.Fatal("opaque token digest does not match the encoded token")
	}
	if bytes.Contains(digest, []byte(raw)) {
		t.Fatal("digest unexpectedly contains raw token")
	}
}
