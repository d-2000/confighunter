package pipeline

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseSingBoxJSONOutboundsAndDedupesTags(t *testing.T) {
	body := []byte(`{
		"outbounds": [
			{"type":"vless","tag":"first","server":"NODE.EXAMPLE.org","server_port":443,"uuid":"11111111-1111-4111-8111-111111111111","tls":{"enabled":true}},
			{"type":"vless","tag":"second","server":"node.example.org","server_port":443,"uuid":"11111111-1111-4111-8111-111111111111","tls":{"enabled":true}},
			{"type":"direct","tag":"direct"}
		]
	}`)
	got, err := ParseConfigBatch(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalLines != 3 || got.Accepted != 1 || got.Duplicates != 1 || got.Rejected != 1 {
		t.Fatalf("unexpected report: %+v", got)
	}
	if got.Configs[0].Protocol != "vless" {
		t.Fatalf("protocol = %q", got.Configs[0].Protocol)
	}
	var canonical map[string]any
	if err := json.Unmarshal(got.Configs[0].Canonical, &canonical); err != nil {
		t.Fatal(err)
	}
	if _, exists := canonical["tag"]; exists {
		t.Fatal("presentation-only tag must not be part of canonical identity")
	}
	if canonical["server"] != "node.example.org" {
		t.Fatalf("server was not normalized: %#v", canonical["server"])
	}
}

func TestParseSingBoxJSONSupportsProtocolCredentialShapes(t *testing.T) {
	outbounds := []string{
		`{"type":"vmess","server":"vmess.example.org","server_port":443,"uuid":"11111111-1111-4111-8111-111111111111"}`,
		`{"type":"trojan","server":"trojan.example.org","server_port":443,"password":"secret"}`,
		`{"type":"shadowsocks","server":"ss.example.org","server_port":8388,"method":"aes-128-gcm","password":"secret"}`,
		`{"type":"hysteria2","server":"hy2.example.org","server_port":443,"password":"secret"}`,
		`{"type":"tuic","server":"tuic.example.org","server_port":443,"uuid":"11111111-1111-4111-8111-111111111111","password":"secret"}`,
	}
	body := []byte(`{"outbounds":[` + strings.Join(outbounds, ",") + `]}`)
	got, err := ParseConfigBatch(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != len(outbounds) || got.Rejected != 0 {
		t.Fatalf("unexpected report: %+v", got)
	}
	if got.Configs[2].Protocol != "ss" {
		t.Fatalf("Shadowsocks protocol = %q", got.Configs[2].Protocol)
	}
	var shadowsocks map[string]any
	if err := json.Unmarshal(got.Configs[2].Canonical, &shadowsocks); err != nil {
		t.Fatal(err)
	}
	if shadowsocks["type"] != "shadowsocks" {
		t.Fatalf("canonical engine type = %#v, want shadowsocks", shadowsocks["type"])
	}
}

func TestParseSingBoxJSONRejectsInvalidPortAndMissingCredentials(t *testing.T) {
	body := []byte(`{"outbounds":[
		{"type":"vless","server":"node.example.org","server_port":70000,"uuid":"id"},
		{"type":"trojan","server":"node.example.org","server_port":443}
	]}`)
	got, err := ParseConfigBatch(body)
	if err == nil {
		t.Fatal("expected fully invalid sing-box JSON to fail")
	}
	if got.Rejected != 2 || got.Accepted != 0 {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestParseLegacyShadowsocksBase64URI(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:secret@ss.example.org:8388"))
	got, err := ParseConfigBatch([]byte("ss://" + encoded))
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != 1 || got.Configs[0].Protocol != "ss" {
		t.Fatalf("unexpected report: %+v", got)
	}
	if strings.Contains(string(got.Configs[0].Canonical), encoded) {
		t.Fatal("legacy base64 wrapper should be normalized to SIP002 URI")
	}
}

func TestParseBase64WrappedSingBoxJSON(t *testing.T) {
	plain := []byte(`{"outbounds":[{"type":"vless","server":"node.example.org","server_port":443,"uuid":"11111111-1111-4111-8111-111111111111"}]}`)
	encoded := base64.StdEncoding.EncodeToString(plain)
	got, err := ParseConfigBatch([]byte(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != 1 || got.Configs[0].Protocol != "vless" {
		t.Fatalf("unexpected report: %+v", got)
	}
}
