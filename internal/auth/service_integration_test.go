package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"strings"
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
