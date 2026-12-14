package api

import (
	"net"
	"net/http"
	"strings"
)

// TrustedProxyClientIP trusts X-Forwarded-For only when the TCP peer matches
// an explicitly configured single-address proxy CIDR.
func TrustedProxyClientIP(peers []net.IPNet, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := remoteAddressIP(r.RemoteAddr)
		trusted := false
		for i := range peers {
			if peer != nil && peers[i].Contains(peer) {
				trusted = true
				break
			}
		}
		if trusted {
			forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
			if ip := net.ParseIP(forwarded); ip != nil {
				r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
			}
		}
		next.ServeHTTP(w, r)
	})
}

func remoteAddressIP(value string) net.IP {
	host, _, err := net.SplitHostPort(value)
	if err == nil {
		value = host
	}
	return net.ParseIP(strings.Trim(value, "[]"))
}
