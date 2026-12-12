package main

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/jackc/pgx/v5/pgxpool"
)

// configureScheduler builds the optional background scheduler. It is disabled
// unless SCHEDULER_ENABLED=true, matching how other automation in this project
// (isolated benchmarks, runner control) is opt-in.
func configureScheduler(db *pgxpool.Pool, logger *slog.Logger) (*pipeline.Scheduler, error) {
	enabled, err := schedulerEnabled(os.Getenv("SCHEDULER_ENABLED"))
	if err != nil || !enabled {
		return nil, err
	}
	cfg, err := schedulerConfigFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	return pipeline.NewScheduler(db, logger, cfg)
}

func schedulerEnabled(value string) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("SCHEDULER_ENABLED must be true or false")
	}
}

func schedulerConfigFromEnv(getenv func(string) string) (pipeline.SchedulerConfig, error) {
	cfg := pipeline.DefaultSchedulerConfig()
	durations := []struct {
		name string
		dst  *time.Duration
	}{
		{"SCHEDULER_INTERVAL", &cfg.Interval},
		{"SCHEDULER_BENCHMARK_RETEST_AFTER", &cfg.BenchmarkRetestAfter},
		{"SCHEDULER_CONFIG_MAX_AGE", &cfg.ConfigMaxAge},
		{"SCHEDULER_SCORING_INTERVAL", &cfg.ScoringInterval},
		{"SCHEDULER_PRUNE_INTERVAL", &cfg.PruneInterval},
		{"SCORE_HISTORY_RETENTION", &cfg.HistoryRetention},
	}
	for _, item := range durations {
		if raw := getenv(item.name); raw != "" {
			parsed, err := time.ParseDuration(raw)
			if err != nil {
				return cfg, fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = parsed
		}
	}
	ints := []struct {
		name string
		dst  *int
	}{
		{"SCHEDULER_MAX_SOURCES_PER_TICK", &cfg.MaxSourcesPerTick},
		{"SCHEDULER_MAX_BENCHMARKS_PER_TICK", &cfg.MaxBenchmarksPerTick},
		{"SCHEDULER_MAX_QUEUED_BENCHMARKS", &cfg.MaxQueuedBenchmarks},
		{"SCHEDULER_MAX_SOURCE_FAILURES", &cfg.MaxSourceFailures},
	}
	for _, item := range ints {
		if raw := getenv(item.name); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				return cfg, fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = parsed
		}
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}
