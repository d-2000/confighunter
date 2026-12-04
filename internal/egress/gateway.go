// Package egress implements the narrowly-scoped TCP egress gateway used by
// isolated benchmark runners. It is not a general-purpose forward proxy.
package egress

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

var (
	ErrInvalidGrant = errors.New("egress: invalid grant")
	ErrGrantLimit   = errors.New("egress: grant limit reached")
)

const (
	maxGrantTTL          = 2 * time.Minute
	maxGrantDuration     = 90 * time.Second
	maxGrantConnections  = 16
	maxGrantBytes        = int64(64 << 20)
	maxRegistryGrantSize = 4096
	tokenBytes           = 32
)

type Grant struct {
	TargetIP       netip.Addr
	TargetPort     uint16
	ExpiresAt      time.Time
	MaxDuration    time.Duration
	MaxConnections int
	MaxBytes       int64
}

type grantEntry struct {
	grant     Grant
	active    int
	remaining atomic.Int64
	revoked   chan struct{}
}

type Registry struct {
	mu     sync.Mutex
	grants map[[32]byte]*grantEntry
}

func NewRegistry() *Registry {
	return &Registry{grants: make(map[[32]byte]*grantEntry)}
}

func (r *Registry) pruneExpiredLocked(now time.Time) {
	for digest, entry := range r.grants {
		if !now.Before(entry.grant.ExpiresAt) {
			delete(r.grants, digest)
		}
	}
}

// Issue creates a high-entropy bearer token. Only its SHA-256 digest is retained.
func (r *Registry) Issue(grant Grant) (string, error) {
	if r == nil || !netpolicy.IsPublicAddr(grant.TargetIP) || grant.TargetPort == 0 ||
		grant.MaxDuration <= 0 || grant.MaxDuration > maxGrantDuration ||
		grant.MaxConnections <= 0 || grant.MaxConnections > maxGrantConnections ||
		grant.MaxBytes <= 0 || grant.MaxBytes > maxGrantBytes {
		return "", ErrInvalidGrant
	}
	grant.TargetIP = grant.TargetIP.Unmap()

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("egress: generate grant token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(token))
	entry := &grantEntry{grant: grant, revoked: make(chan struct{})}
	entry.remaining.Store(grant.MaxBytes)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.grants == nil {
		return "", ErrInvalidGrant
	}
	now := time.Now()
	r.pruneExpiredLocked(now)
	if grant.ExpiresAt.IsZero() || !grant.ExpiresAt.After(now) ||
		grant.ExpiresAt.After(now.Add(maxGrantTTL)) {
		return "", ErrInvalidGrant
	}
	if len(r.grants) >= maxRegistryGrantSize {
		return "", ErrGrantLimit
	}
	r.grants[digest] = entry
	return token, nil
}

func (r *Registry) Revoke(token string) {
	if r == nil || token == "" {
		return
	}
	digest := sha256.Sum256([]byte(token))
	r.mu.Lock()
	if entry := r.grants[digest]; entry != nil {
		delete(r.grants, digest)
		close(entry.revoked)
	}
	r.mu.Unlock()
}

type lease struct {
	registry *Registry
	digest   [32]byte
	entry    *grantEntry
}

func (r *Registry) acquire(token string, target netip.Addr, port uint16) (*lease, error) {
	if r == nil || token == "" {
		return nil, ErrInvalidGrant
	}
	digest := sha256.Sum256([]byte(token))
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.grants[digest]
	if entry == nil {
		return nil, ErrInvalidGrant
	}
	if !time.Now().Before(entry.grant.ExpiresAt) {
		delete(r.grants, digest)
		return nil, ErrInvalidGrant
	}
	if entry.grant.TargetIP != target || entry.grant.TargetPort != port {
		return nil, ErrInvalidGrant
	}
	if entry.active >= entry.grant.MaxConnections || entry.remaining.Load() <= 0 {
		return nil, ErrGrantLimit
	}
	entry.active++
	return &lease{registry: r, digest: digest, entry: entry}, nil
}

func (l *lease) release() {
	if l == nil || l.registry == nil || l.entry == nil {
		return
	}
	l.registry.mu.Lock()
	if l.entry.active > 0 {
		l.entry.active--
	}
	if !time.Now().Before(l.entry.grant.ExpiresAt) {
		delete(l.registry.grants, l.digest)
	}
	l.registry.mu.Unlock()
}

type ContextDialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}

type Gateway struct {
	Registry *Registry
	Dialer   ContextDialer

	mu     sync.Mutex
	active map[*activeTunnel]struct{}
	closed bool
}

type activeTunnel struct {
	client   net.Conn
	upstream net.Conn
}

func (g *Gateway) register(tunnel *activeTunnel) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		_ = tunnel.client.Close()
		_ = tunnel.upstream.Close()
		return false
	}
	if g.active == nil {
		g.active = make(map[*activeTunnel]struct{})
	}
	g.active[tunnel] = struct{}{}
	return true
}

func (g *Gateway) unregister(tunnel *activeTunnel) {
	g.mu.Lock()
	delete(g.active, tunnel)
	g.mu.Unlock()
}

// Close terminates all hijacked CONNECT tunnels and prevents new ones from
// being registered. Call it after shutting down the HTTP listeners.
func (g *Gateway) Close() {
	g.mu.Lock()
	g.closed = true
	tunnels := make([]*activeTunnel, 0, len(g.active))
	for tunnel := range g.active {
		tunnels = append(tunnels, tunnel)
	}
	g.active = nil
	g.mu.Unlock()

	for _, tunnel := range tunnels {
		_ = tunnel.client.Close()
		_ = tunnel.upstream.Close()
	}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
		return
	}
	if g == nil || g.Registry == nil {
		http.Error(w, "gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	targetIP, targetPort, err := parseTarget(r.Host)
	if err != nil {
		http.Error(w, "invalid target", http.StatusForbidden)
		return
	}
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	grant, err := g.Registry.acquire(token, targetIP, targetPort)
	if err != nil {
		http.Error(w, "grant rejected", http.StatusForbidden)
		return
	}
	defer grant.release()

	dialer := g.Dialer
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 15 * time.Second}
	}
	dialCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	upstream, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(targetIP.String(), strconv.Itoa(int(targetPort))))
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer upstream.Close()

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "CONNECT unsupported", http.StatusInternalServerError)
		return
	}
	client, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	tunnel := &activeTunnel{client: client, upstream: upstream}
	if !g.register(tunnel) {
		return
	}
	defer g.unregister(tunnel)
	if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}

	deadline := time.Now().Add(grant.entry.grant.MaxDuration)
	if grant.entry.grant.ExpiresAt.Before(deadline) {
		deadline = grant.entry.grant.ExpiresAt
	}
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	relay(rw.Reader, client, upstream, grant.entry, grant.entry.revoked)
}

func parseTarget(hostport string) (netip.Addr, uint16, error) {
	host, portText, err := net.SplitHostPort(hostport)
	if err != nil {
		return netip.Addr{}, 0, ErrInvalidGrant
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || !netpolicy.IsPublicAddr(ip) {
		return netip.Addr{}, 0, ErrInvalidGrant
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return netip.Addr{}, 0, ErrInvalidGrant
	}
	return ip.Unmap(), uint16(port), nil
}

func bearerToken(value string) (string, bool) {
	const prefix = "Bearer "
	token, ok := strings.CutPrefix(value, prefix)
	return token, ok && token != ""
}

type budgetWriter struct {
	conn  net.Conn
	entry *grantEntry
}

func (w budgetWriter) Write(p []byte) (int, error) {
	for {
		remaining := w.entry.remaining.Load()
		if remaining <= 0 {
			return 0, ErrGrantLimit
		}
		n := int64(len(p))
		if n > remaining {
			n = remaining
		}
		if !w.entry.remaining.CompareAndSwap(remaining, remaining-n) {
			continue
		}
		written, err := w.conn.Write(p[:int(n)])
		if written < int(n) {
			w.entry.remaining.Add(n - int64(written))
		}
		if err != nil {
			return written, err
		}
		if written < len(p) {
			return written, ErrGrantLimit
		}
		return written, nil
	}
}

func relay(clientReader *bufio.Reader, client, upstream net.Conn, entry *grantEntry, revoked <-chan struct{}) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(budgetWriter{conn: upstream, entry: entry}, clientReader)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(budgetWriter{conn: client, entry: entry}, upstream)
		done <- struct{}{}
	}()
	select {
	case <-done:
	case <-revoked:
	}
	_ = client.Close()
	_ = upstream.Close()
	<-done
}
