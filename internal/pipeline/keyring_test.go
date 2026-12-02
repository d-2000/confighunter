package pipeline

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestKeyringDecryptsOldKeysAndEncryptsWithActiveKey(t *testing.T) {
	oldBytes := bytes.Repeat([]byte{1}, 32)
	newBytes := bytes.Repeat([]byte{2}, 32)
	oldKey := base64.StdEncoding.EncodeToString(oldBytes)
	newKey := base64.StdEncoding.EncodeToString(newBytes)

	oldEnvelope, err := NewEnvelope("old-2026", oldKey)
	if err != nil {
		t.Fatal(err)
	}
	oldCiphertext, err := oldEnvelope.Seal([]byte("secret-config"), []byte("config-id"))
	if err != nil {
		t.Fatal(err)
	}
	keyring, err := NewKeyringEnvelope("new-2026", map[string]string{
		"old-2026": oldKey,
		"new-2026": newKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := keyring.OpenWithKeyID("old-2026", oldCiphertext, []byte("config-id"))
	if err != nil || string(plain) != "secret-config" {
		t.Fatalf("decrypt with old key = %q, %v", plain, err)
	}
	newCiphertext, err := keyring.Seal([]byte("next-secret"), []byte("config-id"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.OpenWithKeyID("new-2026", newCiphertext, []byte("config-id")); err != nil {
		t.Fatalf("new ciphertext not readable by active key: %v", err)
	}
	if _, err := keyring.OpenWithKeyID("missing-key", oldCiphertext, []byte("config-id")); err == nil {
		t.Fatal("expected unknown key ID rejection")
	}
}

func TestKeyringRequiresActiveKeyAndValidKeySizes(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	if _, err := NewKeyringEnvelope("missing", map[string]string{"present": key}); err == nil {
		t.Fatal("expected missing active key rejection")
	}
	if _, err := NewKeyringEnvelope("active", map[string]string{"active": "not-base64"}); err == nil {
		t.Fatal("expected malformed key rejection")
	}
}

func TestLoadKeyringFileRequiresNonWritablePermissions(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	path := filepath.Join(t.TempDir(), "keyring.json")
	if err := os.WriteFile(path, []byte(`{"test-key":"`+key+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyringFile("test-key", path); err != nil {
		t.Fatalf("LoadKeyringFile() error = %v", err)
	}
	if err := os.Chmod(path, 0660); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyringFile("test-key", path); err == nil {
		t.Fatal("expected group-writable keyring rejection")
	}
}
