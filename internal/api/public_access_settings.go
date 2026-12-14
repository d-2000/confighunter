package api

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/d-2000/confighunter/internal/ingress"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PublicAccessSettingsHandler struct {
	DB              *pgxpool.Pool
	Controller      ingress.Controller
	PublicHost      string
	HTTPSPort       string
	CertificatePath string
	KeyPath         string
	Lease           *atomic.Bool
}

type publicAccessSettingsInput struct {
	Enabled *bool `json:"enabled"`
}

func (h PublicAccessSettingsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/settings/public-access", h.get)
	mux.HandleFunc("PUT /admin/settings/public-access", h.update)
}

func (h PublicAccessSettingsHandler) get(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	var requested bool
	if err := h.DB.QueryRow(r.Context(),
		"SELECT public_access_enabled FROM app_settings WHERE singleton=TRUE").Scan(&requested); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings unavailable")
		return
	}
	result := map[string]any{
		"enabled": requested, "effective_enabled": false,
		"controller_available": false, "certificate_ready": false,
		"public_host": h.PublicHost, "https_port": h.HTTPSPort,
		"certificate_path": h.CertificatePath, "key_path": h.KeyPath,
	}
	if h.Controller != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		status, err := h.Controller.Status(ctx)
		if err == nil {
			result["controller_available"] = true
			result["effective_enabled"] = status.Enabled
			result["certificate_ready"] = status.CertificateReady
			if status.CertificateExpires != nil {
				result["certificate_expires_at"] = status.CertificateExpires
			}
			if status.ErrorCode != "" {
				result["error_code"] = status.ErrorCode
			}
		} else {
			result["error_code"] = "ingress_controller_unavailable"
		}
	} else {
		result["error_code"] = "ingress_controller_not_configured"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (h PublicAccessSettingsHandler) update(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	if !requireAdminJSON(w, r, 8<<10) {
		return
	}
	var in publicAccessSettingsInput
	if !decodeAdminJSON(w, r, &in, 8<<10) {
		return
	}
	if in.Enabled == nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "enabled is required")
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if h.Lease != nil {
		h.Lease.Store(false)
	}
	if h.Controller == nil {
		h.recordFailedChange(session.Username, *in.Enabled, "ingress_controller_unavailable")
		writeAuthError(w, http.StatusServiceUnavailable, "public ingress controller is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var controlErr error
	if *in.Enabled {
		controlErr = h.Controller.Heartbeat(ctx)
		if controlErr == nil {
			controlErr = h.Controller.Enable(ctx)
		}
	} else {
		controlErr = h.Controller.Disable(ctx)
	}
	if controlErr != nil {
		// If a control request timed out after applying its change, force the
		// desired state off and stop lease heartbeats so the proxy closes.
		disableCtx, disableCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = h.Controller.Disable(disableCtx)
		disableCancel()
		h.recordFailedChange(session.Username, *in.Enabled, "ingress_change_failed")
		if *in.Enabled {
			writeAuthError(w, http.StatusConflict, "public access was not enabled; check the domain TLS certificate and ingress service")
		} else {
			writeAuthError(w, http.StatusServiceUnavailable, "public access could not be confirmed closed; the proxy will fail closed")
		}
		return
	}

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		if *in.Enabled {
			_ = h.Controller.Disable(context.Background())
		}
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "UPDATE app_settings SET public_access_enabled=$1, updated_at=now() WHERE singleton=TRUE", *in.Enabled)
	if err != nil {
		if *in.Enabled {
			_ = h.Controller.Disable(context.Background())
		}
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	action := "public_access.disabled"
	if *in.Enabled {
		action = "public_access.enabled"
	}
	if err := writeAudit(ctx, tx, session.Username, action, map[string]any{
		"enabled": *in.Enabled, "public_host": h.PublicHost, "https_port": h.HTTPSPort,
	}); err != nil {
		if *in.Enabled {
			_ = h.Controller.Disable(context.Background())
		}
		writeAuthError(w, http.StatusInternalServerError, "settings audit failed")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		if *in.Enabled {
			_ = h.Controller.Disable(context.Background())
		}
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	if h.Lease != nil {
		h.Lease.Store(*in.Enabled)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": *in.Enabled, "effective_enabled": *in.Enabled,
		"controller_available": true, "public_host": h.PublicHost, "https_port": h.HTTPSPort,
		"certificate_path": h.CertificatePath, "key_path": h.KeyPath,
	})
}

func (h PublicAccessSettingsHandler) recordFailedChange(actor string, attemptedEnabled bool, reason string) {
	if h.Lease != nil {
		h.Lease.Store(false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := h.DB.Exec(ctx, "UPDATE app_settings SET public_access_enabled=FALSE, updated_at=now() WHERE singleton=TRUE"); err != nil {
		return
	}
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if err := writeAudit(ctx, tx, actor, "public_access.change_failed", map[string]any{
		"attempted_enabled": attemptedEnabled, "error_code": reason,
	}); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}
