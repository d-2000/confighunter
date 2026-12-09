package configmanager

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/d-2000/confighunter/internal/pipeline"
)

func TestFormatVMessExportRemainsImportable(t *testing.T) {
	canonical := []byte(`{"add":"node.example.org","id":"00000000-0000-0000-0000-000000000001","port":443}`)
	sum := sha256.Sum256(canonical)
	exported, err := formatExportContent("vmess", hex.EncodeToString(sum[:]), canonical)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported) < len("vmess://") || string(exported[:len("vmess://")]) != "vmess://" {
		t.Fatalf("exported VMess config has invalid prefix: %q", exported)
	}
	parsed, err := pipeline.ParseConfigBatch(exported)
	if err != nil {
		t.Fatalf("exported VMess config could not be parsed: %v", err)
	}
	if parsed.Accepted != 1 || string(parsed.Configs[0].Canonical) != string(canonical) {
		t.Fatalf("VMess round trip mismatch: %+v", parsed)
	}
}
