package configmanager

import (
	"context"
	"encoding/base64"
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

func configManagerIntegrationDB(t *testing.T) *pgxpool.Pool {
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
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `TRUNCATE audit_logs, source_config_links, config_versions, configs, sources CASCADE`); err != nil {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		_ = conn.Close(ctx)
		db.Close()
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

func TestConfigManagerAdminLifecyclePostgres(t *testing.T) {
	db := configManagerIntegrationDB(t)
	ctx := context.Background()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("c", 32)))
	envelope, err := pipeline.NewEnvelope("config-manager-integration-key", key)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := New(db, envelope)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("vless://private-token@node.example.org:443?security=tls#edge")
	report, err := manager.ImportWithActor(ctx, body, "integration-admin")
	if err != nil {
		t.Fatalf("ImportWithActor: %v", err)
	}
	if report.Imported != 1 || report.New != 1 {
		t.Fatalf("unexpected import report: %+v", report)
	}
	page, err := manager.List(ctx, ConfigFilter{Visibility: "private", Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("unexpected config page: %+v", page)
	}
	id := page.Items[0].ID
	detail, err := manager.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if detail.VersionCount != 1 || detail.SourceCount != 1 || detail.Visibility != "private" {
		t.Fatalf("unexpected config detail: %+v", detail)
	}
	name, notes, visibility, status := "Reviewed node", "Reviewed manually", "curated", "disabled"
	tags := []string{"stable", "iran-vps", "stable"}
	updated, err := manager.UpdateMetadata(ctx, id, "integration-admin", MetadataPatch{
		DisplayName: &name, Notes: &notes, Tags: &tags, Visibility: &visibility, Status: &status,
	})
	if err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}
	if updated.DisplayName != name || updated.Notes != notes || updated.Visibility != visibility ||
		updated.Status != status || len(updated.Tags) != 2 || updated.VersionCount != 1 {
		t.Fatalf("unexpected updated config: %+v", updated)
	}
	var auditCount int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE actor='integration-admin' AND action IN ('config.imported','config.metadata.updated')").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 2 {
		t.Fatalf("audit count = %d, want 2", auditCount)
	}
	if _, err := manager.UpdateMetadata(ctx, id, "integration-admin", MetadataPatch{Visibility: ptr("public")}); err == nil {
		t.Fatal("public visibility was enabled without a publishing workflow")
	}
}

func ptr(value string) *string { return &value }
