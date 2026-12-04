package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/d-2000/confighunter/internal/auth"
	"github.com/d-2000/confighunter/internal/discovery"
)

func TestSourceManagerRoutesAreProtected(t *testing.T) {
	mux := http.NewServeMux()
	(SourceHandler{}).Register(mux)
	handler := AdminMiddleware{Service: fakeSessionAuthenticator{err: auth.ErrUnauthenticated}}.Wrap(mux)
	for _, target := range []string{
		"/admin/sources",
		"/admin/sources/00000000-0000-0000-0000-000000000001",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "opaque-session-token-with-sufficient-length"})
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want %d", target, rec.Code, http.StatusUnauthorized)
		}
	}
}

func TestSourceHandlerUnavailableWithoutManager(t *testing.T) {
	mux := http.NewServeMux()
	(SourceHandler{}).Register(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/sources", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestSourceHandlerPersistenceErrorsAreServerErrors(t *testing.T) {
	handler := SourceHandler{}
	rec := httptest.NewRecorder()
	handler.writeBatchError(rec, errors.Join(discovery.ErrSourcePersistence, errors.New("database detail")))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestSourceHandlerBatchValidationErrorsAreClientErrors(t *testing.T) {
	handler := SourceHandler{}
	rec := httptest.NewRecorder()
	handler.writeBatchError(rec, discovery.ErrInvalidSourceBatch)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
}
