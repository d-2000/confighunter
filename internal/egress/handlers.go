package egress

import (
	"errors"
	"net/http"
)

// NewControlHandler exposes only authenticated grant issuance. Production must
// bind it to the worker-only control network, never the runner-facing network.
func NewControlHandler(registry *Registry, gateway *Gateway, authenticator *Authenticator) (http.Handler, error) {
	combined, err := NewHTTPHandler(registry, gateway, authenticator)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/v1/grants" && r.URL.Path != "/v1/grants/revoke") {
			http.NotFound(w, r)
			return
		}
		combined.ServeHTTP(w, r)
	}), nil
}

// NewDataHandler exposes only the bearer-grant-protected CONNECT data plane.
// It must be bound to the runner-facing private network, separate from control.
func NewDataHandler(gateway *Gateway) (http.Handler, error) {
	if gateway == nil || gateway.Registry == nil {
		return nil, errors.New("egress: gateway with registry is required")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.NotFound(w, r)
			return
		}
		gateway.ServeHTTP(w, r)
	}), nil
}
