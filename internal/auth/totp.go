package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpSecretBytes = 20
	totpDigits      = 6
	totpPeriod      = 30 * time.Second
)

// NewTOTPSecret creates a 160-bit secret suitable for Google Authenticator and Aegis.
func NewTOTPSecret() (string, error) {
	raw := make([]byte, totpSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("auth: generate TOTP secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

// TOTPProvisioningURI returns an otpauth URI. Treat it as a secret until enrollment.
func TOTPProvisioningURI(issuer, account, secret string) (string, error) {
	issuer = strings.TrimSpace(issuer)
	account = strings.TrimSpace(account)
	if issuer == "" || account == "" || len(issuer) > 64 || len(account) > 128 {
		return "", errors.New("auth: invalid TOTP issuer or account")
	}
	if _, err := decodeTOTPSecret(secret); err != nil {
		return "", err
	}
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{
		"secret":    {secret},
		"issuer":    {issuer},
		"algorithm": {"SHA1"},
		"digits":    {"6"},
		"period":    {"30"},
	}
	return "otpauth://totp/" + label + "?" + q.Encode(), nil
}

// VerifyTOTP implements RFC 6238 with a one-step clock-skew window.
func VerifyTOTP(secret, code string, now time.Time) bool {
	_, ok := VerifyTOTPAt(secret, code, now)
	return ok
}

// VerifyTOTPAt returns the matching time-step so a database update can reject
// replayed codes atomically across multiple server replicas.
func VerifyTOTPAt(secret, code string, now time.Time) (int64, bool) {
	raw, err := decodeTOTPSecret(secret)
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	current := now.Unix() / int64(totpPeriod/time.Second)
	for _, delta := range []int64{-1, 0, 1} {
		step := current + delta
		expected := totpCode(raw, step)
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(raw) != totpSecretBytes {
		return nil, errors.New("auth: invalid TOTP secret")
	}
	return raw, nil
}

func totpCode(secret []byte, counter int64) string {
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(counter))
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1_000_000)
}
