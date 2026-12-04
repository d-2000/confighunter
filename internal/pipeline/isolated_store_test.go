package pipeline

import (
	"encoding/json"
	"testing"

	"github.com/d-2000/confighunter/internal/runner"
)

func TestBuildIsolatedEngineConfigCreatesMandatorySingBoxDetour(t *testing.T) {
	engine, raw, host, port, err := buildIsolatedEngineConfig("vless", []byte(`{"type":"vless","server":"node.example","server_port":443,"uuid":"00000000-0000-4000-8000-000000000001"}`))
	if err != nil {
		t.Fatal(err)
	}
	if engine != runner.EngineSingBox || host != "node.example" || port != 443 {
		t.Fatalf("unexpected plan identity: %s %s:%d", engine, host, port)
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	outbounds := config["outbounds"].([]any)
	tested := outbounds[0].(map[string]any)
	adapter := outbounds[1].(map[string]any)
	if tested["detour"] != "confighunter-egress" || adapter["tag"] != "confighunter-egress" || adapter["server"] != "127.0.0.1" {
		t.Fatalf("generated config does not force the egress adapter: %#v", outbounds)
	}
}

func TestBuildIsolatedEngineConfigPinsXrayOutbound(t *testing.T) {
	engine, raw, host, port, err := buildIsolatedEngineConfig("vless", []byte(`{"protocol":"vless","settings":{"vnext":[{"address":"node.example","port":443,"users":[{"id":"00000000-0000-4000-8000-000000000001"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if engine != runner.EngineXray || host != "node.example" || port != 443 {
		t.Fatalf("unexpected plan identity: %s %s:%d", engine, host, port)
	}
	pinned, err := pinGeneratedEngineTarget(engine, raw, host, "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(pinned, &config); err != nil {
		t.Fatal(err)
	}
	outbounds := config["outbounds"].([]any)
	tested := outbounds[0].(map[string]any)
	settings := tested["settings"].(map[string]any)
	server := settings["vnext"].([]any)[0].(map[string]any)
	if server["address"] != "1.1.1.1" || tested["proxySettings"].(map[string]any)["tag"] != "confighunter-egress" {
		t.Fatalf("Xray destination was not pinned behind the adapter: %#v", tested)
	}
}

func TestBuildIsolatedEngineConfigRejectsUnsafeOrUnsupportedFields(t *testing.T) {
	for _, raw := range []string{
		`{"type":"vless","server":"node.example","server_port":443,"uuid":"x","tls":{"enabled":true}}`,
		`{"type":"vless","server":"node.example","server_port":443,"uuid":"x","route":{"final":"direct"}}`,
		`{"protocol":"vless","settings":{"vnext":[{"address":"node.example","port":443,"users":[{"id":"x"}]}]},"streamSettings":{"network":"ws"}}`,
	} {
		if _, _, _, _, err := buildIsolatedEngineConfig("vless", []byte(raw)); err == nil {
			t.Fatalf("expected unsupported config rejection: %s", raw)
		}
	}
}
