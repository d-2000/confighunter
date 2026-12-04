package pipeline

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"

	"github.com/d-2000/confighunter/internal/netpolicy"
	"github.com/d-2000/confighunter/internal/runner"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IsolatedBenchmarkStore builds bounded plans from the latest encrypted
// config version and stores metadata-only results. It deliberately accepts
// only single-outbound JSON records; URI translation remains fail-closed.
type IsolatedBenchmarkStore struct {
	db       *pgxpool.Pool
	envelope *Envelope
	resolver benchmarkResolver
}

func NewIsolatedBenchmarkStore(db *pgxpool.Pool, envelope *Envelope) (*IsolatedBenchmarkStore, error) {
	if db == nil || envelope == nil || envelope.KeyID() == "" {
		return nil, errors.New("pipeline: database and encryption envelope are required")
	}
	return &IsolatedBenchmarkStore{db: db, envelope: envelope, resolver: net.DefaultResolver}, nil
}

func (s *IsolatedBenchmarkStore) IsolatedRunActive(ctx context.Context, runID, configID string) (bool, error) {
	if s == nil || s.db == nil || !validIsolatedUUID(runID) || !validIsolatedUUID(configID) {
		return false, errors.New("pipeline: invalid isolated benchmark run identity")
	}
	var status string
	err := s.db.QueryRow(ctx, "SELECT status FROM test_runs WHERE id=$1::uuid AND config_id=$2::uuid", runID, configID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errors.New("pipeline: isolated test run does not match config")
	}
	if err != nil {
		return false, fmt.Errorf("pipeline: load isolated test run status: %w", err)
	}
	return status == "queued" || status == "running", nil
}

func (s *IsolatedBenchmarkStore) BuildIsolatedPlan(ctx context.Context, configID string) (runner.Plan, error) {
	if s == nil || s.db == nil || s.envelope == nil || !validIsolatedUUID(configID) {
		return runner.Plan{}, errors.New("pipeline: invalid isolated benchmark config")
	}
	var protocol, keyID string
	var ciphertext []byte
	err := s.db.QueryRow(ctx, `
		SELECT c.protocol, v.encrypted_payload, v.encryption_key_id
		FROM configs c
		JOIN LATERAL (
			SELECT encrypted_payload, encryption_key_id
			FROM config_versions WHERE config_id=c.id
			ORDER BY created_at DESC, id DESC LIMIT 1
		) v ON true
		WHERE c.id=$1::uuid AND c.status NOT IN ('disabled','rejected')`, configID).
		Scan(&protocol, &ciphertext, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return runner.Plan{}, errors.New("pipeline: benchmark config or version not found")
	}
	if err != nil {
		return runner.Plan{}, fmt.Errorf("pipeline: load isolated config version: %w", err)
	}
	plain, err := s.envelope.OpenWithKeyID(keyID, ciphertext, []byte(configID))
	if err != nil {
		return runner.Plan{}, errors.New("pipeline: isolated config decryption failed")
	}
	defer clear(plain)

	engine, generated, host, port, err := buildIsolatedEngineConfig(protocol, plain)
	if err != nil {
		return runner.Plan{}, err
	}
	var addresses []netip.Addr
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		addresses = []netip.Addr{ip.Unmap()}
	} else {
		resolver := s.resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		addresses, err = resolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(addresses) == 0 {
			return runner.Plan{}, errors.New("pipeline: isolated benchmark DNS resolution failed")
		}
	}
	for _, address := range addresses {
		if !netpolicy.IsPublicAddr(address) {
			return runner.Plan{}, errors.New("pipeline: isolated benchmark destination rejected")
		}
	}
	target := addresses[0].Unmap()
	generated, err = pinGeneratedEngineTarget(engine, generated, host, target.String())
	if err != nil {
		return runner.Plan{}, err
	}
	return runner.NewPlan(engine, generated, target, uint16(port), runner.DefaultLimits())
}

// buildIsolatedEngineConfig accepts one canonical sing-box or Xray outbound.
// It strips all user-supplied top-level routing/inbound settings and constructs
// a fixed local SOCKS ingress plus a mandatory egress-adapter detour.
func buildIsolatedEngineConfig(protocol string, raw []byte) (runner.Engine, []byte, string, int, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var outbound map[string]any
	if err := decoder.Decode(&outbound); err != nil || outbound == nil {
		return "", nil, "", 0, errors.New("pipeline: isolated benchmark requires a supported JSON outbound")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", nil, "", 0, errors.New("pipeline: trailing isolated config data")
	}
	if kind, ok := outbound["type"].(string); ok {
		if !validSingBoxOutbound(protocol, outbound, kind) {
			return "", nil, "", 0, errors.New("pipeline: sing-box outbound contains unsupported fields or shape")
		}
		host, _ := outbound["server"].(string)
		port, ok := configPort(outbound["server_port"])
		if !ok || !validConfigHost(host) {
			return "", nil, "", 0, errors.New("pipeline: invalid sing-box endpoint")
		}
		delete(outbound, "tag")
		outbound["tag"] = "confighunter-tested"
		outbound["detour"] = "confighunter-egress"
		config := map[string]any{
			"log":      map[string]any{"level": "error"},
			"inbounds": []any{map[string]any{"type": "socks", "tag": "confighunter-in", "listen": "127.0.0.1", "listen_port": 2080}},
			"outbounds": []any{
				outbound,
				map[string]any{"type": "socks", "tag": "confighunter-egress", "server": "127.0.0.1", "server_port": 10808},
			},
			"route": map[string]any{"final": "confighunter-tested"},
		}
		encoded, err := json.Marshal(config)
		return runner.EngineSingBox, encoded, host, port, err
	}
	if _, ok := outbound["protocol"]; ok {
		if !validXrayOutbound(protocol, outbound) {
			return "", nil, "", 0, errors.New("pipeline: Xray outbound contains unsupported fields or shape")
		}
		settings, _ := outbound["settings"].(map[string]any)
		var server map[string]any
		if items, ok := settings["vnext"].([]any); ok && len(items) == 1 {
			server, _ = items[0].(map[string]any)
		} else if items, ok := settings["servers"].([]any); ok && len(items) == 1 {
			server, _ = items[0].(map[string]any)
		}
		if server == nil {
			return "", nil, "", 0, errors.New("pipeline: Xray outbound must contain exactly one server")
		}
		host, _ := server["address"].(string)
		port, ok := configPort(server["port"])
		if !ok || !validConfigHost(host) {
			return "", nil, "", 0, errors.New("pipeline: invalid Xray endpoint")
		}
		delete(outbound, "tag")
		outbound["tag"] = "confighunter-tested"
		outbound["proxySettings"] = map[string]any{"tag": "confighunter-egress"}
		config := map[string]any{
			"log":      map[string]any{"loglevel": "error"},
			"inbounds": []any{map[string]any{"tag": "confighunter-in", "listen": "127.0.0.1", "port": 2080, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}},
			"outbounds": []any{
				outbound,
				map[string]any{"tag": "confighunter-egress", "protocol": "socks", "settings": map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1", "port": 10808}}}},
			},
			"routing": map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []any{"confighunter-in"}, "outboundTag": "confighunter-tested"}}},
		}
		encoded, err := json.Marshal(config)
		return runner.EngineXray, encoded, host, port, err
	}
	return "", nil, "", 0, fmt.Errorf("pipeline: unsupported canonical protocol %q for isolated execution", protocol)
}

func validSingBoxOutbound(protocol string, fields map[string]any, kind string) bool {
	allowed := map[string]bool{
		"type": true, "server": true, "server_port": true, "uuid": true, "password": true, "method": true,
		"tag": true,
	}
	for key := range fields {
		if !allowed[key] {
			return false
		}
	}
	if strings.ToLower(kind) != protocol && !(protocol == "ss" && kind == "shadowsocks") &&
		!(protocol == "hy2" && kind == "hysteria2") {
		return false
	}
	switch protocol {
	case "vless", "vmess":
		return nonEmptyString(fields["uuid"]) && fields["password"] == nil && fields["method"] == nil
	case "ss":
		return nonEmptyString(fields["method"]) && nonEmptyString(fields["password"]) && fields["uuid"] == nil
	default:
		return false
	}
}

func validXrayOutbound(protocol string, fields map[string]any) bool {
	for key := range fields {
		if key != "protocol" && key != "settings" && key != "tag" {
			return false
		}
	}
	name, _ := fields["protocol"].(string)
	if name == "shadowsocks" {
		name = "ss"
	}
	if name != protocol || (protocol != "vless" && protocol != "vmess" && protocol != "ss") {
		return false
	}
	settings, ok := fields["settings"].(map[string]any)
	if !ok {
		return false
	}
	for key := range settings {
		if key != "vnext" && key != "servers" {
			return false
		}
	}
	if protocol == "vless" || protocol == "vmess" {
		if len(settings) != 1 {
			return false
		}
		items, ok := settings["vnext"].([]any)
		if !ok || len(items) != 1 {
			return false
		}
		server, ok := items[0].(map[string]any)
		if !ok {
			return false
		}
		for key := range server {
			if key != "address" && key != "port" && key != "users" {
				return false
			}
		}
		users, ok := server["users"].([]any)
		if !ok || len(users) != 1 {
			return false
		}
		user, ok := users[0].(map[string]any)
		if !ok {
			return false
		}
		for key := range user {
			if key != "id" && key != "alterId" && key != "security" && key != "level" {
				return false
			}
		}
		return nonEmptyString(user["id"])
	}
	if len(settings) != 1 {
		return false
	}
	items, ok := settings["servers"].([]any)
	if !ok || len(items) != 1 {
		return false
	}
	server, ok := items[0].(map[string]any)
	if !ok {
		return false
	}
	for key := range server {
		if key != "address" && key != "port" && key != "password" && key != "method" && key != "ota" && key != "level" {
			return false
		}
	}
	if !nonEmptyString(server["password"]) {
		return false
	}
	if protocol == "ss" && !nonEmptyString(server["method"]) {
		return false
	}
	return true
}

func nonEmptyString(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) != ""
}

func pinGeneratedEngineTarget(engine runner.Engine, raw []byte, host, ip string) ([]byte, error) {
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	outbounds, ok := config["outbounds"].([]any)
	if !ok || len(outbounds) < 2 {
		return nil, errors.New("pipeline: generated engine config is invalid")
	}
	tested, ok := outbounds[0].(map[string]any)
	if !ok {
		return nil, errors.New("pipeline: generated outbound is invalid")
	}
	if engine == runner.EngineSingBox {
		tested["server"] = ip
	} else {
		settings, _ := tested["settings"].(map[string]any)
		for _, key := range []string{"vnext", "servers"} {
			items, ok := settings[key].([]any)
			if !ok {
				continue
			}
			server, ok := items[0].(map[string]any)
			if !ok {
				continue
			}
			server["address"] = ip
		}
	}
	_ = host
	return json.Marshal(config)
}

// RecordIsolatedResult persists only bounded, non-secret benchmark metadata.
// Replacing the stage row makes retries idempotent.
func (s *IsolatedBenchmarkStore) RecordIsolatedResult(ctx context.Context, runID, configID string, result runner.Result, runErr error) error {
	if s == nil || s.db == nil || !validIsolatedUUID(runID) || !validIsolatedUUID(configID) {
		return errors.New("pipeline: invalid isolated benchmark result identity")
	}
	status, code := "success", ""
	if runErr != nil {
		status = "failed"
		code = result.ErrorCode
		if !validIsolatedErrorCode(code) {
			code = "sandbox_execution_failed"
		}
	}
	if result.Duration < 0 || result.Duration > runner.DefaultLimits().Timeout {
		return errors.New("pipeline: isolated benchmark duration is outside limits")
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("pipeline: begin isolated result: %w", err)
	}
	defer tx.Rollback(ctx)
	var currentStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM test_runs WHERE id=$1::uuid AND config_id=$2::uuid FOR UPDATE`, runID, configID).Scan(&currentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("pipeline: isolated test run does not match config")
	}
	if err != nil {
		return fmt.Errorf("pipeline: lock isolated test run: %w", err)
	}
	if currentStatus == "succeeded" || currentStatus == "failed" {
		return nil
	}
	if currentStatus != "queued" && currentStatus != "running" {
		return errors.New("pipeline: isolated test run is no longer active")
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET status='running',started_at=COALESCE(started_at,now()) WHERE id=$1::uuid`, runID)
	if err != nil {
		return fmt.Errorf("pipeline: start isolated test run: %w", err)
	}
	_, err = tx.Exec(ctx, `DELETE FROM test_results WHERE run_id=$1::uuid AND config_id=$2::uuid AND stage='isolated_proxy'`, runID, configID)
	if err != nil {
		return fmt.Errorf("pipeline: replace isolated result: %w", err)
	}
	var latency any
	if runErr == nil {
		latency = float64(result.Duration.Microseconds()) / 1000
	}
	_, err = tx.Exec(ctx, `INSERT INTO test_results(run_id,config_id,stage,status,latency_ms,error_code)
		VALUES($1::uuid,$2::uuid,'isolated_proxy',$3,$4,NULLIF($5,''))`, runID, configID, status, latency, code)
	if err != nil {
		return fmt.Errorf("pipeline: persist isolated result: %w", err)
	}
	runStatus := "succeeded"
	if runErr != nil {
		runStatus = "failed"
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET status=$2,finished_at=now(),error_code=NULLIF($3,'') WHERE id=$1::uuid`, runID, runStatus, code)
	if err != nil {
		return fmt.Errorf("pipeline: finish isolated test run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pipeline: commit isolated result: %w", err)
	}
	return nil
}

func validIsolatedErrorCode(code string) bool {
	if len(code) == 0 || len(code) > 64 {
		return false
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func validIsolatedUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	decoded, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	return err == nil && len(decoded) == 16
}
