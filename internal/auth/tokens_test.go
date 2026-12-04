package auth

import (
	"bytes"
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
	if bytes.Contains(digest, []byte(raw)) {
		t.Fatal("digest unexpectedly contains raw token")
	}
}
