package netpolicy

import (
	"net/netip"
	"testing"
)

func TestIsPublicAddr(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want bool
	}{
		{"public IPv4", "1.1.1.1", true},
		{"public IPv6", "2606:4700:4700::1111", true},
		{"private", "192.168.1.1", false},
		{"loopback", "127.0.0.1", false},
		{"metadata", "169.254.169.254", false},
		{"CGNAT", "100.64.0.1", false},
		{"documentation IPv4", "203.0.113.1", false},
		{"benchmark", "198.19.0.1", false},
		{"NAT64", "64:ff9b::c0a8:101", false},
		{"mapped private", "::ffff:192.168.1.1", false},
		{"mapped public", "::ffff:1.1.1.1", true},
		{"IPv6 documentation", "2001:db8::1", false},
		{"IPv6 documentation 3fff", "3fff::1", false},
		{"IPv6 transition", "2002::1", false},
		{"IPv6 unique local", "fd00::1", false},
		{"IPv6 zone", "fe80::1%eth0", false},
		{"unspecified", "0.0.0.0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPublicAddr(netip.MustParseAddr(tt.ip)); got != tt.want {
				t.Fatalf("IsPublicAddr(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
}
