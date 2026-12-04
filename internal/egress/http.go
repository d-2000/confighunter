package egress

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

const (
	maxGrantRequestBytes = 4 << 10
	maxClockSkew         = 30 * time.Second
	defaultNonceCapacity = 4096
)

var (
	ErrInvalidAuthenticator = errors.New("egress: invalid request authenticator")
	ErrReplay               = errors.New("egress: request replay rejected")
	ErrNonceCapacity        = errors.New("egress: nonce capacity reached")
)

type Authenticator struct {
	key      []byte
	window   time.Duration
	capacity int
	mu       sync.Mutex
	nonces   map[string]time.Time
}

func NewAuthenticator(key []byte) (*Authenticator, error) {
	if len(key) < 32 {
		return nil, ErrInvalidAuthenticator
	}
	return &Authenticator{
		key: append([]byte(nil), key...), window: maxClockSkew,
		capacity: defaultNonceCapacity, nonces: make(map[string]time.Time),
	}, nil
}

// SignRequest signs method, path, timestamp, nonce, and body digest. The body
// supplied here must be the exact bytes sent on the wire.
func SignRequest(req *http.Request, body, key []byte, now time.Time) error {
	if req == nil || len(key) < 32 {
		return ErrInvalidAuthenticator
	}
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("egress: generate request nonce: %w", err)
	}
	timestamp := strconv.FormatInt(now.Unix(), 10)
	nonceText := hex.EncodeToString(nonce)
	mac := requestMAC(key, req.Method, req.URL.Path, timestamp, nonceText, body)
	req.Header.Set("X-ConfigHunter-Timestamp", timestamp)
	req.Header.Set("X-ConfigHunter-Nonce", nonceText)
	req.Header.Set("X-ConfigHunter-Signature", hex.EncodeToString(mac))
	return nil
}

func requestMAC(key []byte, method, path, timestamp, nonce string, body []byte) []byte {
	digest := sha256.Sum256(body)
	message := strings.Join([]string{method, path, timestamp, nonce, hex.EncodeToString(digest[:])}, "\n")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(message))
	return mac.Sum(nil)
}

func (a *Authenticator) verify(req *http.Request, body []byte, now time.Time) error {
	if a == nil || req == nil {
		return ErrInvalidAuthenticator
	}
	timestamp := req.Header.Get("X-ConfigHunter-Timestamp")
	nonce := req.Header.Get("X-ConfigHunter-Nonce")
	signature := req.Header.Get("X-ConfigHunter-Signature")
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrInvalidAuthenticator
	}
	signedAt := time.Unix(unix, 0)
	if signedAt.Before(now.Add(-a.window)) || signedAt.After(now.Add(a.window)) {
		return ErrInvalidAuthenticator
	}
	if len(nonce) != 48 {
		return ErrInvalidAuthenticator
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		return ErrInvalidAuthenticator
	}
	provided, err := hex.DecodeString(signature)
	if err != nil || len(provided) != sha256.Size {
		return ErrInvalidAuthenticator
	}
	expected := requestMAC(a.key, req.Method, req.URL.Path, timestamp, nonce, body)
	if !hmac.Equal(provided, expected) {
		return ErrInvalidAuthenticator
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	for value, expiry := range a.nonces {
		if !now.Before(expiry) {
			delete(a.nonces, value)
		}
	}
	if _, exists := a.nonces[nonce]; exists {
		return ErrReplay
	}
	if len(a.nonces) >= a.capacity {
		return ErrNonceCapacity
	}
	// Keep the nonce until the signed timestamp can no longer pass the
	// verification window. A future-dated request can remain valid for
	// almost twice the clock-skew window after it is first received.
	a.nonces[nonce] = signedAt.Add(a.window)
	return nil
}

type grantRequest struct {
	TargetIP           string `json:"target_ip"`
	TargetPort         uint16 `json:"target_port"`
	TTLSeconds         int    `json:"ttl_seconds"`
	MaxDurationSeconds int    `json:"max_duration_seconds"`
	MaxConnections     int    `json:"max_connections"`
	MaxBytes           int64  `json:"max_bytes"`
}

type grantResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type revokeRequest struct {
	Token string `json:"token"`
}

func NewHTTPHandler(registry *Registry, gateway *Gateway, authenticator *Authenticator) (http.Handler, error) {
	if registry == nil || gateway == nil || gateway.Registry != registry || authenticator == nil {
		return nil, errors.New("egress: registry, matching gateway, and authenticator are required")
	}
	mux := http.NewServeMux()
	// CONNECT requests use authority-form targets and may have an empty URL path.
	// Route them through the catch-all handler instead of a path-specific pattern.
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			gateway.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	mux.HandleFunc("POST /v1/grants", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGrantRequestBytes))
		if err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := authenticator.verify(r, body, time.Now()); err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, ErrReplay) || errors.Is(err, ErrNonceCapacity) {
				status = http.StatusConflict
			}
			http.Error(w, "request authentication failed", status)
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		var input grantRequest
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "invalid grant request", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			http.Error(w, "invalid grant request", http.StatusBadRequest)
			return
		}
		ip, err := netip.ParseAddr(input.TargetIP)
		if err != nil || !netpolicy.IsPublicAddr(ip) || input.TargetPort == 0 ||
			input.TTLSeconds <= 0 || time.Duration(input.TTLSeconds)*time.Second > maxGrantTTL ||
			input.MaxDurationSeconds <= 0 || time.Duration(input.MaxDurationSeconds)*time.Second > maxGrantDuration ||
			input.MaxConnections <= 0 || input.MaxConnections > maxGrantConnections ||
			input.MaxBytes <= 0 || input.MaxBytes > maxGrantBytes {
			http.Error(w, "grant policy rejected request", http.StatusUnprocessableEntity)
			return
		}
		expires := time.Now().Add(time.Duration(input.TTLSeconds) * time.Second)
		token, err := registry.Issue(Grant{
			TargetIP: ip, TargetPort: input.TargetPort, ExpiresAt: expires,
			MaxDuration:    time.Duration(input.MaxDurationSeconds) * time.Second,
			MaxConnections: input.MaxConnections, MaxBytes: input.MaxBytes,
		})
		if err != nil {
			http.Error(w, "grant policy rejected request", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(grantResponse{Token: token, ExpiresAt: expires})
	})
	mux.HandleFunc("POST /v1/grants/revoke", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGrantRequestBytes))
		if err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := authenticator.verify(r, body, time.Now()); err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, ErrReplay) || errors.Is(err, ErrNonceCapacity) {
				status = http.StatusConflict
			}
			http.Error(w, "request authentication failed", status)
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		var input revokeRequest
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "invalid revoke request", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			http.Error(w, "invalid revoke request", http.StatusBadRequest)
			return
		}
		token, err := base64.RawURLEncoding.DecodeString(input.Token)
		if err != nil || len(token) != tokenBytes {
			http.Error(w, "invalid revoke request", http.StatusBadRequest)
			return
		}
		registry.Revoke(input.Token)
		w.WriteHeader(http.StatusNoContent)
	})
	return mux, nil
}

func ValidateListenAddress(address string) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return ErrInvalidAuthenticator
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return ErrInvalidAuthenticator
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() ||
		(!ip.IsLoopback() && !ip.IsPrivate()) ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return ErrInvalidAuthenticator
	}
	return nil
}

// ListenPrivate validates the address before opening a TCP listener. Callers
// must use this function rather than net.Listen directly for the control API.
func ListenPrivate(address string) (net.Listener, error) {
	if err := ValidateListenAddress(address); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("egress: listen on private address: %w", err)
	}
	return listener, nil
}
