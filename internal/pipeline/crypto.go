package pipeline

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Envelope encrypts config payloads using AES-256-GCM. The key must be
// supplied out-of-band as base64; it is never read from the database.
type Envelope struct {
	keyID string
	aead  cipher.AEAD
	keys  map[string]cipher.AEAD
}

func NewEnvelope(keyID, encodedKey string) (*Envelope, error) {
	if strings.TrimSpace(keyID) == "" || len(keyID) > 128 {
		return nil, errors.New("pipeline: encryption key id is required")
	}
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil {
		return nil, fmt.Errorf("pipeline: decode encryption key: %w", err)
	}
	if len(key) != 32 {
		return nil, errors.New("pipeline: encryption key must decode to exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("pipeline: initialize AES: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("pipeline: initialize GCM: %w", err)
	}
	return &Envelope{keyID: keyID, aead: aead, keys: map[string]cipher.AEAD{keyID: aead}}, nil
}

func (e *Envelope) KeyID() string {
	if e == nil {
		return ""
	}
	return e.keyID
}

func (e *Envelope) Seal(plaintext, associatedData []byte) ([]byte, error) {
	if e == nil || e.aead == nil {
		return nil, errors.New("pipeline: encryption is not configured")
	}
	nonce := make([]byte, e.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("pipeline: generate nonce: %w", err)
	}
	return append(nonce, e.aead.Seal(nil, nonce, plaintext, associatedData)...), nil
}

func (e *Envelope) Open(ciphertext, associatedData []byte) ([]byte, error) {
	if e == nil {
		return nil, errors.New("pipeline: encryption is not configured")
	}
	return e.OpenWithKeyID(e.keyID, ciphertext, associatedData)
}

// OpenWithKeyID decrypts a payload using the key ID stored beside its ciphertext.
func (e *Envelope) OpenWithKeyID(keyID string, ciphertext, associatedData []byte) ([]byte, error) {
	if e == nil {
		return nil, errors.New("pipeline: encryption is not configured")
	}
	aead := e.keys[keyID]
	if aead == nil {
		return nil, fmt.Errorf("pipeline: encryption key %q is not present in keyring", keyID)
	}
	if len(ciphertext) < aead.NonceSize() {
		return nil, errors.New("pipeline: ciphertext is truncated")
	}
	nonce, body := ciphertext[:aead.NonceSize()], ciphertext[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, associatedData)
	if err != nil {
		return nil, fmt.Errorf("pipeline: decrypt payload with key %q: %w", keyID, err)
	}
	return plain, nil
}
