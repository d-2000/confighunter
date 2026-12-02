package collector

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestSourceLimiterEnforcesConcurrency(t *testing.T) {
	limiter := NewSourceLimiter(2, 0)
	now := time.Now()
	release1, err := limiter.acquire("source-a", now)
	if err != nil {
		t.Fatal(err)
	}
	defer release1()
	release2, err := limiter.acquire("source-a", now)
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if _, err := limiter.acquire("source-a", now); !errors.Is(err, ErrSourceConcurrency) {
		t.Fatalf("error = %v; want concurrency limit", err)
	}
	if release, err := limiter.acquire("source-b", now); err != nil {
		t.Fatalf("limits must be isolated by source: %v", err)
	} else {
		release()
	}
}

func TestSourceLimiterEnforcesMinimumInterval(t *testing.T) {
	limiter := NewSourceLimiter(3, time.Second)
	now := time.Now()
	release, err := limiter.acquire("source-a", now)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := limiter.acquire("source-a", now.Add(500*time.Millisecond)); !errors.Is(err, ErrSourceRateLimited) {
		t.Fatalf("error = %v; want rate limit", err)
	}
	release, err = limiter.acquire("source-a", now.Add(time.Second))
	if err != nil {
		t.Fatalf("request at interval boundary rejected: %v", err)
	}
	release()
}

func TestSourceLimiterRejectsInvalidIDs(t *testing.T) {
	limiter := NewSourceLimiter(1, 0)
	for _, id := range []string{"", " source", "source ", string(make([]byte, 129))} {
		if _, err := limiter.acquire(id, time.Now()); !errors.Is(err, ErrInvalidSourceID) {
			t.Errorf("id %q: error = %v; want invalid source id", id, err)
		}
	}
}

func TestAllowedContentTypePolicy(t *testing.T) {
	for _, value := range []string{
		"text/plain; charset=utf-8", "text/html", "application/json",
		"application/vnd.github+json", "application/yaml", "text/csv",
	} {
		if !allowedContentType(value) {
			t.Errorf("expected allowed content type %q", value)
		}
	}
	for _, value := range []string{
		"", "application/octet-stream", "application/zip", "image/png",
		"application/xml", "text/javascript", "invalid",
	} {
		if allowedContentType(value) {
			t.Errorf("expected rejected content type %q", value)
		}
	}
}

func TestEventHostDoesNotIncludePathOrQuery(t *testing.T) {
	if got := eventHost("https://Source.Example.com/private/path?token=secret"); got != "source.example.com" {
		t.Fatalf("event host = %q", got)
	}
}

func TestSlogAuditLoggerWritesStructuredRedactedEvents(t *testing.T) {
	var output bytes.Buffer
	logger := slogAuditLogger{logger: slog.New(slog.NewJSONHandler(&output, nil))}
	event := AuditEvent{
		At:        time.Unix(1, 0).UTC(),
		SourceID:  "source-123",
		Type:      "security_rejected",
		Host:      "source.example.com",
		ErrorCode: "unsafe_url",
	}
	if err := logger.Record(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	got := output.String()
	for _, field := range []string{
		"\"source_id\":\"source-123\"",
		"\"event_type\":\"security_rejected\"",
		"\"host\":\"source.example.com\"",
		"\"error_code\":\"unsafe_url\"",
	} {
		if !strings.Contains(got, field) {
			t.Errorf("structured log missing %s: %s", field, got)
		}
	}
	if strings.Contains(got, "token=") || strings.Contains(got, "/private/path") {
		t.Fatalf("audit log contains sensitive URL material: %s", got)
	}
}
