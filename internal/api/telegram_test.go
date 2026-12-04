package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTelegramWebhookRejectsMissingSecret(t *testing.T) {
	mux := http.NewServeMux()
	(TelegramHandler{}).RegisterPublic(mux)
	req := httptest.NewRequest(http.MethodPost, "/integrations/telegram/webhook", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusUnauthorized)
	}
}
