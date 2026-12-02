package collector

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

const (
	dialTimeout       = 5 * time.Second
	clientTimeout     = 20 * time.Second
	maxRedirects      = 3
	maxFetchBytes     = 8 << 20
	defaultFetchBytes = 2 << 20
)

var (
	ErrUnsafeURL       = errors.New("collector: unsafe URL")
	ErrUnsafeDNS       = errors.New("collector: DNS answer violates destination policy")
	ErrResponseTooBig  = errors.New("collector: response exceeds size limit")
	ErrUnexpectedHTTP  = errors.New("collector: unexpected HTTP status")
	ErrNoUsableAddress = errors.New("collector: no usable address")
)

// Resolver must return all A and AAAA answers for network "ip".
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// ContextDialer is injectable so tests can prove which address is actually dialed.
type ContextDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

type SafeDialer struct {
	resolver Resolver
	dialer   ContextDialer
}

func NewSafeDialer(resolver Resolver) *SafeDialer {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	return &SafeDialer{resolver: resolver, dialer: dialer}
}

// DialContext resolves once per new connection, validates the complete answer
// set, and dials only one of those exact validated IPs. The URL hostname remains
// untouched in net/http, preserving HTTP Host, TLS SNI, and certificate checks.
func (d *SafeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("%w: unsupported network %q", ErrUnsafeURL, network)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid dial address", ErrUnsafeURL)
	}
	if port != "443" {
		return nil, fmt.Errorf("%w: only TCP port 443 is allowed", ErrUnsafeURL)
	}
	host, err = canonicalHost(host)
	if err != nil {
		return nil, err
	}

	lookupCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	var addrs []netip.Addr
	if literal, parseErr := netip.ParseAddr(host); parseErr == nil {
		addrs = []netip.Addr{literal}
	} else {
		addrs, err = d.resolver.LookupNetIP(lookupCtx, "ip", host+".")
		if err != nil {
			return nil, fmt.Errorf("collector: resolve destination: %w", err)
		}
	}
	if len(addrs) == 0 {
		return nil, ErrNoUsableAddress
	}

	// Fail closed if even one answer is unsafe; do not silently select only
	// the public member of a mixed A/AAAA response.
	for _, addr := range addrs {
		if !netpolicy.IsPublicAddr(addr) {
			return nil, fmt.Errorf("%w: %s", ErrUnsafeDNS, addr)
		}
	}

	var lastErr error
	for _, addr := range addrs {
		addr = addr.Unmap()
		if network == "tcp4" && !addr.Is4() || network == "tcp6" && !addr.Is6() {
			continue
		}
		target := net.JoinHostPort(addr.String(), port)
		conn, dialErr := d.dialer.DialContext(lookupCtx, network, target)
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
		if lookupCtx.Err() != nil {
			return nil, lookupCtx.Err()
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNoUsableAddress
}

func canonicalHost(host string) (string, error) {
	if host == "" || strings.ContainsAny(host, "%/\\") {
		return "", fmt.Errorf("%w: invalid host", ErrUnsafeURL)
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return "", fmt.Errorf("%w: empty host", ErrUnsafeURL)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !netpolicy.IsPublicAddr(addr) {
			return "", fmt.Errorf("%w: non-public IP literal", ErrUnsafeURL)
		}
		return addr.Unmap().String(), nil
	}
	// Reject alternate numeric IPv4 spellings (for example 2130706433 or
	// 0177.0.0.1) rather than passing them to platform-specific resolvers.
	if strings.Trim(host, "0123456789.") == "" {
		return "", fmt.Errorf("%w: non-canonical numeric host", ErrUnsafeURL)
	}
	if len(host) > 253 || strings.Contains(host, ":") {
		return "", fmt.Errorf("%w: invalid DNS name", ErrUnsafeURL)
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%w: fully qualified DNS name required", ErrUnsafeURL)
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("%w: invalid DNS label", ErrUnsafeURL)
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return "", fmt.Errorf("%w: DNS name must be ASCII/IDNA", ErrUnsafeURL)
			}
		}
	}
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" {
		return "", fmt.Errorf("%w: numeric top-level label", ErrUnsafeURL)
	}
	switch host {
	case "localhost", "localhost.localdomain":
		return "", fmt.Errorf("%w: local hostname", ErrUnsafeURL)
	}
	if strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".test") ||
		strings.HasSuffix(host, ".invalid") || strings.HasSuffix(host, ".example") {
		return "", fmt.Errorf("%w: special-use hostname", ErrUnsafeURL)
	}
	return host, nil
}

func validateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return nil, fmt.Errorf("%w: malformed URL", ErrUnsafeURL)
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil {
		return nil, fmt.Errorf("%w: HTTPS URL without userinfo required", ErrUnsafeURL)
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, fmt.Errorf("%w: empty port", ErrUnsafeURL)
	}
	port := u.Port()
	if port != "" && port != "443" {
		return nil, fmt.Errorf("%w: only port 443 is allowed", ErrUnsafeURL)
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Scheme = "https"
	return u, nil
}

// newSafeHTTPClient builds an HTTPS-only client with no environment proxy.
func newSafeHTTPClient(resolver Resolver, dialer ContextDialer) *http.Client {
	safeDialer := &SafeDialer{resolver: resolver, dialer: dialer}
	if resolver == nil {
		safeDialer.resolver = net.DefaultResolver
	}
	if dialer == nil {
		safeDialer.dialer = &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            safeDialer.DialContext,
		ForceAttemptHTTP2:      true,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		IdleConnTimeout:        30 * time.Second,
		MaxIdleConns:           16,
		MaxIdleConnsPerHost:    2,
		MaxConnsPerHost:        4,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
	client := &http.Client{Transport: transport, Timeout: clientTimeout}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("%w: redirect limit exceeded", ErrUnsafeURL)
		}
		checked, err := validateURL(req.URL.String())
		if err != nil {
			return err
		}
		*req.URL = *checked
		return nil
	}
	return client
}

type FetchResult struct {
	StatusCode      int
	ContentType     string
	ContentEncoding string
	Body            []byte
}

// Fetcher owns a guarded client so callers cannot accidentally pass an
// unguarded http.Client to the source-fetching path.
type Fetcher struct {
	client *http.Client
}

func NewFetcher(resolver Resolver) *Fetcher {
	return &Fetcher{client: newSafeHTTPClient(resolver, nil)}
}

// Fetch performs a bounded GET. It accepts no source-controlled headers,
// cookies, proxy settings, or non-HTTPS destinations.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, maxBytes int64) (FetchResult, error) {
	if f == nil || f.client == nil {
		return FetchResult{}, errors.New("collector: nil fetcher")
	}
	u, err := validateURL(rawURL)
	if err != nil {
		return FetchResult{}, err
	}
	if maxBytes <= 0 {
		maxBytes = defaultFetchBytes
	}
	if maxBytes > maxFetchBytes {
		maxBytes = maxFetchBytes
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return FetchResult{}, fmt.Errorf("collector: create request: %w", err)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "ConfigHunter/1.0 (+https://github.com/d-2000/confighunter)")
	resp, err := f.client.Do(req)
	if err != nil {
		return FetchResult{}, fmt.Errorf("collector: fetch source: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FetchResult{StatusCode: resp.StatusCode}, fmt.Errorf("%w: %d", ErrUnexpectedHTTP, resp.StatusCode)
	}
	body, err := readLimitedBody(resp.Body, maxBytes)
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{StatusCode: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), ContentEncoding: resp.Header.Get("Content-Encoding"), Body: body}, nil
}

func readLimitedBody(body io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("collector: read response: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrResponseTooBig
	}
	return data, nil
}
