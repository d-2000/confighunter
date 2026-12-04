package migrate

import (
	"testing"
	"testing/fstest"

	"github.com/d-2000/confighunter/migrations"
)

func TestLoadOrdersMigrationsNumerically(t *testing.T) {
	files := fstest.MapFS{
		"000010_later.sql":   &fstest.MapFile{Data: []byte("SELECT 10;")},
		"000002_earlier.sql": &fstest.MapFile{Data: []byte("SELECT 2;")},
		"README.md":          &fstest.MapFile{Data: []byte("ignored")},
	}
	got, err := (Runner{Files: files}).load(".")
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("migration count = %d, want 2", len(got))
	}
	if got[0].version != 2 || got[1].version != 10 {
		t.Fatalf("versions are not numerically sorted: %d, %d", got[0].version, got[1].version)
	}
	if got[0].hash == "" || got[1].hash == "" {
		t.Fatal("migration checksum must be calculated")
	}
}

func TestLoadRejectsDuplicateVersions(t *testing.T) {
	files := fstest.MapFS{
		"000001_first.sql":  &fstest.MapFile{Data: []byte("SELECT 1;")},
		"000001_second.sql": &fstest.MapFile{Data: []byte("SELECT 2;")},
	}
	if _, err := (Runner{Files: files}).load("."); err == nil {
		t.Fatal("expected duplicate version error")
	}
}

func TestLoadRejectsMalformedFilename(t *testing.T) {
	files := fstest.MapFS{"initial.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}}
	if _, err := (Runner{Files: files}).load("."); err == nil {
		t.Fatal("expected invalid filename error")
	}
}

func TestEmbeddedMigrationSet(t *testing.T) {
	got, err := (Runner{Files: migrations.Files}).load(".")
	if err != nil {
		t.Fatalf("load embedded migrations: %v", err)
	}
	if len(got) != 15 || got[0].version != 1 || got[1].version != 2 || got[2].version != 3 || got[3].version != 4 || got[4].version != 5 || got[5].version != 6 || got[6].version != 7 || got[7].version != 8 || got[8].version != 9 || got[9].version != 10 || got[10].version != 11 || got[11].version != 12 || got[12].version != 13 || got[13].version != 14 || got[14].version != 15 {
		versions := make([]int64, len(got))
		for i := range got {
			versions[i] = got[i].version
		}
		t.Fatalf("unexpected embedded migration versions: %v", versions)
	}
}
