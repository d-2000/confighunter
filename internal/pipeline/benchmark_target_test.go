package pipeline

import "testing"

func TestValidateBenchmarkTarget(t *testing.T) {
	tests := []struct {
		name string
		host string
		port int
		want bool
	}{
		{name: "domain", host: "node.example", port: 443, want: true},
		{name: "IPv4", host: "1.1.1.1", port: 443, want: true},
		{name: "IPv6", host: "2606:4700:4700::1111", port: 443, want: true},
		{name: "empty host", host: "", port: 443, want: false},
		{name: "invalid host", host: "node example", port: 443, want: false},
		{name: "zero port", host: "node.example", port: 0, want: false},
		{name: "large port", host: "node.example", port: 65536, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidateBenchmarkTarget(tt.host, tt.port); got != tt.want {
				t.Fatalf("ValidateBenchmarkTarget(%q, %d) = %v, want %v", tt.host, tt.port, got, tt.want)
			}
		})
	}
}
