package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/d-2000/confighunter/internal/configmanager"
	"github.com/jackc/pgx/v5"
)

type ConfigExportService interface {
	ListVersions(ctx context.Context, configID string) ([]configmanager.ConfigVersion, error)
	DownloadVersion(ctx context.Context, configID, versionID, actor string) ([]byte, error)
	ExportLatest(ctx context.Context, configIDs []string, actor string) ([]byte, error)
}

type configExportRequest struct {
	ConfigIDs []string `json:"config_ids"`
}

func (h ConfigHandler) listVersions(w http.ResponseWriter, r *http.Request) {
	if h.Exports == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config export service is unavailable")
		return
	}
	versions, err := h.Exports.ListVersions(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config not found")
		return
	}
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidMetadata) {
			writeAuthError(w, http.StatusBadRequest, "invalid config identity")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config versions could not be loaded")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, versions)
}

func (h ConfigHandler) downloadVersion(w http.ResponseWriter, r *http.Request) {
	if h.Exports == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config export service is unavailable")
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	content, err := h.Exports.DownloadVersion(r.Context(), r.PathValue("id"), r.PathValue("version_id"), session.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config version not found")
		return
	}
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidMetadata) {
			writeAuthError(w, http.StatusBadRequest, "invalid config version identity")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config version download failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"confighunter-"+r.PathValue("id")+"-"+r.PathValue("version_id")+".txt\"")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

func (h ConfigHandler) exportLatest(w http.ResponseWriter, r *http.Request) {
	if h.Exports == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config export service is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 64<<10) {
		return
	}
	var input configExportRequest
	if !decodeAdminJSON(w, r, &input, 64<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	content, err := h.Exports.ExportLatest(r.Context(), input.ConfigIDs, session.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "one or more configs or versions were not found")
		return
	}
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidExportRequest) {
			writeAuthError(w, http.StatusBadRequest, "invalid config export request")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config export failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"confighunter-export.txt\"")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}
