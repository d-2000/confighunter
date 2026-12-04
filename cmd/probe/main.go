package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
)

type agent struct {
	base, token   string
	client        *http.Client
	poll, connect time.Duration
}
type claimResponse struct {
	Job *struct {
		ID           string `json:"id"`
		Lease        string `json:"lease_token"`
		Host         string `json:"host"`
		Port         int    `json:"port"`
		LeaseSeconds int    `json:"lease_seconds"`
	} `json:"job"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PROBE_API_BASE_URL")), "/")
	tokenPath := os.Getenv("PROBE_TOKEN_FILE")
	if base == "" || tokenPath == "" {
		return errors.New("PROBE_API_BASE_URL and PROBE_TOKEN_FILE are required")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback()))) {
		return errors.New("probe API must use a clean HTTPS base URL except loopback development")
	}
	info, err := os.Lstat(tokenPath)
	if err != nil {
		return fmt.Errorf("stat probe token file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return errors.New("probe token file must be regular and have permissions no broader than 0600")
	}
	tokenBytes, err := os.ReadFile(filepath.Clean(tokenPath))
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(tokenBytes))
	clear(tokenBytes)
	if !strings.HasPrefix(token, "chp_") || len(token) < 40 || len(token) > 128 {
		return errors.New("probe token file contains an invalid credential")
	}
	poll := durationEnv("PROBE_POLL_INTERVAL", 5*time.Second, time.Second, time.Minute)
	timeout := durationEnv("PROBE_HTTP_TIMEOUT", 10*time.Second, time.Second, time.Minute)
	connect := durationEnv("PROBE_CONNECT_TIMEOUT", 4*time.Second, time.Second, 5*time.Second)
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	a := &agent{base: base, token: token, poll: poll, connect: connect, client: &http.Client{
		Transport: tr, Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(a.poll)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if err := a.post(ctx, "/probe/v1/heartbeat", nil, ""); err != nil {
			log.Printf("probe heartbeat failed: %v", err)
		}
		if err := a.claimAndRun(ctx); err != nil {
			log.Printf("probe task failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
func durationEnv(key string, def, min, max time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, e := time.ParseDuration(v)
	if e != nil || d < min || d > max {
		return def
	}
	return d
}
func (a *agent) request(ctx context.Context, method, path string, body []byte, lease string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if lease != "" {
		req.Header.Set("X-Probe-Lease", lease)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("API returned HTTP %d", resp.StatusCode)
	}
	return data, resp.StatusCode, nil
}
func (a *agent) post(ctx context.Context, path string, body []byte, lease string) error {
	_, _, err := a.request(ctx, "POST", path, body, lease)
	return err
}
func (a *agent) claimAndRun(ctx context.Context) error {
	data, _, err := a.request(ctx, "GET", "/probe/v1/jobs/claim", nil, "")
	if err != nil {
		return err
	}
	var response claimResponse
	if err = json.Unmarshal(data, &response); err != nil {
		return errors.New("invalid claim response")
	}
	if response.Job == nil {
		return nil
	}
	j := response.Job
	if j.ID == "" || j.Lease == "" || j.Port < 1 || j.Port > 65535 || j.Host == "" || j.LeaseSeconds < 1 || j.LeaseSeconds > 120 {
		return errors.New("claim omitted a bounded TCP endpoint or lease")
	}
	probeCtx, cancel := context.WithTimeout(ctx, a.connect)
	defer cancel()
	latency, code := (pipeline.TCPProbe{Timeout: a.connect}).Measure(probeCtx, j.Host, j.Port)
	result := map[string]any{"status": "success", "latency_ms": float64(latency.Microseconds()) / 1000}
	if code != "" {
		result = map[string]any{"status": "failed", "error_code": code}
	}
	payload, _ := json.Marshal(result)
	return a.post(ctx, "/probe/v1/jobs/"+url.PathEscape(j.ID)+"/result", payload, j.Lease)
}
