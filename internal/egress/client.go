package egress

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

var (
	ErrInvalidClient       = errors.New("egress: invalid control client")
	ErrInvalidGrantRequest = errors.New("egress: invalid grant request")
	ErrGrantRejected       = errors.New("egress: grant request rejected")
	ErrInvalidGrantReply   = errors.New("egress: invalid grant response")
)

const maxGrantResponseBytes = 4 << 10

type GrantRequest struct {
	TargetIP       netip.Addr
	TargetPort     uint16
	TTL            time.Duration
	MaxDuration    time.Duration
	MaxConnections int
	MaxBytes       int64
}

type GrantToken struct {
	Token     string
	ExpiresAt time.Time
}

type Client struct {
	endpoint string
	key      []byte
	http     *http.Client
	now      func() time.Time
}

func NewClient(endpoint string, key []byte, httpClient *http.Client) (*Client, error) {
	if len(key) < 32 {
		return nil, ErrInvalidClient
	}

	u, err := url.Parse(endpoint)
	if err != nil || u == nil || u.Host == "" ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return nil, ErrInvalidClient
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	// Signed grant requests must never follow redirects: the signature is not
	// bound to a host, so forwarding it could disclose the HMAC credentials.
	safeHTTPClient := *httpClient
	safeHTTPClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &Client{
		endpoint: strings.TrimRight(endpoint, "/"),
		key:      append([]byte(nil), key...),
		http:     &safeHTTPClient,
		now:      time.Now,
	}, nil
}

// IssueGrant sends a bounded, timestamped, nonce-protected HMAC request.
// Callers must never log, persist, or expose the returned bearer token.
func (c *Client) IssueGrant(ctx context.Context, g GrantRequest) (GrantToken, error) {
	if c == nil || c.http == nil || len(c.key) < 32 {
		return GrantToken{}, ErrInvalidClient
	}

	if !netpolicy.IsPublicAddr(g.TargetIP) ||
		g.TargetPort == 0 ||
		g.TTL <= 0 || g.TTL > maxGrantTTL ||
		g.MaxDuration <= 0 || g.MaxDuration > maxGrantDuration ||
		g.MaxConnections <= 0 || g.MaxConnections > maxGrantConnections ||
		g.MaxBytes <= 0 || g.MaxBytes > maxGrantBytes {
		return GrantToken{}, ErrInvalidGrantRequest
	}

	in := grantRequest{
		TargetIP:           g.TargetIP.Unmap().String(),
		TargetPort:         g.TargetPort,
		TTLSeconds:         int(g.TTL / time.Second),
		MaxDurationSeconds: int(g.MaxDuration / time.Second),
		MaxConnections:     g.MaxConnections,
		MaxBytes:           g.MaxBytes,
	}
	if in.TTLSeconds == 0 || in.MaxDurationSeconds == 0 {
		return GrantToken{}, ErrInvalidGrantRequest
	}

	body, err := json.Marshal(in)
	if err != nil {
		return GrantToken{}, ErrInvalidGrantRequest
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/v1/grants", bytes.NewReader(body))
	if err != nil {
		return GrantToken{}, ErrInvalidClient
	}
	req.Header.Set("Content-Type", "application/json")

	if err := SignRequest(req, body, c.key, c.now()); err != nil {
		return GrantToken{}, ErrInvalidClient
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return GrantToken{}, fmt.Errorf("egress: grant control request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxGrantResponseBytes))
		return GrantToken{}, ErrGrantRejected
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxGrantResponseBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxGrantResponseBytes {
		return GrantToken{}, ErrInvalidGrantReply
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var out grantResponse
	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF {
		return GrantToken{}, ErrInvalidGrantReply
	}

	token, err := base64.RawURLEncoding.DecodeString(out.Token)
	now := c.now()
	if err != nil || len(token) != tokenBytes ||
		!out.ExpiresAt.After(now) ||
		out.ExpiresAt.After(now.Add(maxGrantTTL+maxClockSkew)) {
		return GrantToken{}, ErrInvalidGrantReply
	}

	return GrantToken{Token: out.Token, ExpiresAt: out.ExpiresAt}, nil
}

 
// RevokeGrant invalidates a previously issued bearer token. The token is sent
// only in the authenticated request body and must never be logged or persisted.
func (c *Client) RevokeGrant(ctx context.Context, token string) error {
	if c == nil || c.http == nil || len(c.key) < 32 {
		return ErrInvalidClient
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != tokenBytes {
		return ErrInvalidGrantRequest
	}
	body, err := json.Marshal(revokeRequest{Token: token})
	if err != nil {
		return ErrInvalidGrantRequest
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/v1/grants/revoke", bytes.NewReader(body))
	if err != nil {
		return ErrInvalidClient
	}
	req.Header.Set("Content-Type", "application/json")
	if err := SignRequest(req, body, c.key, c.now()); err != nil {
		return ErrInvalidClient
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("egress: grant revocation request failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxGrantResponseBytes))
	if resp.StatusCode != http.StatusNoContent {
		return ErrGrantRejected
	}
	return nil
}
