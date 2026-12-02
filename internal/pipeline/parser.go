package pipeline

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	maxConfigItems = 1000
	maxConfigLine  = 16 << 10
	canonicalVersion = 1
)

var supportedSchemes = map[string]bool{
	"vless": true, "vmess": true, "trojan": true, "ss": true,
	"hysteria2": true, "hy2": true, "tuic": true, "socks": true, "http": true,
}

type ParsedConfig struct {
	Protocol string
	Canonical []byte
	Fingerprint string
}

func ParseConfigs(body []byte) ([]ParsedConfig, error) {
	if len(body) == 0 { return nil, errors.New("pipeline: empty source body") }
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), maxConfigLine)
	seen := make(map[string]struct{})
	result := make([]ParsedConfig, 0)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") { continue }
		if len(line) > maxConfigLine { return nil, fmt.Errorf("pipeline: line %d exceeds limit", lineNo) }
		cfg, ok := parseConfigLine(line)
		if !ok { continue }
		if _, exists := seen[cfg.Fingerprint]; exists { continue }
		seen[cfg.Fingerprint] = struct{}{}
		result = append(result, cfg)
		if len(result) > maxConfigItems { return nil, errors.New("pipeline: source contains too many configs") }
	}
	if err := scanner.Err(); err != nil { return nil, fmt.Errorf("pipeline: scan source: %w", err) }
	if len(result) == 0 { return nil, errors.New("pipeline: no supported valid configs found") }
	return result, nil
}

func parseConfigLine(line string) (ParsedConfig, bool) {
	sep := strings.Index(line, "://")
	if sep <= 0 { return ParsedConfig{}, false }
	protocol := strings.ToLower(line[:sep])
	if !supportedSchemes[protocol] { return ParsedConfig{}, false }
	u, err := url.Parse(line)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.User == nil && u.Hostname() == "" { return ParsedConfig{}, false }
	if u.Hostname() == "" || strings.ContainsAny(u.Hostname(), " \t\r\n") { return ParsedConfig{}, false }
	port := u.Port()
	if port == "" { return ParsedConfig{}, false }
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 { return ParsedConfig{}, false }
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" { return ParsedConfig{}, false }
	// Preserve secrets and protocol parameters, but normalize only scheme and
	// DNS host casing. Fragments are presentation metadata, not identity.
	u.Scheme = protocol
	if ip := net.ParseIP(host); ip == nil { u.Host = strings.Replace(u.Host, u.Hostname(), host, 1) }
	u.Fragment, u.RawFragment = "", ""
	canonical := []byte(u.String())
	sum := sha256.Sum256(canonical)
	return ParsedConfig{Protocol: protocol, Canonical: canonical, Fingerprint: hex.EncodeToString(sum[:])}, true
}
