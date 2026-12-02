package discovery

import (
	"fmt"
	"net"
	"net/url"
	"strings"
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
	Query string
	Limit int
}

type Result struct {
	Candidates []Candidate
	Rejected   int
}

// NormalizeCandidate validates and canonicalizes a discovered source URL.
// Fetching must additionally validate every resolved address and redirect target.
func NormalizeCandidate(c Candidate) (Candidate, error) {
	switch c.Type {
	case SourceGitHub, SourceTelegram, SourceWeb, SourceManual:
	default:
		return Candidate{}, fmt.Errorf("unsupported source type %q", c.Type)
	}
	if len(c.URL) == 0 || len(c.URL) > 2048 {
		return Candidate{}, fmt.Errorf("source URL length is invalid")
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil {
		return Candidate{}, fmt.Errorf("parse source URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return Candidate{}, fmt.Errorf("source URL must use HTTPS")
	}
	if u.User != nil {
		return Candidate{}, fmt.Errorf("source URL must not contain user information")
	}
	if p := u.Port(); p != "" && p != "443" {
		return Candidate{}, fmt.Errorf("non-standard source ports are not allowed")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return Candidate{}, fmt.Errorf("non-public IP source is not allowed")
	}
	u.Host = host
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

func isPublicIP(ip net.IP) bool {
	return ip != nil && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
}
