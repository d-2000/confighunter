package pipeline

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// NewKeyringEnvelope builds an envelope that encrypts with activeKeyID and can
// decrypt payloads written with any key in encodedKeys. Keys are base64-encoded
// 32-byte AES-256 keys and are supplied out of band.
func NewKeyringEnvelope(activeKeyID string, encodedKeys map[string]string) (*Envelope, error) {
	if strings.TrimSpace(activeKeyID) == "" || len(activeKeyID) > 128 {
		return nil, errors.New("pipeline: active encryption key id is required")
	}
	if len(encodedKeys) == 0 || len(encodedKeys) > 32 {
		return nil, errors.New("pipeline: keyring must contain between 1 and 32 keys")
	}
	keys := make(map[string]cipher.AEAD, len(encodedKeys))
	for id, encoded := range encodedKeys {
		if strings.TrimSpace(id) == "" || len(id) > 128 {
			return nil, errors.New("pipeline: invalid encryption key id")
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("pipeline: key %q must be base64 encoding of exactly 32 bytes", id)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("pipeline: initialize AES for key %q: %w", id, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("pipeline: initialize GCM for key %q: %w", id, err)
		}
		keys[id] = aead
	}
	active, ok := keys[activeKeyID]
	if !ok {
		return nil, errors.New("pipeline: active encryption key is missing from keyring")
	}
	return &Envelope{keyID: activeKeyID, aead: active, keys: keys}, nil
}

// LoadKeyringFile loads a JSON object mapping key IDs to base64 AES-256 keys.
// The file must not be writable by group or other users.
func LoadKeyringFile(activeKeyID, path string) (*Envelope, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("pipeline: encryption keyring file path is required")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("pipeline: stat encryption keyring: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("pipeline: encryption keyring must be a regular file not writable by group or others")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("pipeline: read encryption keyring: %w", err)
	}
	var encoded map[string]string
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&encoded); err != nil {
		return nil, fmt.Errorf("pipeline: parse encryption keyring: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("pipeline: encryption keyring contains trailing data")
	}
	return NewKeyringEnvelope(activeKeyID, encoded)
}
