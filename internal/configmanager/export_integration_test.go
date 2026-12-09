package configmanager

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/d-2000/confighunter/internal/pipeline"
)

func newExportTestManager(t *testing.T) (*Manager, context.Context) {
	t.Helper()
	db := configManagerIntegrationDB(t)
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	envelope, err := pipeline.NewEnvelope("export-test-key", key)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := New(db, envelope)
	if err != nil {
		t.Fatal(err)
	}
	return manager, context.Background()
}

func importExportTestConfig(t *testing.T, manager *Manager, ctx context.Context) string {
	t.Helper()
	_, err := manager.ImportWithActor(ctx, []byte("vless://private-token@node.example.org:443?security=tls#label"), "export-admin")
	if err != nil {
		t.Fatal(err)
	}
	page, err := manager.List(ctx, ConfigFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("config count = %d, want 1", len(page.Items))
	}
	return page.Items[0].ID
}

func TestConfigVersionDownloadAndLatestBulkExport(t *testing.T) {
	manager, ctx := newExportTestManager(t)
	configID := importExportTestConfig(t, manager, ctx)
	versions, err := manager.ListVersions(ctx, configID)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if len(versions) != 1 {
		t.Fatalf("version count = %d, want 1", len(versions))
	}
	want := "vless://private-token@node.example.org:443?security=tls"
	downloaded, err := manager.DownloadVersion(ctx, configID, versions[0].ID, "export-admin")
	if err != nil {
		t.Fatalf("DownloadVersion: %v", err)
	}
	if string(downloaded) != want {
		t.Fatalf("downloaded = %q, want %q", downloaded, want)
	}
	exported, err := manager.ExportLatest(ctx, []string{configID}, "export-admin")
	if err != nil {
		t.Fatalf("ExportLatest: %v", err)
	}
	if string(exported) != want+"\n" {
		t.Fatalf("exported = %q, want %q", exported, want+"\n")
	}
	var auditCount int
	if err := manager.db.QueryRow(ctx, `
		SELECT count(*) FROM audit_logs
		WHERE actor='export-admin'
		  AND action IN ('config.version.downloaded', 'config.exported')`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 2 {
		t.Fatalf("export audit count = %d, want 2", auditCount)
	}
}

func TestConfigVersionDownloadRejectsTamperedCiphertext(t *testing.T) {
	manager, ctx := newExportTestManager(t)
	configID := importExportTestConfig(t, manager, ctx)
	versions, err := manager.ListVersions(ctx, configID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("ListVersions = %v, %v", versions, err)
	}
	if _, err := manager.db.Exec(ctx, `
		UPDATE config_versions
		SET encrypted_payload=set_byte(encrypted_payload, 0, (get_byte(encrypted_payload, 0) + 1) % 256)
		WHERE id=$1::uuid`, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.DownloadVersion(ctx, configID, versions[0].ID, "export-admin"); err == nil {
		t.Fatal("tampered ciphertext was downloaded")
	}
	var auditCount int
	if err := manager.db.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='config.version.downloaded'").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 0 {
		t.Fatalf("download audit count = %d, want 0", auditCount)
	}
}

func TestExportLatestRejectsDuplicateIDs(t *testing.T) {
	manager, ctx := newExportTestManager(t)
	configID := importExportTestConfig(t, manager, ctx)
	_, err := manager.ExportLatest(ctx, []string{configID, configID}, "export-admin")
	if !errors.Is(err, ErrInvalidExportRequest) {
		t.Fatalf("error = %v, want ErrInvalidExportRequest", err)
	}
}
