package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/d-2000/confighunter/internal/configmanager"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var tgUser = regexp.MustCompile(`^[A-Za-z0-9_]{5,32}$`)

type telegramImporter interface {
	PreviewContext(context.Context, []byte) (configmanager.ImportReport, error)
	ImportWithActor(context.Context, []byte, string) (configmanager.ImportReport, error)
}

type TelegramHandler struct {
	DB      *pgxpool.Pool
	Configs telegramImporter
	Secret  string
}

type tgChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Username string `json:"username"`
}

type tgPost struct {
	MessageID int64  `json:"message_id"`
	Chat      tgChat `json:"chat"`
	Text      string `json:"text"`
	Caption   string `json:"caption"`
}

type tgUpdate struct {
	UpdateID    int64   `json:"update_id"`
	ChannelPost *tgPost `json:"channel_post"`
}

type tgChannelInput struct {
	ChatID   int64  `json:"chat_id"`
	Username string `json:"username"`
	Title    string `json:"title"`
}

func (h TelegramHandler) RegisterPublic(m *http.ServeMux) {
	m.HandleFunc("POST /integrations/telegram/webhook", h.webhook)
}

func (h TelegramHandler) RegisterAdmin(m *http.ServeMux) {
	m.HandleFunc("GET /admin/telegram/channels", h.list)
	m.HandleFunc("POST /admin/telegram/channels", h.add)
	m.HandleFunc("PATCH /admin/telegram/channels/{chat_id}", h.toggle)
}

func (h TelegramHandler) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	supplied := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if h.DB == nil || h.Configs == nil || len(h.Secret) < 16 || len(h.Secret) > 256 || len(supplied) != len(h.Secret) || subtle.ConstantTimeCompare([]byte(h.Secret), []byte(supplied)) != 1 {
		writeAuthError(w, http.StatusUnauthorized, "webhook authentication failed")
		return
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeAuthError(w, http.StatusUnsupportedMediaType, "application/json is required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var u tgUpdate
	d := json.NewDecoder(r.Body)
	if err := d.Decode(&u); err != nil {
		writeAuthError(w, http.StatusBadRequest, "invalid Telegram update")
		return
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		writeAuthError(w, http.StatusBadRequest, "invalid Telegram update")
		return
	}
	if u.UpdateID < 0 || u.ChannelPost == nil || u.ChannelPost.Chat.Type != "channel" || u.ChannelPost.Chat.ID >= 0 || u.ChannelPost.MessageID < 1 || !tgUser.MatchString(u.ChannelPost.Chat.Username) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	post := u.ChannelPost
	content := post.Text
	if content == "" {
		content = post.Caption
	}
	if len(content) > 64<<10 {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, http.StatusInternalServerError, "update processing failed")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), "SELECT pg_advisory_xact_lock($1)", u.UpdateID); err != nil {
		writeAuthError(w, 500, "update processing failed")
		return
	}
	var exists bool
	if err = tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM telegram_updates WHERE update_id=$1)", u.UpdateID).Scan(&exists); err != nil {
		writeAuthError(w, 500, "update processing failed")
		return
	}
	if exists {
		writeJSON(w, 200, map[string]string{"status": "duplicate"})
		return
	}
	var enabled bool
	var username string
	err = tx.QueryRow(r.Context(), "SELECT enabled,username FROM telegram_channels WHERE chat_id=$1", post.Chat.ID).Scan(&enabled, &username)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!enabled || !strings.EqualFold(username, post.Chat.Username))) {
		writeJSON(w, 200, map[string]string{"status": "not_allowlisted"})
		return
	}
	if err != nil {
		writeAuthError(w, 500, "channel lookup failed")
		return
	}
	imported := 0
	if strings.TrimSpace(content) != "" {
		report, previewErr := h.Configs.PreviewContext(r.Context(), []byte(content))
		if previewErr == nil && report.Accepted > 0 {
			result, importErr := h.Configs.ImportWithActor(r.Context(), []byte(content), "telegram:"+strconv.FormatInt(post.Chat.ID, 10))
			if importErr != nil {
				writeAuthError(w, 500, "config import failed")
				return
			}
			imported = result.Imported
		}
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO telegram_updates(update_id,chat_id,message_id,imported_configs) VALUES($1,$2,$3,$4)", u.UpdateID, post.Chat.ID, post.MessageID, imported)
	if err != nil {
		writeAuthError(w, 500, "update record failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeAuthError(w, 500, "update commit failed")
		return
	}
	writeJSON(w, 200, map[string]any{"status": "processed", "imported_configs": imported})
}

func (h TelegramHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		writeAuthError(w, 503, "Telegram manager unavailable")
		return
	}
	rows, err := h.DB.Query(r.Context(), "SELECT chat_id,username,title,enabled,source_id::text FROM telegram_channels ORDER BY created_at DESC LIMIT 100")
	if err != nil {
		writeAuthError(w, 500, "channels unavailable")
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var username, title, source string
		var enabled bool
		if err := rows.Scan(&id, &username, &title, &enabled, &source); err != nil {
			writeAuthError(w, 500, "channels unavailable")
			return
		}
		items = append(items, map[string]any{"chat_id": id, "username": username, "title": title, "enabled": enabled, "source_id": source})
	}
	if err := rows.Err(); err != nil {
		writeAuthError(w, 500, "channels unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (h TelegramHandler) add(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil || !requireAdminJSON(w, r, 8<<10) {
		return
	}
	var in tgChannelInput
	if !decodeAdminJSON(w, r, &in, 8<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, 401, "authentication required")
		return
	}
	in.Username = strings.TrimPrefix(strings.TrimSpace(in.Username), "@")
	in.Title = strings.TrimSpace(in.Title)
	if in.ChatID >= 0 || !tgUser.MatchString(in.Username) || len(in.Title) > 255 {
		writeAuthError(w, 422, "negative channel chat_id and public username required")
		return
	}
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeAuthError(w, 500, "channel registration failed")
		return
	}
	defer tx.Rollback(r.Context())
	var sourceID string
	err = tx.QueryRow(r.Context(), `INSERT INTO sources(source_type,canonical_url,status,discovered_by,display_name,description)
	VALUES('telegram',$1,'pending','admin',NULLIF($2,''),'Allowlisted Telegram channel')
	ON CONFLICT(canonical_url) DO NOTHING RETURNING id::text`, "https://t.me/"+in.Username, in.Title).Scan(&sourceID)
	if err != nil {
		writeAuthError(w, 409, "source conflicts with an existing record")
		return
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO telegram_channels(source_id,chat_id,username,title) VALUES($1::uuid,$2,$3,$4)", sourceID, in.ChatID, in.Username, in.Title)
	if err != nil {
		writeAuthError(w, 409, "channel already registered")
		return
	}
	_, err = tx.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'telegram.channel.added',jsonb_build_object('chat_id',$2::text,'username',$3))", session.Username, strconv.FormatInt(in.ChatID, 10), in.Username)
	if err != nil {
		writeAuthError(w, 500, "channel audit failed")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeAuthError(w, 500, "channel registration failed")
		return
	}
	writeJSON(w, 201, map[string]any{"source_id": sourceID, "chat_id": in.ChatID, "username": in.Username, "title": in.Title, "enabled": true})
}

func (h TelegramHandler) toggle(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil || !requireAdminJSON(w, r, 4<<10) {
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeAdminJSON(w, r, &in, 4<<10) {
		return
	}
	session, ok := AdminSessionFromContext(r.Context())
	if !ok {
		writeAuthError(w, 401, "authentication required")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("chat_id"), 10, 64)
	if err != nil || id >= 0 {
		writeAuthError(w, 400, "invalid chat_id")
		return
	}
	tag, err := h.DB.Exec(r.Context(), "UPDATE telegram_channels SET enabled=$2,updated_at=now() WHERE chat_id=$1", id, in.Enabled)
	if err != nil {
		writeAuthError(w, 500, "channel update failed")
		return
	}
	if tag.RowsAffected() != 1 {
		writeAuthError(w, 404, "channel not found")
		return
	}
	_, err = h.DB.Exec(r.Context(), "INSERT INTO audit_logs(actor,action,metadata) VALUES($1,'telegram.channel.status_changed',jsonb_build_object('chat_id',$2::text,'enabled',$3))", session.Username, strconv.FormatInt(id, 10), in.Enabled)
	if err != nil {
		writeAuthError(w, 500, "channel audit failed")
		return
	}
	writeJSON(w, 200, map[string]any{"chat_id": id, "enabled": in.Enabled})
}
