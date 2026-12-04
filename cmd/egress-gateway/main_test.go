package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadHMACKeyAcceptsPrivate32ByteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "egress-hmac.key")
	want := bytes.Repeat([]byte{0x5a}, 32)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadHMACKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("loaded key does not match")
	}
}

func TestLoadHMACKeyRejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	shortPath := filepath.Join(dir, "short.key")
	if err := os.WriteFile(shortPath, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHMACKey(shortPath); err == nil {
		t.Fatal("expected short key rejection")
	}

	openPath := filepath.Join(dir, "open.key")
	if err := os.WriteFile(openPath, bytes.Repeat([]byte{1}, 32), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHMACKey(openPath); err == nil {
		t.Fatal("expected permissive file mode rejection")
	}

	linkPath := filepath.Join(dir, "link.key")
	if err := os.Symlink(shortPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHMACKey(linkPath); err == nil {
		t.Fatal("expected symlink rejection")
	}
}
