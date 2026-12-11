package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/d-2000/confighunter/internal/auth"
)

type sessionAuthenticator interface {
	Authenticate(context.Context, string) (auth.Session, error)
}

type adminSessionKey struct{}

type AdminMiddleware struct {
	Service            sessionAuthenticator
	SecureOrigin       bool
	TrustedHTTPPeers   []net.IPNet
}

func (m AdminMiddleware) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if m.Service == nil {
			writeAuthError(w, http.StatusServiceUnavailable, "authentication is unavailable")
			return
		}
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			writeAuthError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		session, err := m.Service.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			if errors.Is(err, auth.ErrUnauthenticated) {
				writeAuthError(w, http.StatusUnauthorized, "authentication required")
			} else {
				writeAuthError(w, http.StatusInternalServerError, "session validation failed")
			}
			return
		}
		if requiresCSRF(r.Method) {
			if !requestOriginAllowed(r, m.SecureOrigin, m.TrustedHTTPPeers) {
				writeAuthError(w, http.StatusForbidden, "cross-origin request rejected")
				return
			}
			fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if fetchSite == "cross-site" || fetchSite == "cross-origin" {
				writeAuthError(w, http.StatusForbidden, "cross-origin request rejected")
				return
			}
			headerToken := r.Header.Get("X-CSRF-Token")
			csrfCookie, cookieErr := r.Cookie(csrfCookieName)
			if cookieErr != nil || !auth.VerifyCSRF(session, headerToken) ||
				subtle.ConstantTimeCompare([]byte(headerToken), []byte(csrfCookie.Value)) != 1 {
				writeAuthError(w, http.StatusForbidden, "CSRF validation failed")
				return
			}
		}
		ctx := context.WithValue(r.Context(), adminSessionKey{}, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func AdminSessionFromContext(ctx context.Context) (auth.Session, bool) {
	session, ok := ctx.Value(adminSessionKey{}).(auth.Session)
	return session, ok
}

func requiresCSRF(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

// requestOriginAllowed accepts HTTPS origins in production. The only HTTP
// exception is a same-origin request whose browser-facing host is loopback
// and whose TCP peer is loopback or an explicitly trusted single host. The
// latter supports rootless Docker port forwarding for an SSH local tunnel.
func requestOriginAllowed(r *http.Request, requireHTTPS bool, trustedPeers []net.IPNet) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Host == "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	if !strings.EqualFold(parsed.Host, r.Host) {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	if parsed.Scheme != "http" {
		return false
	}
	if !requireHTTPS {
		return true
	}
	return isLoopbackHTTPRequest(r, parsed, trustedPeers)
}

func isLoopbackHTTPRequest(r *http.Request, origin *url.URL, trustedPeers []net.IPNet) bool {
	hostIP := net.ParseIP(origin.Hostname())
	if hostIP == nil || !hostIP.IsLoopback() {
		return false
	}
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	peerIP := net.ParseIP(strings.Trim(peer, "[]"))
	if peerIP == nil {
		return false
	}
	if peerIP.IsLoopback() {
		return true
	}
	for i := range trustedPeers {
		if trustedPeers[i].Contains(peerIP) {
			return true
		}
	}
	return false
}
