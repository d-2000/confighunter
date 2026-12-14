package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TelegramReportSettingsHandler struct {
	DB                 *pgxpool.Pool
	DeliveryConfigured bool
}

type telegramReportSettingsInput struct {
	Enabled  bool   `json:"enabled"`
	SendTime string `json:"send_time"`
	Timezone string `json:"timezone"`
}

func (h TelegramReportSettingsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/settings/telegram-report", h.get)
	mux.HandleFunc("PUT /admin/settings/telegram-report", h.update)
}

func (h TelegramReportSettingsHandler) get(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, http.StatusServiceUnavailable, "settings unavailable")
		return
	}
	var enabled bool
	var sendTime, timezone string
	if err := h.DB.QueryRow(r.Context(), `
		SELECT telegram_daily_report_enabled, to_char(telegram_daily_report_time, 'HH24:MI'),
		       telegram_daily_report_timezone
		FROM app_settings WHERE singleton=TRUE`).Scan(&enabled, &sendTime, &timezone); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings unavailable")
		return
	}
	var latest map[string]any
	var reportDate, status, errorCode string
	var newConfigs, sourcesChecked int
	err := h.DB.QueryRow(r.Context(), `
		SELECT report_date::text, status, new_configs, sources_checked, error_code
		FROM telegram_daily_reports ORDER BY report_date DESC LIMIT 1`).Scan(
		&reportDate, &status, &newConfigs, &sourcesChecked, &errorCode)
	if err == nil {
		latest = map[string]any{"date": reportDate, "status": status, "new_configs": newConfigs, "sources_checked": sourcesChecked, "error_code": errorCode}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		writeAuthError(w, http.StatusInternalServerError, "report status unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": enabled, "send_time": sendTime, "timezone": timezone,
		"delivery_configured": h.DeliveryConfigured, "latest_report": latest,
	})
}

func (h TelegramReportSettingsHandler) update(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil || !requireAdminJSON(w, r, 8<<10) {
		return
	}
	var in telegramReportSettingsInput
	if !decodeAdminJSON(w, r, &in, 8<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	in.SendTime = strings.TrimSpace(in.SendTime)
	in.Timezone = strings.TrimSpace(in.Timezone)
	if in.Enabled && !h.DeliveryConfigured {
		writeAuthError(w, http.StatusConflict, "Telegram bot token and report chat ID are not configured")
		return
	}
	if _, err := time.Parse("15:04", in.SendTime); err != nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "send_time must use HH:MM")
		return
	}
	if len(in.Timezone) < 3 || len(in.Timezone) > 64 {
		writeAuthError(w, http.StatusUnprocessableEntity, "invalid IANA timezone")
		return
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		writeAuthError(w, http.StatusUnprocessableEntity, "invalid IANA timezone")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `
		UPDATE app_settings SET telegram_daily_report_enabled=$1,
			telegram_daily_report_time=$2::time, telegram_daily_report_timezone=$3, updated_at=now()
		WHERE singleton=TRUE`, in.Enabled, in.SendTime, in.Timezone)
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	if err := writeAudit(r.Context(), tx, session.Username, "telegram.daily_report.settings_changed", map[string]any{
		"enabled": in.Enabled, "send_time": in.SendTime, "timezone": in.Timezone,
	}); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings audit failed")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeAuthError(w, http.StatusInternalServerError, "settings update failed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": in.Enabled, "send_time": in.SendTime, "timezone": in.Timezone,
		"delivery_configured": h.DeliveryConfigured,
	})
}
