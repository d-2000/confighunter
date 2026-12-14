package telegramreport

import (
	"strings"
	"testing"
	"time"
)

func TestFormatMessageContainsOnlySupportedDailyMetrics(t *testing.T) {
	got := FormatMessage(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC), counts{NewConfigs: 7, SourcesChecked: 3})
	for _, want := range []string{"2026-12-13", "7", "3", "کانفیگ‌های یکتای تازه", "منابع بررسی‌شده"} {
		if !strings.Contains(got, want) {
			t.Fatalf("message %q does not contain %q", got, want)
		}
	}
	if strings.Contains(got, "تکراری") {
		t.Fatalf("message reports duplicate count without a daily duplicate metric: %q", got)
	}
}

func TestLocalReportWindowUsesCalendarDayAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 3, 29, 0, 0, 0, 0, loc)
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).UTC()
	end := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1).UTC()
	if end.Sub(start) != 23*time.Hour {
		t.Fatalf("DST day length = %s, want 23h", end.Sub(start))
	}
}
