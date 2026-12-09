package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/d-2000/confighunter/internal/configmanager"
	"github.com/jackc/pgx/v5"
)

type ConfigManagerService interface {
	List(ctx context.Context, filter configmanager.ConfigFilter) (configmanager.ConfigPage, error)
	Get(ctx context.Context, id string) (configmanager.Config, error)
	UpdateMetadata(ctx context.Context, id, actor string, patch configmanager.MetadataPatch) (configmanager.Config, error)
	PreviewContext(ctx context.Context, body []byte) (configmanager.ImportReport, error)
	ImportWithActor(ctx context.Context, body []byte, actor string) (configmanager.ImportReport, error)
}

type ConfigHandler struct {
	Manager ConfigManagerService
	Exports ConfigExportService
}

type configImportRequest struct {
	Content string `json:"content"`
}

func (h ConfigHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/configs", h.list)
	mux.HandleFunc("GET /admin/configs/{id}", h.get)
	mux.HandleFunc("PATCH /admin/configs/{id}", h.update)
	mux.HandleFunc("POST /admin/configs/import/preview", h.previewImport)
	mux.HandleFunc("POST /admin/configs/import", h.importConfigs)
	mux.HandleFunc("GET /admin/configs/{id}/versions", h.listVersions)
	mux.HandleFunc("GET /admin/configs/{id}/versions/{version_id}/download", h.downloadVersion)
	mux.HandleFunc("POST /admin/configs/export", h.exportLatest)
}

func (h ConfigHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config manager is unavailable")
		return
	}
	query := r.URL.Query()
	limit, err := queryInt(query, "limit", 50)
	if err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := queryInt(query, "offset", 0)
	if err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	page, err := h.Manager.List(r.Context(), configmanager.ConfigFilter{
		Protocol: query.Get("protocol"), Status: query.Get("status"),
		Visibility: query.Get("visibility"), Tag: query.Get("tag"),
		Limit: limit, Offset: offset,
	})
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidFilter) {
			writeAuthError(w, http.StatusBadRequest, "invalid config filters")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config list could not be loaded")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}

func (h ConfigHandler) get(w http.ResponseWriter, r *http.Request) {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config manager is unavailable")
		return
	}
	item, err := h.Manager.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config not found")
		return
	}
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidMetadata) {
			writeAuthError(w, http.StatusBadRequest, "invalid config identity")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config could not be loaded")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}

func (h ConfigHandler) update(w http.ResponseWriter, r *http.Request) {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, 16<<10) {
		return
	}
	var patch configmanager.MetadataPatch
	if !decodeAdminJSON(w, r, &patch, 16<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	item, err := h.Manager.UpdateMetadata(r.Context(), r.PathValue("id"), session.Username, patch)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "config not found")
		return
	}
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidMetadata) {
			writeAuthError(w, http.StatusBadRequest, "config metadata update was rejected")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config metadata update failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}

func (h ConfigHandler) previewImport(w http.ResponseWriter, r *http.Request) {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, (2<<20)+(8<<10)) {
		return
	}
	var input configImportRequest
	if !decodeAdminJSON(w, r, &input, (2<<20)+(8<<10)) {
		return
	}
	report, err := h.Manager.PreviewContext(r.Context(), []byte(input.Content))
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidBatch) {
			writeAuthError(w, http.StatusUnprocessableEntity, "config batch could not be parsed")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config preview failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}

func (h ConfigHandler) importConfigs(w http.ResponseWriter, r *http.Request) {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "config manager is unavailable")
		return
	}
	if !requireAdminJSON(w, r, (2<<20)+(8<<10)) {
		return
	}
	var input configImportRequest
	if !decodeAdminJSON(w, r, &input, (2<<20)+(8<<10)) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	report, err := h.Manager.ImportWithActor(r.Context(), []byte(input.Content), session.Username)
	if err != nil {
		if errors.Is(err, configmanager.ErrInvalidBatch) {
			writeAuthError(w, http.StatusUnprocessableEntity, "config batch could not be imported")
		} else {
			writeAuthError(w, http.StatusInternalServerError, "config import failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, report)
}

func requireAdminJSON(w http.ResponseWriter, r *http.Request, maxBytes int64) bool {
	w.Header().Set("Cache-Control", "no-store")
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeAuthError(w, http.StatusUnsupportedMediaType, "application/json is required")
		return false
	}
	if !requestOriginAllowed(r, r.TLS != nil) {
		writeAuthError(w, http.StatusForbidden, "cross-origin request rejected")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	return true
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, target any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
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

func queryInt(values url.Values, key string, fallback int) (int, error) {
	raw := values.Get(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return value, nil
}
