package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func authIntegrationDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db, err := storage.Open(ctx, dsn, 4, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	const integrationLockID int64 = 0x4348494E54454752
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := migrate.AcquireLock(ctx, conn); err != nil {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		_ = migrate.ReleaseLock(ctx, conn)
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := migrate.ReleaseLock(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "TRUNCATE admin_login_attempts, admin_sessions, admin_recovery_codes, admin_users CASCADE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = conn.Exec(cleanupCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(cleanupCtx)
		db.Close()
	})
	return db
}

func TestAdministratorAuthenticationLifecyclePostgres(t *testing.T) {
	db := authIntegrationDB(t)
	ctx := context.Background()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	envelope, err := pipeline.NewEnvelope("auth-integration-key", key)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(db, envelope, "ConfigHunter Test")
	if err != nil {
		t.Fatal(err)
	}

	const username = "integration-admin"
	const password = "integration-password-with-entropy"
	bootstrap, err := service.Bootstrap(ctx, username, password)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if _, err := service.Bootstrap(ctx, username, password); !errors.Is(err, ErrAlreadySetup) {
		t.Fatalf("second Bootstrap error = %v, want ErrAlreadySetup", err)
	}

	provisioning, err := url.Parse(bootstrap.ProvisioningURI)
	if err != nil {
		t.Fatal(err)
	}
	totpSecret, err := decodeTOTPSecret(provisioning.Query().Get("secret"))
	if err != nil {
		t.Fatal(err)
	}
	enrollmentStep := time.Now().Unix() / 30
	enrollmentCode := totpCode(totpSecret, enrollmentStep)
	recoveryCodes, err := service.ConfirmSetup(ctx, bootstrap.BootstrapToken, enrollmentCode)
	if err != nil {
		t.Fatalf("ConfirmSetup: %v", err)
	}
	if len(recoveryCodes) != 10 {
		t.Fatalf("recovery code count = %d, want 10", len(recoveryCodes))
	}
	if _, err := service.ConfirmSetup(ctx, bootstrap.BootstrapToken, enrollmentCode); !errors.Is(err, ErrInvalidSetup) {
		t.Fatalf("reused setup token error = %v, want ErrInvalidSetup", err)
	}

	remote := "192.0.2.44:45678"
	firstLogin, err := service.Login(ctx, username, password, recoveryCodes[0], remote)
	if err != nil {
		t.Fatalf("login with recovery code: %v", err)
	}
	session, err := service.Authenticate(ctx, firstLogin.SessionToken)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if session.Username != username || !VerifyCSRF(session, firstLogin.CSRFToken) {
		t.Fatal("authenticated session identity or CSRF token is invalid")
	}
	if err := service.Logout(ctx, firstLogin.SessionToken); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := service.Authenticate(ctx, firstLogin.SessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("authenticated after logout: %v", err)
	}
	if _, err := service.Login(ctx, username, password, recoveryCodes[0], remote); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("reused recovery code login error = %v, want ErrUnauthenticated", err)
	}

	// A future-step TOTP is accepted within the configured one-step skew window.
	totpStep := time.Now().Unix()/30 + 1
	totpCodeValue := totpCode(totpSecret, totpStep)
	secondLogin, err := service.Login(ctx, username, password, totpCodeValue, remote)
	if err != nil {
		t.Fatalf("login with TOTP: %v", err)
	}
	if _, err := service.Login(ctx, username, password, totpCodeValue, remote); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("replayed TOTP login error = %v, want ErrUnauthenticated", err)
	}
	if err := service.Logout(ctx, secondLogin.SessionToken); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		if _, err := service.Login(ctx, username, "incorrect-password", "000000", remote); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("failed login %d error = %v, want ErrUnauthenticated", i+1, err)
		}
	}
	if _, err := service.Login(ctx, username, password, "000000", remote); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("login after five failures error = %v, want ErrRateLimited", err)
	}
}

func TestBootstrapAndEnrollmentAreSingleUseUnderConcurrency(t *testing.T) {
	db := authIntegrationDB(t)
	ctx := context.Background()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("r", 32)))
	envelope, err := pipeline.NewEnvelope("auth-race-key", key)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(db, envelope, "ConfigHunter Test")
	if err != nil {
		t.Fatal(err)
	}

	const username = "race-admin"
	const password = "race-password-with-enough-entropy"
	type bootstrapOutcome struct {
		result BootstrapResult
		err    error
	}
	start := make(chan struct{})
	outcomes := make(chan bootstrapOutcome, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := service.Bootstrap(ctx, username, password)
			outcomes <- bootstrapOutcome{result: result, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(outcomes)

	var bootstrap BootstrapResult
	successes, alreadySetup := 0, 0
	for outcome := range outcomes {
		switch {
		case outcome.err == nil:
			successes++
			bootstrap = outcome.result
		case errors.Is(outcome.err, ErrAlreadySetup):
			alreadySetup++
		default:
			t.Fatalf("concurrent Bootstrap returned unexpected error: %v", outcome.err)
		}
	}
	if successes != 1 || alreadySetup != 1 {
		t.Fatalf("concurrent Bootstrap outcomes: success=%d already-setup=%d; want 1/1", successes, alreadySetup)
	}
	if time.Until(bootstrap.ExpiresAt) <= 0 || time.Until(bootstrap.ExpiresAt) > bootstrapTokenTTL {
		t.Fatalf("bootstrap expiry is outside configured window: %s", bootstrap.ExpiresAt)
	}

	provisioning, err := url.Parse(bootstrap.ProvisioningURI)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := decodeTOTPSecret(provisioning.Query().Get("secret"))
	if err != nil {
		t.Fatal(err)
	}
	code := totpCode(secret, time.Now().Unix()/30+1)
	type confirmOutcome struct {
		codes []string
		err   error
	}
	confirmStart := make(chan struct{})
	confirmOutcomes := make(chan confirmOutcome, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-confirmStart
			codes, err := service.ConfirmSetup(ctx, bootstrap.BootstrapToken, code)
			confirmOutcomes <- confirmOutcome{codes: codes, err: err}
		}()
	}
	close(confirmStart)
	wg.Wait()
	close(confirmOutcomes)

	confirmSuccesses, invalidSetup := 0, 0
	var recoveryCodes []string
	for outcome := range confirmOutcomes {
		switch {
		case outcome.err == nil:
			confirmSuccesses++
			recoveryCodes = outcome.codes
		case errors.Is(outcome.err, ErrInvalidSetup):
			invalidSetup++
		default:
			t.Fatalf("concurrent ConfirmSetup returned unexpected error: %v", outcome.err)
		}
	}
	if confirmSuccesses != 1 || invalidSetup != 1 || len(recoveryCodes) != 10 {
		t.Fatalf("concurrent ConfirmSetup outcomes: success=%d invalid=%d recovery-codes=%d; want 1/1/10",
			confirmSuccesses, invalidSetup, len(recoveryCodes))
	}

	type loginOutcome struct {
		result LoginResult
		err    error
	}
	loginStart := make(chan struct{})
	loginOutcomes := make(chan loginOutcome, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-loginStart
			result, err := service.Login(ctx, username, password, recoveryCodes[0], "192.0.2.90:40000")
			loginOutcomes <- loginOutcome{result: result, err: err}
		}()
	}
	close(loginStart)
	wg.Wait()
	close(loginOutcomes)

	loginSuccesses, unauthenticated := 0, 0
	var successfulLogin LoginResult
	for outcome := range loginOutcomes {
		switch {
		case outcome.err == nil:
			loginSuccesses++
			successfulLogin = outcome.result
		case errors.Is(outcome.err, ErrUnauthenticated):
			unauthenticated++
		default:
			t.Fatalf("concurrent recovery-code login returned unexpected error: %v", outcome.err)
		}
	}
	if loginSuccesses != 1 || unauthenticated != 1 {
		t.Fatalf("concurrent recovery-code outcomes: success=%d unauthenticated=%d; want 1/1",
			loginSuccesses, unauthenticated)
	}

	if _, err := service.Authenticate(ctx, successfulLogin.SessionToken); err != nil {
		t.Fatalf("newly created session did not authenticate: %v", err)
	}
	if _, err := db.Exec(ctx, "UPDATE admin_sessions SET expires_at=now() WHERE token_hash=$1",
		mustTokenDigest(t, successfulLogin.SessionToken)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(ctx, successfulLogin.SessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired session authentication error = %v, want ErrUnauthenticated", err)
	}
}

func TestExpiredBootstrapTokenCannotConfirmSetup(t *testing.T) {
	db := authIntegrationDB(t)
	ctx := context.Background()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("e", 32)))
	envelope, err := pipeline.NewEnvelope("auth-expiry-key", key)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(db, envelope, "ConfigHunter Test")
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, err := service.Bootstrap(ctx, "expiry-admin", "expiry-password-with-entropy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE admin_users SET bootstrap_expires_at=now()-interval '1 second' WHERE username=$1", bootstrap.Username); err != nil {
		t.Fatal(err)
	}
	provisioning, err := url.Parse(bootstrap.ProvisioningURI)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := decodeTOTPSecret(provisioning.Query().Get("secret"))
	if err != nil {
		t.Fatal(err)
	}
	code := totpCode(secret, time.Now().Unix()/30+1)
	if _, err := service.ConfirmSetup(ctx, bootstrap.BootstrapToken, code); !errors.Is(err, ErrInvalidSetup) {
		t.Fatalf("expired bootstrap token error = %v, want ErrInvalidSetup", err)
	}

	// An expired, unconfirmed record must not permanently lock out bootstrap.
	restarted, err := service.Bootstrap(ctx, bootstrap.Username, "replacement-password-with-entropy")
	if err != nil {
		t.Fatalf("Bootstrap after expired enrollment: %v", err)
	}
	if restarted.BootstrapToken == bootstrap.BootstrapToken {
		t.Fatal("restarted bootstrap reused the expired token")
	}
	if _, err := service.Bootstrap(ctx, bootstrap.Username, "another-password-with-entropy"); !errors.Is(err, ErrAlreadySetup) {
		t.Fatalf("second active Bootstrap error = %v, want ErrAlreadySetup", err)
	}

	newProvisioning, err := url.Parse(restarted.ProvisioningURI)
	if err != nil {
		t.Fatal(err)
	}
	newSecret, err := decodeTOTPSecret(newProvisioning.Query().Get("secret"))
	if err != nil {
		t.Fatal(err)
	}
	newCode := totpCode(newSecret, time.Now().Unix()/30+1)
	if _, err := service.ConfirmSetup(ctx, restarted.BootstrapToken, newCode); err != nil {
		t.Fatalf("ConfirmSetup after bootstrap recovery: %v", err)
	}
}

func mustTokenDigest(t *testing.T, token string) []byte {
	t.Helper()
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}
