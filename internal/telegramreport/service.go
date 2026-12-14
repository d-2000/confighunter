package telegramreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"
)

const pollInterval = 15 * time.Second

type Service struct {
	db     *pgxpool.Pool
	token  string
	chatID string
	client *http.Client
	logger *slog.Logger
}

type settings struct {
	Enabled  bool
	SendTime string
	Timezone string
}

type counts struct {
	NewConfigs     int
	SourcesChecked int
}

func New(db *pgxpool.Pool, token, chatID string, logger *slog.Logger) (*Service, error) {
	if db == nil {
		return nil, errors.New("telegram report: database is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		db: db, token: strings.TrimSpace(token), chatID: strings.TrimSpace(chatID),
		client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, logger: logger,
	}, nil
}

// Run is hosted by the always-on API process, not the optional collection worker.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	s.check(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.check(ctx)
		}
	}
}

func (s *Service) check(ctx context.Context) {
	if s.token == "" || s.chatID == "" {
		return
	}
	var cfg settings
	if err := s.db.QueryRow(ctx, `
		SELECT telegram_daily_report_enabled, to_char(telegram_daily_report_time, 'HH24:MI'),
		       telegram_daily_report_timezone
		FROM app_settings WHERE singleton = TRUE`).Scan(&cfg.Enabled, &cfg.SendTime, &cfg.Timezone); err != nil {
		s.logger.Error("telegram daily report settings unavailable", "error", err)
		return
	}
	if !cfg.Enabled {
		return
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		s.logger.Error("telegram daily report timezone invalid")
		return
	}
	now := time.Now().In(loc)
	if now.Format("15:04") < cfg.SendTime {
		return
	}
	reportDay := now.AddDate(0, 0, -1)
	year, month, day := reportDay.Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, loc)
	if err := s.sendForDate(ctx, date, loc); err != nil {
		s.logger.Error("telegram daily report failed", "date", date.Format("2006-01-02"), "error", err)
	}
}

func (s *Service) sendForDate(ctx context.Context, date time.Time, loc *time.Location) error {
	reportDate := date.Format("2006-01-02")
	tag, err := s.db.Exec(ctx, `
		INSERT INTO telegram_daily_reports(report_date, status)
		VALUES ($1::date, 'sending')
		ON CONFLICT (report_date) DO NOTHING`, reportDate)
	if err != nil {
		return fmt.Errorf("claim report date: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}

	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).UTC()
	end := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1).UTC()
	var result counts
	if err := s.db.QueryRow(ctx, `
		SELECT (SELECT count(*)::int FROM configs WHERE created_at >= $1 AND created_at < $2),
		       (SELECT count(DISTINCT source_id)::int FROM source_snapshots WHERE fetched_at >= $1 AND fetched_at < $2)`,
		start, end).Scan(&result.NewConfigs, &result.SourcesChecked); err != nil {
		s.markFailed(ctx, reportDate, "report_query_failed")
		return fmt.Errorf("load report counts: %w", err)
	}

	if err := s.send(ctx, FormatMessage(date, result)); err != nil {
		s.markFailed(ctx, reportDate, deliveryErrorCode(err))
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE telegram_daily_reports
		SET status='sent', new_configs=$2, sources_checked=$3, sent_at=now(), error_code=''
		WHERE report_date=$1::date AND status='sending'`,
		reportDate, result.NewConfigs, result.SourcesChecked)
	if err != nil {
		return fmt.Errorf("record report delivery: %w", err)
	}
	return nil
}

func (s *Service) markFailed(ctx context.Context, date, code string) {
	_, err := s.db.Exec(ctx, `
		UPDATE telegram_daily_reports SET status='failed', error_code=$2
		WHERE report_date=$1::date AND status='sending'`, date, code)
	if err != nil {
		s.logger.Error("telegram report failure status could not be saved", "error", err)
	}
}

func (s *Service) send(ctx context.Context, message string) error {
	endpoint := "https://api.telegram.org/bot" + s.token + "/sendMessage"
	form := url.Values{
		"chat_id":                  {s.chatID},
		"text":                     {message},
		"disable_web_page_preview": {"true"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(form.Encode()))
	if err != nil {
		return errors.New("could not create Telegram request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("Telegram transport failed")
	}
	defer resp.Body.Close()
	var payload struct {
		OK        bool `json:"ok"`
		ErrorCode int  `json:"error_code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return errors.New("Telegram response could not be decoded")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !payload.OK {
		code := payload.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return fmt.Errorf("Telegram rejected message (code %s)", strconv.Itoa(code))
	}
	return nil
}

func deliveryErrorCode(err error) string {
	if err == nil {
		return ""
	}
	return "delivery_failed"
}

func FormatMessage(date time.Time, c counts) string {
	return fmt.Sprintf(
		"گزارش روزانه ConfigHunter\nتاریخ: %s\n\nکانفیگ‌های یکتای تازه: %d\nمنابع بررسی‌شده: %d",
		date.Format("2006-01-02"), c.NewConfigs, c.SourcesChecked,
	)
}
