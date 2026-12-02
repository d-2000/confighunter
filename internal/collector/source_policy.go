package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/d-2000/confighunter/internal/logging"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	ErrSourceConcurrency = errors.New("collector: source concurrency limit reached")
	ErrSourceRateLimited = errors.New("collector: source request rate limited")
	ErrSourceLimit       = errors.New("collector: source limiter capacity reached")
	ErrInvalidSourceID   = errors.New("collector: invalid source id")
)

const maxTrackedSources = 10000

type sourceState struct {
	inFlight    int
	nextAllowed time.Time
}

type SourceLimiter struct {
	mu            sync.Mutex
	maxConcurrent int
	minInterval   time.Duration
	states        map[string]*sourceState
}

func NewSourceLimiter(maxConcurrent int, minInterval time.Duration) *SourceLimiter {
	if maxConcurrent < 1 {
		maxConcurrent = 2
	}
	if minInterval < 0 {
		minInterval = 0
	}
	return &SourceLimiter{
		maxConcurrent: maxConcurrent,
		minInterval:   minInterval,
		states:        make(map[string]*sourceState),
	}
}

func (l *SourceLimiter) acquire(sourceID string, now time.Time) (func(), error) {
	if l == nil || !validSourceID(sourceID) {
		return nil, ErrInvalidSourceID
	}
	l.mu.Lock()
	state := l.states[sourceID]
	if state == nil {
		if len(l.states) >= maxTrackedSources {
			l.mu.Unlock()
			return nil, ErrSourceLimit
		}
		state = &sourceState{}
		l.states[sourceID] = state
	}
	if state.inFlight >= l.maxConcurrent {
		l.mu.Unlock()
		return nil, ErrSourceConcurrency
	}
	if now.Before(state.nextAllowed) {
		l.mu.Unlock()
		return nil, ErrSourceRateLimited
	}
	state.inFlight++
	state.nextAllowed = now.Add(l.minInterval)
	l.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			state.inFlight--
			l.mu.Unlock()
		})
	}, nil
}

type AuditEvent struct {
	At        time.Time
	SourceID  string
	Type      string
	Host      string
	ErrorCode string
}

type AuditLogger interface {
	Record(context.Context, AuditEvent) error
}

type slogAuditLogger struct {
	logger *slog.Logger
}

func (l slogAuditLogger) Record(ctx context.Context, event AuditEvent) error {
	logger := l.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "collector_event",
		slog.Time("event_at", event.At),
		slog.String("source_id", event.SourceID),
		slog.String("event_type", event.Type),
		slog.String("host", event.Host),
		slog.String("error_code", event.ErrorCode),
	)
	return nil
}

type discardAuditLogger struct{}

func (discardAuditLogger) Record(context.Context, AuditEvent) error { return nil }

func defaultAuditLogger() AuditLogger {
	return slogAuditLogger{logger: logging.New("info")}
}

func eventHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u == nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func audit(ctx context.Context, logger AuditLogger, event AuditEvent) error {
	if logger == nil {
		logger = discardAuditLogger{}
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if err := logger.Record(ctx, event); err != nil {
		return fmt.Errorf("collector: audit event failed: %w", err)
	}
	return nil
}

func validSourceID(sourceID string) bool {
	if sourceID == "" || len(sourceID) > 128 || strings.TrimSpace(sourceID) != sourceID {
		return false
	}
	for _, r := range sourceID {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}
