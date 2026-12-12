package pipeline

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	maxConfigItems          = 1000
	maxConfigLine           = 16 << 10
	maxConfigBody           = 2 << 20
	CanonicalizationVersion = 2
)

var supportedSchemes = map[string]bool{
	"vless": true, "vmess": true, "trojan": true, "ss": true,
	"hysteria2": true, "hy2": true, "tuic": true, "socks": true, "http": true,
}

type ParsedConfig struct {
	Protocol    string
	Canonical   []byte
	Fingerprint string
}

type ParseReport struct {
	TotalLines int
	Accepted   int
	Duplicates int
	Rejected   int
	// Truncated is true when the source held more distinct valid configs than
	// maxConfigItems. The first maxConfigItems are kept; the rest are ignored
	// instead of rejecting the whole source.
	Truncated bool
	Configs   []ParsedConfig
}

func ParseConfigs(body []byte) ([]ParsedConfig, error) {
	report, err := ParseConfigBatch(body)
	if err != nil {
		return nil, err
	}
	return report.Configs, nil
}

func ParseConfigBatch(body []byte) (ParseReport, error) {
	return parseConfigBatch(body, 0)
}

func parseConfigBatch(body []byte, depth int) (ParseReport, error) {
	if len(body) == 0 {
		return ParseReport{}, errors.New("pipeline: empty source body")
	}
	if len(body) > maxConfigBody {
		return ParseReport{}, errors.New("pipeline: source body exceeds limit")
	}
	if report, recognized, err := parseSingBoxJSON(body); recognized {
		return report, err
	}
	// Decode a whole-body subscription before scanning lines: encoded feeds can
	// be much longer than the per-config line limit.
	if depth == 0 && !bytes.Contains(body, []byte("://")) {
		if decoded, ok := decodeSubscriptionBody(body); ok && !bytes.Equal(decoded, body) {
			nested, err := parseConfigBatch(decoded, depth+1)
			if err == nil && nested.Accepted > 0 {
				return nested, nil
			}
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), maxConfigLine)
	seen := make(map[string]struct{})
	result := ParseReport{Configs: make([]ParsedConfig, 0)}
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		result.TotalLines++
		cfg, ok := parseConfigLine(line)
		if !ok {
			result.Rejected++
			continue
		}
		if _, exists := seen[cfg.Fingerprint]; exists {
			result.Duplicates++
			continue
		}
		if len(result.Configs) >= maxConfigItems {
			// Large aggregator feeds are common. Keep the first maxConfigItems
			// distinct configs and stop scanning rather than discarding the feed.
			result.Truncated = true
			break
		}
		seen[cfg.Fingerprint] = struct{}{}
		result.Configs = append(result.Configs, cfg)
	}
	if err := scanner.Err(); err != nil {
		if strings.Contains(err.Error(), "token too long") {
			return ParseReport{}, fmt.Errorf("pipeline: line %d exceeds limit", lineNo)
		}
		return ParseReport{}, fmt.Errorf("pipeline: scan source: %w", err)
	}
	result.Accepted = len(result.Configs)
	if result.Accepted == 0 {
		return result, errors.New("pipeline: no supported valid configs found")
	}
	return result, nil
}

func decodeSubscriptionBody(body []byte) ([]byte, bool) {
	raw := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if raw == "" || strings.Contains(raw, "://") || len(raw) > maxConfigBody {
		return nil, false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		decoded, err := enc.DecodeString(raw)
		if err != nil || len(decoded) == 0 || len(decoded) > maxConfigBody || bytes.IndexByte(decoded, 0) >= 0 {
			continue
		}
		return decoded, true
	}
	return nil, false
}

func parseConfigLine(line string) (ParsedConfig, bool) {
	sep := strings.Index(line, "://")
	if sep <= 0 {
		return ParsedConfig{}, false
	}
	protocol := strings.ToLower(line[:sep])
	if !supportedSchemes[protocol] {
		return ParsedConfig{}, false
	}
	if protocol == "vmess" {
		if cfg, ok := parseVMessJSON(line[sep+3:]); ok {
			return cfg, true
		}
	}
	if protocol == "ss" {
		if cfg, ok := parseLegacyShadowsocks(line); ok {
			return cfg, true
		}
	}
	u, err := url.Parse(line)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.User == nil && u.Hostname() == "" {
		return ParsedConfig{}, false
	}
	if u.Hostname() == "" || strings.ContainsAny(u.Hostname(), " \t\r\n") {
		return ParsedConfig{}, false
	}
	port := u.Port()
	if port == "" {
		return ParsedConfig{}, false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return ParsedConfig{}, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return ParsedConfig{}, false
	}
	if ip := net.ParseIP(host); ip == nil {
		u.Host = strings.Replace(u.Host, u.Hostname(), host, 1)
	}
	u.Scheme = protocol
	u.Fragment, u.RawFragment = "", ""
	canonical := []byte(u.String())
	sum := sha256.Sum256(canonical)
	return ParsedConfig{Protocol: protocol, Canonical: canonical, Fingerprint: hex.EncodeToString(sum[:])}, true
}

func parseVMessJSON(encoded string) (ParsedConfig, bool) {
	decoded, ok := decodeBase64Token(encoded)
	if !ok {
		return ParsedConfig{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(decoded))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil || len(fields) == 0 {
		return ParsedConfig{}, false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ParsedConfig{}, false
	}
	address, _ := fields["add"].(string)
	id, _ := fields["id"].(string)
	port := ""
	switch value := fields["port"].(type) {
	case string:
		port = value
	case json.Number:
		port = value.String()
	}
	n, err := strconv.Atoi(port)
	if !validConfigHost(address) || strings.TrimSpace(id) == "" || err != nil || n < 1 || n > 65535 {
		return ParsedConfig{}, false
	}
	fields["add"] = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(address), "."))
	fields["port"] = json.Number(strconv.Itoa(n))
	delete(fields, "ps")
	delete(fields, "remark")
	canonical, err := json.Marshal(fields)
	if err != nil {
		return ParsedConfig{}, false
	}
	sum := sha256.Sum256(canonical)
	return ParsedConfig{Protocol: "vmess", Canonical: canonical, Fingerprint: hex.EncodeToString(sum[:])}, true
}

func decodeBase64Token(value string) ([]byte, bool) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxConfigLine {
		return nil, false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		decoded, err := enc.DecodeString(value)
		if err == nil && len(decoded) > 0 && len(decoded) <= maxConfigLine {
			return decoded, true
		}
	}
	return nil, false
}
