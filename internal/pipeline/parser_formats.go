package pipeline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func parseSingBoxJSON(body []byte) (ParseReport, bool, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return ParseReport{}, false, nil
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ParseReport{}, false, nil
	}
	rawOutbounds, exists := root["outbounds"]
	if !exists {
		return ParseReport{}, false, nil
	}
	outbounds, ok := rawOutbounds.([]any)
	if !ok || len(outbounds) == 0 {
		return ParseReport{}, true, errors.New("pipeline: sing-box outbounds must be a non-empty array")
	}
	if len(outbounds) > maxConfigItems {
		return ParseReport{}, true, errors.New("pipeline: sing-box config contains too many outbounds")
	}

	report := ParseReport{TotalLines: len(outbounds), Configs: make([]ParsedConfig, 0, len(outbounds))}
	seen := make(map[string]struct{}, len(outbounds))
	for _, item := range outbounds {
		fields, ok := item.(map[string]any)
		if !ok {
			report.Rejected++
			continue
		}
		protocol, ok := fields["type"].(string)
		if !ok {
			report.Rejected++
			continue
		}
		protocol = strings.ToLower(strings.TrimSpace(protocol))
		switch protocol {
		case "shadowsocks":
			protocol = "ss"
		}
		if protocol != "vless" && protocol != "vmess" && protocol != "trojan" &&
			protocol != "ss" && protocol != "hysteria2" && protocol != "tuic" {
			report.Rejected++
			continue
		}
		server, ok := fields["server"].(string)
		if !ok || !validConfigHost(server) {
			report.Rejected++
			continue
		}
		port, ok := configPort(fields["server_port"])
		if !ok {
			report.Rejected++
			continue
		}
		if !validSingBoxCredentials(protocol, fields) {
			report.Rejected++
			continue
		}

		fields["type"] = protocol
		fields["server"] = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(server), "."))
		fields["server_port"] = json.Number(strconv.Itoa(port))
		delete(fields, "tag")
		canonical, err := json.Marshal(fields)
		if err != nil {
			report.Rejected++
			continue
		}
		sum := sha256.Sum256(canonical)
		fingerprint := hex.EncodeToString(sum[:])
		if _, exists := seen[fingerprint]; exists {
			report.Duplicates++
			continue
		}
		seen[fingerprint] = struct{}{}
		report.Configs = append(report.Configs, ParsedConfig{
			Protocol: protocol, Canonical: canonical, Fingerprint: fingerprint,
		})
	}
	report.Accepted = len(report.Configs)
	if report.Accepted == 0 {
		return report, true, errors.New("pipeline: sing-box JSON contains no supported valid outbounds")
	}
	return report, true, nil
}

func validConfigHost(value string) bool {
	host := strings.TrimSpace(value)
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t\r\n/%\\") {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func configPort(value any) (int, bool) {
	var raw string
	switch v := value.(type) {
	case json.Number:
		raw = v.String()
	case string:
		raw = v
	case float64:
		if v != float64(int(v)) {
			return 0, false
		}
		raw = strconv.Itoa(int(v))
	default:
		return 0, false
	}
	port, err := strconv.Atoi(raw)
	return port, err == nil && port >= 1 && port <= 65535
}

func validSingBoxCredentials(protocol string, fields map[string]any) bool {
	switch protocol {
	case "vless", "vmess":
		value, _ := fields["uuid"].(string)
		return strings.TrimSpace(value) != ""
	case "trojan", "hysteria2":
		value, _ := fields["password"].(string)
		return strings.TrimSpace(value) != ""
	case "ss":
		method, _ := fields["method"].(string)
		password, _ := fields["password"].(string)
		return strings.TrimSpace(method) != "" && strings.TrimSpace(password) != ""
	case "tuic":
		uuid, _ := fields["uuid"].(string)
		password, _ := fields["password"].(string)
		return strings.TrimSpace(uuid) != "" && strings.TrimSpace(password) != ""
	default:
		return false
	}
}

func parseLegacyShadowsocks(line string) (ParsedConfig, bool) {
	u, err := url.Parse(line)
	if err != nil || u == nil || u.Hostname() != "" {
		return ParsedConfig{}, false
	}
	raw := strings.TrimPrefix(line, "ss://")
	raw = strings.SplitN(raw, "#", 2)[0]
	decoded, ok := decodeBase64Token(raw)
	if !ok {
		return ParsedConfig{}, false
	}
	payload := string(decoded)
	at := strings.LastIndex(payload, "@")
	if at <= 0 || at == len(payload)-1 {
		return ParsedConfig{}, false
	}
	credentials := payload[:at]
	separator := strings.Index(credentials, ":")
	if separator <= 0 || separator == len(credentials)-1 {
		return ParsedConfig{}, false
	}
	endpoint, err := url.Parse("//" + payload[at+1:])
	if err != nil || endpoint.Hostname() == "" || endpoint.Port() == "" {
		return ParsedConfig{}, false
	}
	port, err := strconv.Atoi(endpoint.Port())
	if err != nil || port < 1 || port > 65535 {
		return ParsedConfig{}, false
	}
	canonicalURL := (&url.URL{
		Scheme: "ss",
		User: url.UserPassword(credentials[:separator], credentials[separator+1:]),
		Host: endpoint.Host,
	}).String()
	return parseConfigLine(canonicalURL)
}
