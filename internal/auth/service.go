package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrUnauthenticated = errors.New("authentication failed")
	ErrRateLimited     = errors.New("login temporarily rate limited")
	ErrAlreadySetup    = errors.New("administrator is already initialized")
	ErrInvalidSetup    = errors.New("invalid or expired setup token")
	ErrInvalidInput    = errors.New("invalid authentication input")
)

const (
	loginLimit        = 5
	argonConcurrency  = 2
	sessionTTL        = 12 * time.Hour
	bootstrapTokenTTL = 15 * time.Minute
)

type Service struct {
	db                *pgxpool.Pool
	envelope          *pipeline.Envelope
	issuer            string
	dummyPasswordHash string
	kdfSlots          chan struct{}
}

type BootstrapResult struct {
	Username        string
	ProvisioningURI string
	BootstrapToken  string
	ExpiresAt       time.Time
}

type LoginResult struct {
	Username     string
	SessionToken string
	CSRFToken    string
	ExpiresAt    time.Time
}

type Session struct {
	AdminID   string
	Username  string
	CSRFHash  []byte
	ExpiresAt time.Time
}

func NewService(db *pgxpool.Pool, envelope *pipeline.Envelope, issuer string) (*Service, error) {
	if db == nil || envelope == nil || envelope.KeyID() == "" {
		return nil, errors.New("auth: database and encryption keyring are required")
	}
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		issuer = "ConfigHunter"
	}
	dummyHash, err := HashPassword("confighunter-dummy-password-never-valid")
	if err != nil {
		return nil, fmt.Errorf("auth: initialize dummy password verifier: %w", err)
	}
	return &Service{
		db: db, envelope: envelope, issuer: issuer, dummyPasswordHash: dummyHash,
		kdfSlots: make(chan struct{}, argonConcurrency),
	}, nil
}

// Bootstrap creates the first administrator exactly once. The caller must
// deliver the provisioning URI and bootstrap token through a trusted local TTY.
func (s *Service) Bootstrap(ctx context.Context, username, password string) (BootstrapResult, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) < 3 || len(username) > 64 {
		return BootstrapResult{}, ErrInvalidInput
	}
	for _, r := range username {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '.' && r != '_' && r != '-' {
			return BootstrapResult{}, ErrInvalidInput
		}
	}
	passwordHash, err := HashPassword(password)
	if err != nil {
		return BootstrapResult{}, err
	}
	secret, err := NewTOTPSecret()
	if err != nil {
		return BootstrapResult{}, err
	}
	provisioningURI, err := TOTPProvisioningURI(s.issuer, username, secret)
	if err != nil {
		return BootstrapResult{}, err
	}
	bootstrapToken, tokenHash, err := NewOpaqueToken()
	if err != nil {
		return BootstrapResult{}, err
	}
	adminID, err := newUUID()
	if err != nil {
		return BootstrapResult{}, err
	}
	ciphertext, err := s.envelope.Seal([]byte(secret), []byte(adminID))
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: encrypt TOTP secret: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: begin bootstrap: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(0x434841444D494E31)); err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: lock bootstrap: %w", err)
	}
	// Expired, incomplete bootstrap records must not permanently block
	// first-admin recovery. The advisory lock serializes this cleanup with
	// every concurrent Bootstrap attempt. Confirmed and active records remain.
	if _, err := tx.Exec(ctx, `
		DELETE FROM admin_users
		WHERE disabled_at IS NULL
			AND totp_enabled_at IS NULL
			AND bootstrap_token_hash IS NOT NULL
			AND bootstrap_expires_at IS NOT NULL
			AND bootstrap_expires_at <= now()`); err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: remove expired bootstrap: %w", err)
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM admin_users WHERE disabled_at IS NULL").Scan(&count); err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: check existing administrator: %w", err)
	}
	if count != 0 {
		return BootstrapResult{}, ErrAlreadySetup
	}
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO admin_users
			(id, username, password_hash, totp_secret_ciphertext, totp_key_id, bootstrap_token_hash, bootstrap_expires_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, now() + ($7 * interval '1 second'))
		RETURNING bootstrap_expires_at`,
		adminID, username, passwordHash, ciphertext, s.envelope.KeyID(), tokenHash, int64(bootstrapTokenTTL/time.Second)).Scan(&expiresAt)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: create administrator: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return BootstrapResult{}, fmt.Errorf("auth: commit bootstrap: %w", err)
	}
	return BootstrapResult{Username: username, ProvisioningURI: provisioningURI, BootstrapToken: bootstrapToken, ExpiresAt: expiresAt.UTC()}, nil
}

// ConfirmSetup atomically consumes the one-time bootstrap token, enables TOTP,
// records its counter, and stores recovery-code digests.
func (s *Service) ConfirmSetup(ctx context.Context, token, code string) ([]string, error) {
	if len(token) < 32 || len(token) > 128 {
		return nil, ErrInvalidSetup
	}
	tokenHash := sha256.Sum256([]byte(token))
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("auth: begin setup confirmation: %w", err)
	}
	defer tx.Rollback(ctx)

	var adminID, keyID string
	var ciphertext []byte
	err = tx.QueryRow(ctx, `
		SELECT id::text, totp_secret_ciphertext, totp_key_id
		FROM admin_users
		WHERE bootstrap_token_hash=$1 AND bootstrap_expires_at > now()
			AND totp_enabled_at IS NULL AND disabled_at IS NULL
		FOR UPDATE`, tokenHash[:]).Scan(&adminID, &ciphertext, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidSetup
	}
	if err != nil {
		return nil, fmt.Errorf("auth: load bootstrap identity: %w", err)
	}
	secret, err := s.envelope.OpenWithKeyID(keyID, ciphertext, []byte(adminID))
	if err != nil {
		return nil, fmt.Errorf("auth: decrypt TOTP secret: %w", err)
	}
	step, ok := VerifyTOTPAt(string(secret), code, time.Now())
	if !ok {
		return nil, ErrInvalidSetup
	}
	codes, hashes, err := NewRecoveryCodes()
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE admin_users
		SET bootstrap_token_hash=NULL, bootstrap_expires_at=NULL,
			totp_enabled_at=now(), totp_last_used_step=$2, updated_at=now()
		WHERE id=$1::uuid AND bootstrap_token_hash=$3 AND totp_enabled_at IS NULL`,
		adminID, step, tokenHash[:])
	if err != nil {
		return nil, fmt.Errorf("auth: enable TOTP: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return nil, ErrInvalidSetup
	}
	for _, digest := range hashes {
		if _, err := tx.Exec(ctx, "INSERT INTO admin_recovery_codes(admin_id, code_hash) VALUES ($1::uuid, $2)", adminID, digest); err != nil {
			return nil, fmt.Errorf("auth: store recovery code: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("auth: commit setup confirmation: %w", err)
	}
	return codes, nil
}

func (s *Service) Login(ctx context.Context, username, password, code, remoteAddr string) (LoginResult, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) == 0 || len(username) > 64 || len(password) == 0 || len(password) > 1024 || len(code) > 128 {
		return LoginResult{}, ErrUnauthenticated
	}
	if err := s.acquireKDFSlot(ctx); err != nil {
		return LoginResult{}, err
	}
	defer s.releaseKDFSlot()

	identifiers := loginIdentifiers(username, remoteAddr)
	attemptID, err := s.reserveLoginAttempt(ctx, identifiers)
	if err != nil {
		return LoginResult{}, err
	}
	keepAttempt := false
	defer func() {
		if !keepAttempt {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.deleteLoginAttempt(cleanupCtx, attemptID)
		}
	}()

	var adminID, storedUsername, passwordHash, keyID string
	var ciphertext []byte
	var enabled bool
	err = s.db.QueryRow(ctx, `
		SELECT id::text, username, password_hash, totp_secret_ciphertext, totp_key_id,
			(totp_enabled_at IS NOT NULL)
		FROM admin_users
		WHERE username=$1 AND disabled_at IS NULL`, username).
		Scan(&adminID, &storedUsername, &passwordHash, &ciphertext, &keyID, &enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = VerifyPassword(s.dummyPasswordHash, password)
		keepAttempt = true
		return LoginResult{}, ErrUnauthenticated
	}
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: load administrator: %w", err)
	}
	passwordOK, err := VerifyPassword(passwordHash, password)
	if err != nil || !passwordOK || !enabled {
		keepAttempt = true
		return LoginResult{}, ErrUnauthenticated
	}
	secret, err := s.envelope.OpenWithKeyID(keyID, ciphertext, []byte(adminID))
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: decrypt TOTP secret: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: begin login: %w", err)
	}
	defer tx.Rollback(ctx)
	// The attempt was atomically reserved before password verification. Do not
	// count it against itself here; the reservation already serialized admission.

	accepted := false
	if step, ok := VerifyTOTPAt(string(secret), code, time.Now()); ok {
		tag, updateErr := tx.Exec(ctx, `
			UPDATE admin_users SET totp_last_used_step=$2, updated_at=now()
			WHERE id=$1::uuid AND totp_last_used_step < $2 AND disabled_at IS NULL AND totp_enabled_at IS NOT NULL`,
			adminID, step)
		if updateErr != nil {
			return LoginResult{}, fmt.Errorf("auth: consume TOTP step: %w", updateErr)
		}
		accepted = tag.RowsAffected() == 1
	}
	if !accepted {
		normalized := strings.ToUpper(strings.TrimSpace(code))
		if len(normalized) >= 16 && len(normalized) <= 64 {
			digest := HashRecoveryCode(normalized)
			tag, consumeErr := tx.Exec(ctx, `
				UPDATE admin_recovery_codes SET used_at=now()
				WHERE admin_id=$1::uuid AND code_hash=$2 AND used_at IS NULL`, adminID, digest)
			if consumeErr != nil {
				return LoginResult{}, fmt.Errorf("auth: consume recovery code: %w", consumeErr)
			}
			accepted = tag.RowsAffected() == 1
		}
	}
	if !accepted {
		_ = tx.Rollback(ctx)
		keepAttempt = true
		return LoginResult{}, ErrUnauthenticated
	}

	rawSession, sessionHash, err := NewOpaqueToken()
	if err != nil {
		return LoginResult{}, err
	}
	rawCSRF, csrfHash, err := NewOpaqueToken()
	if err != nil {
		return LoginResult{}, err
	}
	expires := time.Now().UTC().Add(sessionTTL)
	if _, err := tx.Exec(ctx, `
		INSERT INTO admin_sessions(token_hash, admin_id, csrf_hash, expires_at)
		VALUES ($1, $2::uuid, $3, $4)`, sessionHash, adminID, csrfHash, expires); err != nil {
		return LoginResult{}, fmt.Errorf("auth: create session: %w", err)
	}
	tag, err := tx.Exec(ctx, "UPDATE admin_login_attempts SET succeeded=true WHERE attempt_id=$1::uuid", attemptID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: finalize login attempt: %w", err)
	}
	if tag.RowsAffected() != 2 {
		return LoginResult{}, errors.New("auth: login reservation is incomplete")
	}
	if err := tx.Commit(ctx); err != nil {
		return LoginResult{}, fmt.Errorf("auth: commit login: %w", err)
	}
	keepAttempt = true
	return LoginResult{Username: storedUsername, SessionToken: rawSession, CSRFToken: rawCSRF, ExpiresAt: expires}, nil
}

func (s *Service) Authenticate(ctx context.Context, rawToken string) (Session, error) {
	if len(rawToken) < 32 || len(rawToken) > 128 {
		return Session{}, ErrUnauthenticated
	}
	digest := sha256.Sum256([]byte(rawToken))
	var session Session
	err := s.db.QueryRow(ctx, `
		UPDATE admin_sessions AS sess SET last_seen_at=now()
		FROM admin_users AS usr
		WHERE sess.token_hash=$1 AND sess.admin_id=usr.id
			AND sess.revoked_at IS NULL AND sess.expires_at > now()
			AND usr.disabled_at IS NULL AND usr.totp_enabled_at IS NOT NULL
		RETURNING usr.id::text, usr.username, sess.csrf_hash, sess.expires_at`, digest[:]).
		Scan(&session.AdminID, &session.Username, &session.CSRFHash, &session.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrUnauthenticated
	}
	if err != nil {
		return Session{}, fmt.Errorf("auth: validate session: %w", err)
	}
	return session, nil
}

func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if len(rawToken) < 32 || len(rawToken) > 128 {
		return nil
	}
	digest := sha256.Sum256([]byte(rawToken))
	_, err := s.db.Exec(ctx, "UPDATE admin_sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL", digest[:])
	if err != nil {
		return fmt.Errorf("auth: revoke session: %w", err)
	}
	return nil
}

func VerifyCSRF(session Session, token string) bool {
	if len(token) < 32 || len(token) > 128 || len(session.CSRFHash) != sha256.Size {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], session.CSRFHash) == 1
}

func (s *Service) acquireKDFSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.kdfSlots <- struct{}{}:
		return nil
	default:
		return ErrRateLimited
	}
}

func (s *Service) releaseKDFSlot() {
	<-s.kdfSlots
}

// reserveLoginAttempt serializes admission by source IP and persists the
// reservation before any Argon2id work. Each request contributes exactly two
// rows, preserving the existing five-failure threshold.
func (s *Service) reserveLoginAttempt(ctx context.Context, identifiers [][]byte) (string, error) {
	attemptID, err := newUUID()
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", fmt.Errorf("auth: begin login reservation: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", loginLockID(identifiers)); err != nil {
		return "", fmt.Errorf("auth: lock login reservation: %w", err)
	}
	var count int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM admin_login_attempts
		WHERE identifier_hash = ANY($1) AND succeeded=false
			AND attempted_at > now() - interval '15 minutes'`, identifiers).Scan(&count); err != nil {
		return "", fmt.Errorf("auth: count login attempts: %w", err)
	}
	if count >= loginLimit*2 {
		return "", ErrRateLimited
	}
	if _, err := tx.Exec(ctx, "DELETE FROM admin_login_attempts WHERE attempted_at < now() - interval '24 hours'"); err != nil {
		return "", fmt.Errorf("auth: prune old login attempts: %w", err)
	}
	for _, id := range identifiers {
		if _, err := tx.Exec(ctx, `
			INSERT INTO admin_login_attempts(identifier_hash, succeeded, attempt_id)
			VALUES ($1, false, $2::uuid)`, id, attemptID); err != nil {
			return "", fmt.Errorf("auth: insert login reservation: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("auth: commit login reservation: %w", err)
	}
	return attemptID, nil
}

func (s *Service) deleteLoginAttempt(ctx context.Context, attemptID string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM admin_login_attempts WHERE attempt_id=$1::uuid", attemptID)
	return err
}

func loginLockID(identifiers [][]byte) int64 {
	if len(identifiers) < 2 || len(identifiers[1]) < 8 {
		return 0
	}
	return int64(binary.BigEndian.Uint64(identifiers[1][:8]))
}

func loginIdentifiers(username, remoteAddr string) [][]byte {
	ip := strings.TrimSpace(remoteAddr)
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	userSum := sha256.Sum256([]byte("username:" + username + ":" + ip))
	ipSum := sha256.Sum256([]byte("remote:" + ip))
	return [][]byte{userSum[:], ipSum[:]}
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("auth: generate administrator ID: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}
