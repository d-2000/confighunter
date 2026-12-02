package pipeline

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestEnvelopeAuthenticatesPayloadAndContext(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	env, err := NewEnvelope("key-2026-01", key)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("vless://secret@example.org:443")
	sealed, err := env.Seal(plain, []byte("config-123"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := env.Open(sealed, []byte("config-123"))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open() = %q, %v", got, err)
	}
	if _, err := env.Open(sealed, []byte("other-config")); err == nil {
		t.Fatal("expected associated-data authentication failure")
	}
}

func TestEnvelopeRequiresExactly32KeyBytes(t *testing.T) {
	for _, key := range [][]byte{nil, bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{1}, 31), bytes.Repeat([]byte{1}, 33)} {
		if _, err := NewEnvelope("key", base64.StdEncoding.EncodeToString(key)); err == nil {
			t.Errorf("expected invalid key rejection for %d bytes", len(key))
		}
	}
}
