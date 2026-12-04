package discovery

import (
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestNormalizeCandidate(t *testing.T) {
	got, err := NormalizeCandidate(Candidate{Type: SourceGitHub, URL: "  HTTPS://GitHub.COM/d-2000/confighunter/#readme  ", Name: "  ConfigHunter  "})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://github.com/d-2000/confighunter/" {
		t.Fatalf("canonical URL = %q", got.URL)
	}
	if got.Name != "ConfigHunter" {
		t.Fatalf("name = %q", got.Name)
	}
}

func TestNormalizeCandidateRejectsUnsafeURLs(t *testing.T) {
	cases := []string{
		"http://example.com/feed", "https://127.0.0.1/admin", "https://10.0.0.5/feed",
		"https://100.64.0.1/feed", "https://169.254.169.254/latest/meta-data/",
		"https://192.0.2.1/feed", "https://198.18.0.1/feed", "https://224.0.0.1/feed",
		"https://user:pass@example.com/feed", "https://example.com/feed?access_token=secret",
		"https://example.com/feed?api-key=secret", "https://example.com/feed?auth_token=secret",
		"https://example.com/feed?X-Amz-Signature=secret", "https://example.com:8443/feed",
		"https://[fe80::1%25eth0]/feed", "https://[::1]/feed", "https://[fc00::1]/feed",
		"https://[2001:db8::1]/feed", "https://[64:ff9b::c0a8:101]/feed",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			if _, err := NormalizeCandidate(Candidate{Type: SourceWeb, URL: raw}); err == nil {
				t.Fatalf("expected rejection for %q", raw)
			}
		})
	}
}

func TestNormalizeCandidateAcceptsAndPreservesPublicIPv6(t *testing.T) {
	got, err := NormalizeCandidate(Candidate{Type: SourceWeb, URL: "HTTPS://[2606:4700:4700::1111]:443/feed#top"})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://[2606:4700:4700::1111]/feed" {
		t.Fatalf("canonical URL = %q", got.URL)
	}
}

func TestNormalizeCandidateURLLengthAfterTrim(t *testing.T) {
	got, err := NormalizeCandidate(Candidate{Type: SourceWeb, URL: "  https://example.com/  "})
	if err != nil {
		t.Fatalf("valid trimmed URL rejected: %v", err)
	}
	if got.URL != "https://example.com" {
		t.Fatalf("canonical URL = %q", got.URL)
	}
	tooLong := "https://example.com/" + strings.Repeat("a", 2048)
	if _, err := NormalizeCandidate(Candidate{Type: SourceWeb, URL: tooLong}); err == nil {
		t.Fatal("expected overlong URL rejection")
	}
}

func TestIsPublicIPPolicy(t *testing.T) {
	tests := []struct {
		name, ip string
		want     bool
	}{
		{"public IPv4", "1.1.1.1", true}, {"public IPv4 Google", "8.8.8.8", true},
		{"private 10/8", "10.1.2.3", false}, {"private 172.16/12", "172.16.0.1", false},
		{"private 192.168/16", "192.168.1.1", false}, {"CGNAT", "100.64.0.1", false},
		{"loopback", "127.0.0.1", false}, {"link local metadata", "169.254.169.254", false},
		{"this network", "0.1.2.3", false}, {"documentation", "203.0.113.10", false},
		{"benchmarking", "198.19.0.1", false}, {"multicast", "239.1.2.3", false},
		{"reserved", "240.0.0.1", false}, {"public IPv6", "2606:4700:4700::1111", true},
		{"IPv6 unique local", "fd00::1", false}, {"IPv6 link local", "fe80::1", false},
		{"IPv6 documentation", "2001:db8::1", false}, {"IPv6 transition", "2002::1", false},
		{"IPv6 unspecified", "::", false}, {"IPv6 loopback", "::1", false},
		{"IPv4-mapped private IPv6", "::ffff:192.168.1.1", false},
		{"IPv4-mapped public IPv6", "::ffff:1.1.1.1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := netip.MustParseAddr(tt.ip)
			if got := isPublicAddr(addr); got != tt.want {
				t.Fatalf("isPublicAddr(%s) = %v, want %v", tt.ip, got, tt.want)
			}
			if parsed := net.ParseIP(tt.ip); parsed != nil {
				if got := isPublicIP(parsed); got != tt.want {
					t.Fatalf("isPublicIP(%s) = %v, want %v", tt.ip, got, tt.want)
				}
			}
		})
	}
}

func TestNormalizeCandidateRejectsUnknownType(t *testing.T) {
	if _, err := NormalizeCandidate(Candidate{Type: "unknown", URL: "https://example.com"}); err == nil {
		t.Fatal("expected unsupported source type error")
	}
}
