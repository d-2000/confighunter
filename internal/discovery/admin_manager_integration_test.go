package discovery

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/migrate"
	"github.com/d-2000/confighunter/internal/storage"
	"github.com/d-2000/confighunter/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sourceManagerIntegrationDB(t *testing.T) *pgxpool.Pool {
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
	const lockID int64 = 0x4348494E54454752
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockID); err != nil {
		conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if err := (migrate.Runner{Files: migrations.Files}).Apply(ctx, conn); err != nil {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockID)
		conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `TRUNCATE audit_logs, jobs, source_config_links, config_versions, configs, source_snapshots, sources CASCADE`); err != nil {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockID)
		conn.Close(ctx)
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = conn.Exec(cleanupCtx, "SELECT pg_advisory_unlock($1)", lockID)
		_ = conn.Close(cleanupCtx)
		db.Close()
	})
	return db
}

func TestAdminSourceManagerLifecyclePostgres(t *testing.T) {
	db := sourceManagerIntegrationDB(t)
	ctx := context.Background()
	manager, err := NewAdminSourceManager(db, NewWebProvider(), NewGitHubProvider())
	if err != nil {
		t.Fatal(err)
	}
	candidate := Candidate{Type: SourceWeb, URL: "https://feeds.example.org/configs.txt", Name: "Public feed", Description: "Initial description", DiscoveredBy: "admin"}
	source, created, err := manager.Create(ctx, candidate, "integration-admin")
	if err != nil {
		t.Fatal(err)
	}
	if !created || source.Status != "pending" || source.PollingIntervalSeconds != 3600 {
		t.Fatalf("unexpected source create: %+v created=%v", source, created)
	}
	_, created, err = manager.Create(ctx, candidate, "integration-admin")
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("duplicate source was reported as newly created")
	}
	name := "Reviewed feed"
	description := "Updated description"
	interval := 1800
	source, err = manager.Update(ctx, source.ID, "integration-admin", SourcePatch{Name: &name, Description: &description, PollingIntervalSeconds: &interval})
	if err != nil {
		t.Fatal(err)
	}
	if source.Name != name || source.Description != description || source.PollingIntervalSeconds != interval {
		t.Fatalf("unexpected updated source: %+v", source)
	}
	input := "https://feeds.example.org/one.txt\nhttps://feeds.example.org/one.txt#duplicate\nhttp://unsafe.example/txt"
	preview, err := manager.PreviewBatch(ctx, SourceWeb, input, 10)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Total != 3 || preview.Accepted != 1 || preview.Duplicates != 1 || preview.Rejected != 1 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	var before int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM sources").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != 1 {
		t.Fatalf("preview wrote source rows: count=%d", before)
	}
	report, err := manager.RegisterBatch(ctx, SourceWeb, input, "integration-admin", 10)
	if err != nil {
		t.Fatal(err)
	}
	if report.Accepted != 1 || report.Duplicates != 1 || report.Rejected != 1 {
		t.Fatalf("unexpected registration: %+v", report)
	}
	if err := manager.Refresh(ctx, source.ID, "integration-admin"); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if err := manager.SetStatus(ctx, source.ID, "paused", "integration-admin"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Refresh(ctx, source.ID, "integration-admin"); err == nil {
		t.Fatal("paused source refresh was accepted")
	}
	telegram, _, err := manager.Create(ctx, Candidate{Type: SourceTelegram, URL: "https://t.me/example_channel"}, "integration-admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Refresh(ctx, telegram.ID, "integration-admin"); err != ErrUnsupportedRefresh {
		t.Fatalf("Telegram refresh error = %v", err)
	}
	page, err := manager.List(ctx, SourceFilter{Type: "web", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("unexpected source page: %+v", page)
	}
	var jobs, audits int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE job_type='collect_source' AND status='queued'").Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE actor='integration-admin' AND action LIKE 'source.%'").Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 {
		t.Fatalf("queued source jobs=%d, want 1", jobs)
	}
	if audits < 6 {
		t.Fatalf("source audit events=%d, want at least 6", audits)
	}
	if strings.Contains(source.URL, "#") {
		t.Fatal("canonical URL retained fragment")
	}
}

func TestAdminSourceManagerCreateNormalizesGitHubBlobURLPostgres(t *testing.T) {
	db := sourceManagerIntegrationDB(t)
	manager, err := NewAdminSourceManager(db, NewGitHubProvider(), NewWebProvider())
	if err != nil {
		t.Fatal(err)
	}
	source, created, err := manager.Create(context.Background(), Candidate{
		Type: SourceGitHub,
		URL:  "https://github.com/acme/profiles/blob/main/subscriptions/free.txt#readme",
		Name: "GitHub feed",
	}, "integration-admin")
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected source to be created")
	}
	want := "https://raw.githubusercontent.com/acme/profiles/main/subscriptions/free.txt"
	if source.URL != want {
		t.Fatalf("canonical URL = %q, want %q", source.URL, want)
	}
}
