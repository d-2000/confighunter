package discovery

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

type SourceType string

const (
	SourceGitHub   SourceType = "github"
	SourceTelegram SourceType = "telegram"
	SourceWeb      SourceType = "web"
	SourceManual   SourceType = "manual"
)

type Candidate struct {
	Type         SourceType
	URL          string
	Name         string
	Description  string
	DiscoveredBy string
}

type Provider interface {
	Type() SourceType
	Discover(ctx Context) ([]Candidate, error)
}

// Context contains bounded query options only; providers receive no database or shell access.
type Context struct {
	Query          string
	Limit          int
	RequestContext context.Context
}

type Result struct {
	Candidates []Candidate
	Rejected   int
	Duplicates int
}

// NormalizeCandidate validates and canonicalizes a discovered source URL.
// It only rejects unsafe literal addresses. Fetching must independently validate
// every DNS answer and every redirect target, then pin the approved address at dial time.
func NormalizeCandidate(c Candidate) (Candidate, error) {
	switch c.Type {
	case SourceGitHub, SourceTelegram, SourceWeb, SourceManual:
	default:
		return Candidate{}, fmt.Errorf("unsupported source type %q", c.Type)
	}
	c.URL = strings.TrimSpace(c.URL)
	if len(c.URL) == 0 || len(c.URL) > 2048 {
		return Candidate{}, fmt.Errorf("source URL length is invalid")
	}
	u, err := url.Parse(c.URL)
	if err != nil {
		return Candidate{}, fmt.Errorf("parse source URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return Candidate{}, fmt.Errorf("source URL must use HTTPS")
	}
	if u.User != nil {
		return Candidate{}, fmt.Errorf("source URL must not contain user information")
	}
	for key := range u.Query() {
		normalizedKey := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(key))
		switch normalizedKey {
		case "token", "accesstoken", "authtoken", "apikey", "key", "password", "passwd",
			"secret", "auth", "authorization", "clientsecret", "privatekey", "credential",
			"signature", "sig", "xamzcredential", "xamzsignature", "xamzsecuritytoken":
			return Candidate{}, fmt.Errorf("source URL must not contain credential query parameters")
		}
	}
	if p := u.Port(); p != "" && p != "443" {
		return Candidate{}, fmt.Errorf("non-standard source ports are not allowed")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return Candidate{}, fmt.Errorf("source URL host is invalid")
	}
	if strings.Contains(host, "%") {
		return Candidate{}, fmt.Errorf("IPv6 zone identifiers are not allowed")
	}
	if ip, err := netip.ParseAddr(host); err == nil && !isPublicAddr(ip) {
		return Candidate{}, fmt.Errorf("non-public IP source is not allowed")
	}
	if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Fragment = ""
	u.RawFragment = ""
	u.Scheme = "https"
	if u.Path == "/" {
		u.Path = ""
	}
	c.URL = u.String()
	c.Name = strings.TrimSpace(c.Name)
	c.Description = strings.TrimSpace(c.Description)
	c.DiscoveredBy = strings.TrimSpace(c.DiscoveredBy)
	return c, nil
}

// isPublicIP is retained as a net.IP adapter for callers and tests.
func isPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	return ok && isPublicAddr(addr)
}

func isPublicAddr(addr netip.Addr) bool {
	return netpolicy.IsPublicAddr(addr)
}
