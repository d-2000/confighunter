package ingress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const heartbeatTimeout = 45 * time.Second

type Config struct {
	ControlAddr string
	HTTPAddr    string
	HTTPSAddr   string
	UpstreamURL string
	Webroot     string
	PublicHost  string
	CertFile    string
	KeyFile     string
}

type Status struct {
	Enabled            bool       `json:"enabled"`
	CertificateReady   bool       `json:"certificate_ready"`
	CertificateExpires *time.Time `json:"certificate_expires_at,omitempty"`
	ErrorCode          string     `json:"error_code,omitempty"`
}

type Server struct {
	cfg           Config
	upstream      *url.URL
	mu            sync.Mutex
	enabled       bool
	tlsServer     *http.Server
	listener      net.Listener
	lastError     string
	lastHeartbeat time.Time
}

func NewServer(cfg Config) (*Server, error) {
	if strings.TrimSpace(cfg.ControlAddr) == "" || strings.TrimSpace(cfg.HTTPAddr) == "" ||
		strings.TrimSpace(cfg.HTTPSAddr) == "" || strings.TrimSpace(cfg.Webroot) == "" {
		return nil, errors.New("ingress: control, HTTP, HTTPS, and webroot addresses are required")
	}
	upstream, err := url.ParseRequestURI(cfg.UpstreamURL)
	if err != nil || upstream.Scheme != "http" || upstream.Host == "" {
		return nil, errors.New("ingress: upstream must be an absolute HTTP URL")
	}
	if cfg.PublicHost != "" && !validDNSName(cfg.PublicHost) {
		return nil, errors.New("ingress: PUBLIC_ACCESS_HOST must be a valid DNS hostname")
	}
	return &Server{cfg: cfg, upstream: upstream}, nil
}

func (s *Server) Run(ctx context.Context) error {
	challenge := &http.Server{Addr: s.cfg.HTTPAddr, Handler: s.challengeHandler(), ReadHeaderTimeout: 5 * time.Second}
	control := &http.Server{Addr: s.cfg.ControlAddr, Handler: s.controlHandler(), ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 2)
	go func() { errCh <- challenge.ListenAndServe() }()
	go func() { errCh <- control.ListenAndServe() }()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = s.Disable()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = challenge.Shutdown(shutdownCtx)
			_ = control.Shutdown(shutdownCtx)
			return nil
		case err := <-errCh:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				_ = s.Disable()
				return fmt.Errorf("ingress listener failed: %w", err)
			}
		case <-ticker.C:
			s.mu.Lock()
			enabled := s.enabled
			heartbeat := s.lastHeartbeat
			s.mu.Unlock()
			if enabled && (heartbeat.IsZero() || time.Since(heartbeat) > heartbeatTimeout) {
				_ = s.Disable()
				continue
			}
			if enabled {
				if _, _, err := s.loadCertificate(); err != nil {
					_ = s.Disable()
				}
			}
		}
	}
}

func (s *Server) controlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Status())
	})
	mux.HandleFunc("POST /internal/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.lastHeartbeat = time.Now()
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /internal/enable", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Enable(); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "public ingress is not ready"})
			return
		}
		writeJSON(w, http.StatusOK, s.Status())
	})
	mux.HandleFunc("POST /internal/disable", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Disable(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "public ingress could not be closed"})
			return
		}
		writeJSON(w, http.StatusOK, s.Status())
	})
	return mux
}

func (s *Server) Status() Status {
	s.mu.Lock()
	enabled := s.enabled
	lastError := s.lastError
	s.mu.Unlock()
	_, expires, err := s.loadCertificate()
	status := Status{Enabled: enabled, CertificateReady: err == nil, ErrorCode: lastError}
	if expires != nil {
		status.CertificateExpires = expires
	}
	if err != nil {
		status.ErrorCode = "certificate_not_ready"
	}
	return status
}

func (s *Server) Enable() error {
	s.mu.Lock()
	heartbeat := s.lastHeartbeat
	s.mu.Unlock()
	if heartbeat.IsZero() || time.Since(heartbeat) > heartbeatTimeout {
		return errors.New("ingress: control heartbeat is not current")
	}
	_, _, err := s.loadCertificate()
	if err != nil {
		s.mu.Lock()
		s.lastError = "certificate_not_ready"
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastHeartbeat.IsZero() || time.Since(s.lastHeartbeat) > heartbeatTimeout {
		return errors.New("ingress: control heartbeat expired")
	}
	if s.enabled {
		return nil
	}
	listener, err := net.Listen("tcp", s.cfg.HTTPSAddr)
	if err != nil {
		s.lastError = "listener_unavailable"
		return fmt.Errorf("ingress: listen HTTPS: %w", err)
	}
	server := &http.Server{
		Handler:           s.reverseProxy(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				cert, _, err := s.loadCertificate()
				return cert, err
			},
		},
	}
	s.listener = listener
	s.tlsServer = server
	s.enabled = true
	s.lastError = ""
	go func() {
		err := server.Serve(tls.NewListener(listener, server.TLSConfig))
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			s.mu.Lock()
			if s.tlsServer == server {
				s.enabled = false
				s.listener = nil
				s.tlsServer = nil
				s.lastError = "listener_failed"
			}
			s.mu.Unlock()
		}
	}()
	return nil
}

func (s *Server) Disable() error {
	s.mu.Lock()
	server := s.tlsServer
	listener := s.listener
	s.tlsServer = nil
	s.listener = nil
	s.enabled = false
	s.lastError = ""
	s.mu.Unlock()

	if listener != nil {
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			return err
		}
	}
	if server != nil {
		// Stop accepting new TLS connections immediately, but let the
		// request that switched access off finish its response.
		go func() {
			time.Sleep(200 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				_ = server.Close()
			}
		}()
	}
	return nil
}

func (s *Server) loadCertificate() (*tls.Certificate, *time.Time, error) {
	if s.cfg.PublicHost == "" || s.cfg.CertFile == "" || s.cfg.KeyFile == "" {
		return nil, nil, errors.New("ingress: domain certificate is not configured")
	}
	cert, err := tls.LoadX509KeyPair(s.cfg.CertFile, s.cfg.KeyFile)
	if err != nil {
		return nil, nil, fmt.Errorf("ingress: load TLS certificate: %w", err)
	}
	if len(cert.Certificate) == 0 {
		return nil, nil, errors.New("ingress: TLS certificate chain is empty")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, nil, fmt.Errorf("ingress: parse TLS certificate: %w", err)
	}
	cert.Leaf = leaf
	now := time.Now()
	if now.Before(leaf.NotBefore) || !leaf.NotAfter.After(now.Add(24*time.Hour)) {
		return nil, &leaf.NotAfter, errors.New("ingress: TLS certificate is expired or has less than 24 hours remaining")
	}
	if err := leaf.VerifyHostname(s.cfg.PublicHost); err != nil {
		return nil, &leaf.NotAfter, errors.New("ingress: TLS certificate does not match configured hostname")
	}
	if err := verifyCertificateChain(leaf, cert.Certificate, s.cfg.PublicHost, nil); err != nil {
		return nil, &leaf.NotAfter, errors.New("ingress: TLS certificate is not publicly trusted")
	}
	return &cert, &leaf.NotAfter, nil
}

func (s *Server) challengeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		const prefix = "/.well-known/acme-challenge/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		token := strings.TrimPrefix(r.URL.Path, prefix)
		if token == "" || strings.Contains(token, "/") {
			http.NotFound(w, r)
			return
		}
		for _, ch := range token {
			if !(ch >= 'a' && ch <= 'z') && !(ch >= 'A' && ch <= 'Z') &&
				!(ch >= '0' && ch <= '9') && ch != '-' && ch != '_' {
				http.NotFound(w, r)
				return
			}
		}
		path := filepath.Join(s.cfg.Webroot, ".well-known", "acme-challenge", token)
		file, err := os.Open(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
		if r.Method == http.MethodGet {
			_, _ = io.Copy(w, file)
		}
	})
}

func (s *Server) reverseProxy() http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(s.upstream)
			clientIP := remoteIP(pr.In.RemoteAddr)
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Forwarded-Proto")
			pr.Out.Header.Del("X-Real-IP")
			pr.Out.Header.Set("X-Forwarded-For", clientIP)
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Set("X-Real-IP", clientIP)
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}
	return proxy
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(remoteAddr, "[]")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func verifyCertificateChain(leaf *x509.Certificate, chain [][]byte, serverName string, roots *x509.CertPool) error {
	intermediates := x509.NewCertPool()
	for _, der := range chain[1:] {
		certificate, err := x509.ParseCertificate(der)
		if err != nil {
			return fmt.Errorf("ingress: parse intermediate certificate: %w", err)
		}
		intermediates.AddCert(certificate)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: intermediates, DNSName: serverName,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err
}

func validDNSName(host string) bool {
	if host == "" || len(host) > 253 || strings.TrimSpace(host) != host || strings.ToLower(host) != host || net.ParseIP(host) != nil {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}
