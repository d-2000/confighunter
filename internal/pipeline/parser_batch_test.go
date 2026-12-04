package pipeline

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseConfigBatchReportsInvalidAndDuplicateLines(t *testing.T) {
	body := []byte("# feed\nvless://id@EXAMPLE.org:443?security=tls#one\nvless://id@example.org:443?security=tls#two\nnot-a-config\n")
	got, err := ParseConfigBatch(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != 1 || got.Duplicates != 1 || got.Rejected != 1 || got.TotalLines != 3 {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestParseConfigBatchDecodesBase64Subscription(t *testing.T) {
	plain := "vless://id@node.example.org:443?security=tls\ntrojan://secret@other.example.org:443\n"
	got, err := ParseConfigBatch([]byte(base64.StdEncoding.EncodeToString([]byte(plain))))
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != 2 || got.Configs[0].Protocol != "vless" || got.Configs[1].Protocol != "trojan" {
		t.Fatalf("unexpected decoded configs: %+v", got)
	}
}

func TestParseConfigBatchDecodesVMessJSONAndIgnoresRemark(t *testing.T) {
	firstJSON := `{"v":"2","ps":"first label","add":"node.example.org","port":"443","id":"11111111-1111-4111-8111-111111111111","net":"ws","tls":"tls","path":"/edge"}`
	secondJSON := `{"v":"2","ps":"second label","add":"node.example.org","port":"443","id":"11111111-1111-4111-8111-111111111111","net":"ws","tls":"tls","path":"/edge"}`
	first, err := ParseConfigBatch([]byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(firstJSON))))
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseConfigBatch([]byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(secondJSON))))
	if err != nil {
		t.Fatal(err)
	}
	if first.Configs[0].Fingerprint != second.Configs[0].Fingerprint {
		t.Fatal("VMess remark must not affect fingerprint")
	}
}

func TestParseConfigBatchRejectsOversizedBodyAndMalformedBase64(t *testing.T) {
	if _, err := ParseConfigBatch([]byte(strings.Repeat("a", maxConfigBody+1))); err == nil {
		t.Fatal("expected oversized body rejection")
	}
	if _, err := ParseConfigBatch([]byte(strings.Repeat("!", 128))); err == nil {
		t.Fatal("expected malformed input rejection")
	}
}

func TestVMessJSONFingerprintNormalizesHostAndPortRepresentations(t *testing.T) {
	firstJSON := `{"v":"2","ps":"one","add":"NODE.EXAMPLE.org","port":"443","id":"11111111-1111-4111-8111-111111111111","net":"ws","tls":"tls","path":"/edge"}`
	secondJSON := `{"v":"2","ps":"two","add":"node.example.org","port":443,"id":"11111111-1111-4111-8111-111111111111","net":"ws","tls":"tls","path":"/edge"}`
	first, err := ParseConfigBatch([]byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(firstJSON))))
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseConfigBatch([]byte("vmess://" + base64.StdEncoding.EncodeToString([]byte(secondJSON))))
	if err != nil {
		t.Fatal(err)
	}
	if first.Configs[0].Fingerprint != second.Configs[0].Fingerprint {
		t.Fatal("VMess host case and numeric/string port representations must normalize identically")
	}
}
