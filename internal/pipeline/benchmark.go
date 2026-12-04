package pipeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
	"github.com/jackc/pgx/v5"
)

type benchmarkResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

type benchmarkDialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}

type TCPProbe struct {
	Resolver benchmarkResolver
	Dialer   benchmarkDialer
	Timeout  time.Duration
}

// Measure performs only a bounded TCP connect. It never executes a proxy protocol.
func (p TCPProbe) Measure(parent context.Context, host string, port int) (time.Duration, string) {
	if !validConfigHost(host) || port < 1 || port > 65535 {
		return 0, "endpoint_invalid"
	}
	timeout := p.Timeout
	if timeout <= 0 || timeout > 5*time.Second {
		timeout = 4 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var addresses []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{ip}
	} else {
		resolver := p.Resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		resolved, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(resolved) == 0 {
			return 0, "dns_failed"
		}
		addresses = resolved
	}
	for _, addr := range addresses {
		if !netpolicy.IsPublicAddr(addr) {
			return 0, "destination_rejected"
		}
	}
	dialer := p.Dialer
	if dialer == nil {
		dialer = &net.Dialer{Timeout: timeout}
	}
	started := time.Now()
	var lastErr error
	for _, addr := range addresses {
		target := net.JoinHostPort(addr.Unmap().String(), strconv.Itoa(port))
		conn, err := dialer.DialContext(ctx, "tcp", target)
		if err == nil {
			_ = conn.Close()
			return time.Since(started), ""
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if errors.Is(lastErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return 0, "tcp_timeout"
	}
	return 0, "tcp_connect_failed"
}

func (p *Processor) ProcessTCPBenchmark(ctx context.Context, testRunID, configID string) error {
	var ciphertext []byte
	var keyID string
	err := p.db.QueryRow(ctx, `
		SELECT encrypted_payload, encryption_key_id FROM config_versions
		WHERE config_id=$1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, configID).Scan(&ciphertext, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		if failErr := p.failBenchmarkRun(ctx, testRunID, configID, "config_version_missing"); failErr != nil {
			return fmt.Errorf("pipeline: mark missing-config benchmark failed: %w", failErr)
		}
		return permanentJobFailure("benchmark_config_not_found", errors.New("pipeline: config version not found"))
	}
	if err != nil {
		return fmt.Errorf("pipeline: load benchmark config: %w", err)
	}
	var profile string
	err = p.db.QueryRow(ctx, "SELECT profile FROM test_runs WHERE id=$1::uuid AND config_id=$2::uuid", testRunID, configID).Scan(&profile)
	if errors.Is(err, pgx.ErrNoRows) {
		return permanentJobFailure("benchmark_run_not_found", errors.New("pipeline: benchmark run not found"))
	}
	if err != nil {
		return fmt.Errorf("pipeline: load benchmark profile: %w", err)
	}
	attempts, interval, validProfile := benchmarkProfileSettings(profile)
	if !validProfile {
		if failErr := p.failBenchmarkRun(ctx, testRunID, configID, "benchmark_profile_invalid"); failErr != nil {
			return fmt.Errorf("pipeline: mark invalid-profile benchmark failed: %w", failErr)
		}
		return permanentJobFailure("benchmark_profile_invalid", errors.New("pipeline: unsupported benchmark profile"))
	}
	if _, err := p.db.Exec(ctx, "UPDATE test_runs SET status='running', started_at=COALESCE(started_at,now()) WHERE id=$1::uuid AND status='queued'", testRunID); err != nil {
		return fmt.Errorf("pipeline: start benchmark run: %w", err)
	}
	plain, err := p.envelope.OpenWithKeyID(keyID, ciphertext, []byte(configID))
	if err != nil {
		if failErr := p.failBenchmarkRun(ctx, testRunID, configID, "config_decrypt_failed"); failErr != nil {
			return fmt.Errorf("pipeline: mark decrypt-failed benchmark: %w", failErr)
		}
		return permanentJobFailure("benchmark_config_decrypt_failed", errors.New("pipeline: config payload could not be decrypted"))
	}
	host, port, err := extractBenchmarkEndpoint(plain)
	if err != nil {
		if failErr := p.failBenchmarkRun(ctx, testRunID, configID, "endpoint_invalid"); failErr != nil {
			return fmt.Errorf("pipeline: mark invalid-endpoint benchmark: %w", failErr)
		}
		return permanentJobFailure("benchmark_endpoint_invalid", err)
	}
	series := (TCPProbe{}).MeasureRepeated(ctx, host, port, attempts, interval)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	resultStatus := "success"
	if series.SuccessCount == 0 {
		resultStatus = "failed"
	} else if series.SuccessCount < series.SampleCount {
		resultStatus = "partial"
	}
	var latencyValue any
	if series.SuccessCount > 0 {
		latencyValue = float64(series.Latency.Microseconds()) / 1000
	}
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pipeline: begin benchmark result: %w", err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
		INSERT INTO test_results(run_id,config_id,stage,status,latency_ms,jitter_ms,sample_count,success_count,reliability_pct,error_code)
		VALUES($1::uuid,$2::uuid,'tcp_connect',$3,$4,$5,$6,$7,$8,NULLIF($9,''))`,
		testRunID, configID, resultStatus, latencyValue,
		float64(series.Jitter.Microseconds())/1000, series.SampleCount, series.SuccessCount, series.Reliability, series.ErrorCode)
	if err != nil {
		return fmt.Errorf("pipeline: persist benchmark result: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE test_runs SET status='succeeded',finished_at=now()
		WHERE id=$1::uuid AND status IN ('queued','running')`, testRunID)
	if err != nil {
		return fmt.Errorf("pipeline: complete benchmark run: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("pipeline: benchmark run is no longer active")
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pipeline: commit benchmark result: %w", err)
	}
	return nil
}

func (p *Processor) failBenchmarkRun(ctx context.Context, testRunID, configID, code string) error {
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pipeline: begin failed benchmark persistence: %w", err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO test_results(run_id,config_id,stage,status,error_code)
		SELECT $1::uuid,id,'tcp_connect','failed',$3 FROM configs WHERE id=$2::uuid`, testRunID, configID, code)
	if err != nil {
		return fmt.Errorf("pipeline: persist failed benchmark result: %w", err)
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET status='failed',started_at=COALESCE(started_at,now()),finished_at=now(),error_code=$2
		WHERE id=$1::uuid AND status IN ('queued','running')`, testRunID, code)
	if err != nil {
		return fmt.Errorf("pipeline: mark benchmark run failed: %w", err)
	}
	return tx.Commit(ctx)
}

func extractBenchmarkEndpoint(payload []byte) (string, int, error) {
	raw := strings.TrimSpace(string(payload))
	if strings.HasPrefix(strings.ToLower(raw), "vmess://") {
		decoded, ok := decodeBenchmarkBase64(strings.TrimPrefix(raw, "vmess://"))
		if !ok {
			return "", 0, errors.New("pipeline: invalid VMess endpoint")
		}
		var fields map[string]any
		if json.Unmarshal(decoded, &fields) != nil {
			return "", 0, errors.New("pipeline: invalid VMess endpoint")
		}
		host, _ := fields["add"].(string)
		port, valid := configPort(fields["port"])
		if !valid || !validConfigHost(host) {
			return "", 0, errors.New("pipeline: invalid VMess endpoint")
		}
		return host, port, nil
	}
	if strings.HasPrefix(raw, "{") {
		var fields map[string]any
		if err := json.Unmarshal(payload, &fields); err != nil {
			return "", 0, errors.New("pipeline: invalid JSON endpoint")
		}
		for _, pair := range [][2]string{{"server", "server_port"}, {"add", "port"}} {
			if host, ok := fields[pair[0]].(string); ok {
				if port, valid := configPort(fields[pair[1]]); valid && validConfigHost(host) {
					return host, port, nil
				}
			}
		}
		if settings, ok := fields["settings"].(map[string]any); ok {
			for _, key := range []string{"vnext", "servers"} {
				items, _ := settings[key].([]any)
				if len(items) == 0 {
					continue
				}
				endpoint, _ := items[0].(map[string]any)
				host, _ := endpoint["address"].(string)
				port, valid := configPort(endpoint["port"])
				if valid && validConfigHost(host) {
					return host, port, nil
				}
			}
		}
		return "", 0, errors.New("pipeline: JSON endpoint is unsupported")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Port() == "" {
		return "", 0, errors.New("pipeline: URI endpoint is invalid")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || !validConfigHost(u.Hostname()) {
		return "", 0, errors.New("pipeline: URI endpoint is invalid")
	}
	return u.Hostname(), port, nil
}

func decodeBenchmarkBase64(value string) ([]byte, bool) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxConfigLine {
		return nil, false
	}
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
	} {
		decoded, err := encoding.DecodeString(value)
		if err == nil && len(decoded) > 0 && len(decoded) <= maxConfigLine {
			return decoded, true
		}
	}
	return nil, false
}

// ExtractBenchmarkEndpoint returns only the validated host and port needed for a bounded TCP probe.
// Callers must still resolve the host, reject non-public addresses, and pin the dial to a validated IP.
func ExtractBenchmarkEndpoint(payload []byte) (string, int, error) {
	return extractBenchmarkEndpoint(payload)
}
