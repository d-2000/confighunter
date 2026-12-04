package pipeline

import (
	"encoding/json"
	"testing"
)

func TestParseXrayJSONOutbounds(t *testing.T) {
	body := []byte(`{
		"outbounds": [
			{
				"tag": "proxy-label",
				"protocol": "vless",
				"settings": {
					"vnext": [{
						"address": "NODE.EXAMPLE.org",
						"port": 443,
						"users": [{"id":"11111111-1111-4111-8111-111111111111","encryption":"none","flow":"xtls-rprx-vision"}]
					}]
				},
				"streamSettings": {
					"network": "tcp",
					"security": "reality",
					"realitySettings": {"serverName":"front.example.org","publicKey":"public-key","shortId":"abcd"}
				}
			},
			{
				"protocol": "trojan",
				"settings": {
					"servers": [{"address":"trojan.example.org","port":443,"password":"secret"}]
				}
			},
			{"protocol":"freedom","settings":{}}
		]
	}`)
	got, err := ParseConfigBatch(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalLines != 3 || got.Accepted != 2 || got.Rejected != 1 {
		t.Fatalf("unexpected report: %+v", got)
	}
	if got.Configs[0].Protocol != "vless" || got.Configs[1].Protocol != "trojan" {
		t.Fatalf("unexpected protocols: %+v", got.Configs)
	}
	var canonical map[string]any
	if err := json.Unmarshal(got.Configs[0].Canonical, &canonical); err != nil {
		t.Fatal(err)
	}
	if _, exists := canonical["tag"]; exists {
		t.Fatal("presentation-only Xray tag must not affect canonical identity")
	}
	settings := canonical["settings"].(map[string]any)
	vnext := settings["vnext"].([]any)
	server := vnext[0].(map[string]any)
	if server["address"] != "node.example.org" {
		t.Fatalf("Xray address was not normalized: %#v", server["address"])
	}
}

func TestParseXrayJSONRejectsMissingCredentials(t *testing.T) {
	body := []byte(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"node.example.org","port":443,"users":[{"encryption":"none"}]}]}}]}`)
	if _, err := ParseConfigBatch(body); err == nil {
		t.Fatal("expected invalid Xray outbound to be rejected")
	}
}
