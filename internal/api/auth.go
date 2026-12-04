package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/d-2000/confighunter/internal/auth"
)

const sessionCookieName = "confighunter_session"
const csrfCookieName = "confighunter_csrf"

type AuthHandler struct {
	Service      *auth.Service
	SecureCookie bool
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

type setupConfirmRequest struct {
	BootstrapToken string `json:"bootstrap_token"`
	Code           string `json:"code"`
}

type authError struct {
	Error string `json:"error"`
}

func (h AuthHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /auth/setup/confirm", h.confirmSetup)
	mux.HandleFunc("POST /auth/login", h.login)
	mux.HandleFunc("GET /auth/me", h.me)
	mux.HandleFunc("POST /auth/logout", h.logout)
}

func (h AuthHandler) confirmSetup(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "authentication is unavailable")
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input setupConfirmRequest
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	codes, err := h.Service.ConfirmSetup(r.Context(), input.BootstrapToken, input.Code)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidSetup) {
			writeAuthError(w, http.StatusUnauthorized, "invalid or expired setup credentials")
			return
		}
		writeAuthError(w, http.StatusInternalServerError, "setup could not be completed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "enabled",
		"recovery_codes": codes,
		"warning":        "Recovery codes are shown once. Store them securely.",
	})
}

func (h AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "authentication is unavailable")
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input loginRequest
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	result, err := h.Service.Login(r.Context(), input.Username, input.Password, input.Code, r.RemoteAddr)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeAuthError(w, http.StatusTooManyRequests, "login temporarily rate limited")
		case errors.Is(err, auth.ErrUnauthenticated):
			writeAuthError(w, http.StatusUnauthorized, "invalid username, password, or second factor")
		default:
			writeAuthError(w, http.StatusInternalServerError, "login could not be completed")
		}
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: result.SessionToken,
		Path: "/", Expires: result.ExpiresAt, MaxAge: int(time.Until(result.ExpiresAt).Seconds()),
		HttpOnly: true, Secure: h.SecureCookie, SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookieName, Value: result.CSRFToken, Path: "/", Expires: result.ExpiresAt,
		MaxAge: int(time.Until(result.ExpiresAt).Seconds()), Secure: h.SecureCookie,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"username":   result.Username,
		"csrf_token": result.CSRFToken,
		"expires_at": result.ExpiresAt,
	})
}

func (h AuthHandler) me(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      session.Username,
		"expires_at":    session.ExpiresAt,
	})
}

func (h AuthHandler) logout(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	if !auth.VerifyCSRF(session, r.Header.Get("X-CSRF-Token")) {
		writeAuthError(w, http.StatusForbidden, "CSRF validation failed")
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		if err := h.Service.Logout(r.Context(), cookie.Value); err != nil {
			writeAuthError(w, http.StatusInternalServerError, "logout could not be completed")
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: h.SecureCookie, SameSite: http.SameSiteStrictMode,
		Expires: time.Unix(1, 0),
	})
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookieName, Value: "", Path: "/", MaxAge: -1, Secure: h.SecureCookie,
		SameSite: http.SameSiteStrictMode, Expires: time.Unix(1, 0),
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (h AuthHandler) session(w http.ResponseWriter, r *http.Request) (auth.Session, bool) {
	if h.Service == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "authentication is unavailable")
		return auth.Session{}, false
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return auth.Session{}, false
	}
	session, err := h.Service.Authenticate(r.Context(), cookie.Value)
	if err != nil {
		if errors.Is(err, auth.ErrUnauthenticated) {
			writeAuthError(w, http.StatusUnauthorized, "authentication required")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "session validation failed")
		}
		return auth.Session{}, false
	}
	return session, true
}

func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeAuthError(w, http.StatusUnsupportedMediaType, "application/json is required")
		return false
	}
	// Reject cross-origin browser submissions. No CORS access is granted.
	if origin := r.Header.Get("Origin"); origin != "" {
		if !strings.EqualFold(originHost(origin), r.Host) {
			writeAuthError(w, http.StatusForbidden, "cross-origin request rejected")
			return false
		}
	}
	return true
}

func originHost(origin string) string {
	const schemeSep = "://"
	i := strings.Index(origin, schemeSep)
	if i < 0 {
		return ""
	}
	rest := origin[i+len(schemeSep):]
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func decodeAuthJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeAuthError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func writeAuthError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, authError{Error: message})
}
