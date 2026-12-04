package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/d-2000/confighunter/internal/discovery"
	"github.com/jackc/pgx/v5"
)

type SourceManagerService interface {
	List(context.Context, discovery.SourceFilter) (discovery.SourcePage, error)
	Get(context.Context, string) (discovery.Source, error)
	Create(context.Context, discovery.Candidate, string) (discovery.Source, bool, error)
	Update(context.Context, string, string, discovery.SourcePatch) (discovery.Source, error)
	SetStatus(context.Context, string, string, string) error
	PreviewBatch(context.Context, discovery.SourceType, string, int) (discovery.SourceBatchReport, error)
	RegisterBatch(context.Context, discovery.SourceType, string, string, int) (discovery.SourceBatchReport, error)
	Refresh(context.Context, string, string) error
}

type SourceHandler struct{ Manager SourceManagerService }

type sourceCreateRequest struct {
	Type        discovery.SourceType `json:"type"`
	URL         string               `json:"url"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
}
type sourceStatusRequest struct {
	Status string `json:"status"`
}
type sourceBatchRequest struct {
	Type    discovery.SourceType `json:"type"`
	Content string               `json:"content"`
	Limit   int                  `json:"limit"`
}

func (h SourceHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/sources", h.list)
	mux.HandleFunc("POST /admin/sources", h.create)
	mux.HandleFunc("GET /admin/sources/{id}", h.get)
	mux.HandleFunc("PATCH /admin/sources/{id}", h.update)
	mux.HandleFunc("POST /admin/sources/{id}/status", h.setStatus)
	mux.HandleFunc("POST /admin/sources/{id}/refresh", h.refresh)
	mux.HandleFunc("POST /admin/sources/import/preview", h.previewBatch)
	mux.HandleFunc("POST /admin/sources/import", h.registerBatch)
}

func (h SourceHandler) list(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	q := r.URL.Query()
	limit, err := queryInt(q, "limit", 50)
	if err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := queryInt(q, "offset", 0)
	if err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	page, err := h.Manager.List(r.Context(), discovery.SourceFilter{Type: q.Get("type"), Status: q.Get("status"), Limit: limit, Offset: offset})
	if err != nil {
		h.writeError(w, err, "source list could not be loaded")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}
func (h SourceHandler) get(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	item, err := h.Manager.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "source not found")
		return
	}
	if err != nil {
		h.writeError(w, err, "source could not be loaded")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}
func (h SourceHandler) create(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) || !requireAdminJSON(w, r, 16<<10) {
		return
	}
	var input sourceCreateRequest
	if !decodeAdminJSON(w, r, &input, 16<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	item, created, err := h.Manager.Create(r.Context(), discovery.Candidate{Type: input.Type, URL: input.URL, Name: input.Name, Description: input.Description, DiscoveredBy: "admin"}, session.Username)
	if err != nil {
		h.writeError(w, err, "source registration was rejected")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{"source": item, "created": created})
}
func (h SourceHandler) update(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) || !requireAdminJSON(w, r, 16<<10) {
		return
	}
	var patch discovery.SourcePatch
	if !decodeAdminJSON(w, r, &patch, 16<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	item, err := h.Manager.Update(r.Context(), r.PathValue("id"), session.Username, patch)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "source not found")
		return
	}
	if err != nil {
		h.writeError(w, err, "source update was rejected")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}
func (h SourceHandler) setStatus(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) || !requireAdminJSON(w, r, 8<<10) {
		return
	}
	var input sourceStatusRequest
	if !decodeAdminJSON(w, r, &input, 8<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	err := h.Manager.SetStatus(r.Context(), r.PathValue("id"), input.Status, session.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusConflict, "source status transition is not allowed or source was not found")
		return
	}
	if err != nil {
		h.writeError(w, err, "source status update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}
func (h SourceHandler) refresh(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	err := h.Manager.Refresh(r.Context(), r.PathValue("id"), session.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "source not found")
		return
	}
	if errors.Is(err, discovery.ErrUnsupportedRefresh) {
		writeAuthError(w, http.StatusUnprocessableEntity, "this source type does not yet support collector refresh")
		return
	}
	if err != nil {
		h.writeError(w, err, "source refresh could not be queued")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}
func (h SourceHandler) previewBatch(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) || !requireAdminJSON(w, r, (256<<10)+(8<<10)) {
		return
	}
	var input sourceBatchRequest
	if !decodeAdminJSON(w, r, &input, (256<<10)+(8<<10)) {
		return
	}
	report, err := h.Manager.PreviewBatch(r.Context(), input.Type, input.Content, input.Limit)
	if err != nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "source batch could not be validated")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}
func (h SourceHandler) registerBatch(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) || !requireAdminJSON(w, r, (256<<10)+(8<<10)) {
		return
	}
	var input sourceBatchRequest
	if !decodeAdminJSON(w, r, &input, (256<<10)+(8<<10)) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	report, err := h.Manager.RegisterBatch(r.Context(), input.Type, input.Content, session.Username, input.Limit)
	if err != nil {
		h.writeBatchError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, report)
}
func (h SourceHandler) available(w http.ResponseWriter) bool {
	if h.Manager == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "source manager is unavailable")
		return false
	}
	return true
}
func (h SourceHandler) writeError(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, discovery.ErrInvalidSource) {
		writeAuthError(w, http.StatusBadRequest, "invalid source input")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusNotFound, "source not found")
		return
	}
	writeAuthError(w, http.StatusInternalServerError, fallback)
}

func (h SourceHandler) writeBatchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, discovery.ErrInvalidSource), errors.Is(err, discovery.ErrInvalidSourceBatch):
		writeAuthError(w, http.StatusUnprocessableEntity, "source batch could not be validated")
	case errors.Is(err, discovery.ErrSourcePersistence):
		writeAuthError(w, http.StatusInternalServerError, "source batch could not be persisted")
	default:
		h.writeError(w, err, "source batch could not be registered")
	}
}
