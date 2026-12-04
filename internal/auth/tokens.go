package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// NewOpaqueToken returns a 256-bit URL-safe bearer token and its SHA-256 digest.
// Persist only the digest; the raw token is shown to the caller once.
func NewOpaqueToken() (raw string, digest []byte, err error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", nil, fmt.Errorf("auth: generate opaque token: %w", err)
	}
	raw := base64.RawURLEncoding.EncodeToString(value)
	sum := sha256.Sum256([]byte(raw))
	return raw, sum[:], nil
}

func HashRecoveryCode(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

// NewRecoveryCodes returns ten one-time recovery codes and their database hashes.
func NewRecoveryCodes() ([]string, [][]byte, error) {
	const count = 10
	codes := make([]string, 0, count)
	hashes := make([][]byte, 0, count)
	for i := 0; i < count; i++ {
		value := make([]byte, 10)
		if _, err := rand.Read(value); err != nil {
			return nil, nil, fmt.Errorf("auth: generate recovery code: %w", err)
		}
		code := strings.ToUpper(hex.EncodeToString(value))
		formatted := code[:5] + "-" + code[5:10] + "-" + code[10:15] + "-" + code[15:]
		codes = append(codes, formatted)
		hashes = append(hashes, HashRecoveryCode(formatted))
	}
	return codes, hashes, nil
}
