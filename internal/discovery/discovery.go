package discovery

import (
	"fmt"
	"net"
	"net/netip"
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

// Special-purpose ranges are denied conservatively, including ranges with narrow exceptions.
var nonPublicPrefixes = mustParsePrefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
	"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
	"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
	"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23",
	"2001:db8::/32", "2002::/16", "fc00::/7", "fe80::/10", "ff00::/8",
)

var ipv6GlobalUnicast = netip.MustParsePrefix("2000::/3")

func mustParsePrefixes(values ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefixes = append(prefixes, netip.MustParsePrefix(value))
	}
	return prefixes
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
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	if addr.Is4() {
		for _, prefix := range nonPublicPrefixes {
			if prefix.Addr().Is4() && prefix.Contains(addr) {
				return false
			}
		}
		return true
	}
	if !ipv6GlobalUnicast.Contains(addr) {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Addr().Is6() && prefix.Contains(addr) {
			return false
		}
	}
	return true
}
