package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidRunnerClient = errors.New("runner: invalid control client")
	ErrRunnerRejected      = errors.New("runner: isolated execution request rejected")
	ErrInvalidRunnerReply  = errors.New("runner: invalid execution response")
)

const (
	maxRunnerResponseBytes = 4 << 10
	runnerHTTPTimeout      = 25 * time.Second
)

type runnerRequest struct {
	Engine      Engine           `json:"engine"`
	ConfigJSON  json.RawMessage  `json:"config_json"`
	TargetIP    string           `json:"target_ip"`
	TargetPort  uint16           `json:"target_port"`
	Limits      runnerWireLimits `json:"limits"`
}

type runnerWireLimits struct {
	TimeoutMS    int64 `json:"timeout_ms"`
	MemoryBytes  int64 `json:"memory_bytes"`
	CPUPercent   int   `json:"cpu_percent"`
	MaxProcesses int   `json:"max_processes"`
}

type runnerResponse struct {
	DurationMS int64  `json:"duration_ms"`
	ExitCode   int    `json:"exit_code"`
	ErrorCode  string `json:"error_code"`
}

// Client implements GrantExecutor. The bearer grant is sent only in the
// Authorization header over a private, IP-literal control endpoint. It is
// never serialized into the request body or returned in errors.
type Client struct {
	endpoint string
	http     *http.Client
}

func NewClient(endpoint string, httpClient *http.Client) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u == nil || u.Scheme != "http" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, ErrInvalidRunnerClient
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" {
		return nil, ErrInvalidRunnerClient
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || ip.Zone() != "" ||
		(!ip.IsLoopback() && !ip.IsPrivate()) ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return nil, ErrInvalidRunnerClient
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, ErrInvalidRunnerClient
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: runnerHTTPTimeout}
	}
	safeHTTPClient := *httpClient
	safeHTTPClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		endpoint: "http://" + net.JoinHostPort(ip.String(), portText),
		http:     &safeHTTPClient,
	}, nil
}

// ExecuteWithGrant sends a validated plan and its short-lived bearer token to
// the isolated runner. Callers must not log or persist the token.
func (c *Client) ExecuteWithGrant(ctx context.Context, plan Plan, token string) (Result, error) {
	if c == nil || c.http == nil {
		return Result{ErrorCode: "runner_unavailable"}, ErrInvalidRunnerClient
	}
	if err := plan.Validate(); err != nil {
		return Result{ErrorCode: "invalid_execution_plan"}, ErrInvalidPlan
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return Result{ErrorCode: "grant_invalid"}, ErrInvalidRunnerClient
	}
	clear(decoded)

	body, err := json.Marshal(runnerRequest{
		Engine: plan.Engine, ConfigJSON: append(json.RawMessage(nil), plan.ConfigJSON...),
		TargetIP: plan.TargetIP.Unmap().String(), TargetPort: plan.TargetPort,
		Limits: runnerWireLimits{
			TimeoutMS: plan.Limits.Timeout.Milliseconds(), MemoryBytes: plan.Limits.MemoryBytes,
			CPUPercent: plan.Limits.CPUPercent, MaxProcesses: plan.Limits.MaxProcesses,
		},
	})
	if err != nil || len(body) > maxConfigBytes+(4<<10) {
		return Result{ErrorCode: "runner_request_invalid"}, ErrInvalidPlan
	}
	defer clear(body)

	requestCtx, cancel := context.WithTimeout(ctx, plan.Limits.Timeout+5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, c.endpoint+"/v1/run", bytes.NewReader(body))
	if err != nil {
		return Result{ErrorCode: "runner_unavailable"}, ErrInvalidRunnerClient
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.http.Do(req)
	if err != nil {
		return Result{ErrorCode: "runner_unavailable"}, errors.New("runner: isolated control request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxRunnerResponseBytes))
		return Result{ErrorCode: "runner_rejected"}, ErrRunnerRejected
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRunnerResponseBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxRunnerResponseBytes {
		return Result{ErrorCode: "runner_response_invalid"}, ErrInvalidRunnerReply
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var out runnerResponse
	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF ||
		out.DurationMS < 0 || out.DurationMS > plan.Limits.Timeout.Milliseconds() ||
		len(out.ErrorCode) > 64 || !validRunnerErrorCode(out.ErrorCode) {
		return Result{ErrorCode: "runner_response_invalid"}, ErrInvalidRunnerReply
	}
	return Result{
		Duration: time.Duration(out.DurationMS) * time.Millisecond,
		ExitCode: out.ExitCode, ErrorCode: out.ErrorCode,
	}, nil
}

func validRunnerErrorCode(value string) bool {
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}
