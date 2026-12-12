package main

import (
	"testing"
	"time"
)

func TestSchedulerEnabledIsStrict(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		got, err := schedulerEnabled(value)
		if err != nil || got != want {
			t.Errorf("schedulerEnabled(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"1", "yes", "TRUE", "on"} {
		if _, err := schedulerEnabled(value); err == nil {
			t.Errorf("schedulerEnabled(%q) must fail closed with an error", value)
		}
	}
}

func TestSchedulerConfigFromEnvAppliesOverridesAndValidates(t *testing.T) {
	env := map[string]string{
		"SCHEDULER_INTERVAL":                "2m",
		"SCHEDULER_MAX_SOURCES_PER_TICK":    "7",
		"SCHEDULER_BENCHMARK_RETEST_AFTER":  "3h",
		"SCHEDULER_SCORING_INTERVAL":        "0s",
		"SCORE_HISTORY_RETENTION":           "720h",
		"SCHEDULER_MAX_QUEUED_BENCHMARKS":   "100",
		"SCHEDULER_MAX_BENCHMARKS_PER_TICK": "25",
	}
	cfg, err := schedulerConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interval != 2*time.Minute || cfg.MaxSourcesPerTick != 7 || cfg.BenchmarkRetestAfter != 3*time.Hour ||
		cfg.ScoringInterval != 0 || cfg.HistoryRetention != 720*time.Hour || cfg.MaxQueuedBenchmarks != 100 || cfg.MaxBenchmarksPerTick != 25 {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	for name, value := range map[string]string{
		"SCHEDULER_INTERVAL":               "soon",
		"SCHEDULER_MAX_SOURCES_PER_TICK":   "many",
		"SCHEDULER_MAX_SOURCE_FAILURES":    "0",
		"SCHEDULER_BENCHMARK_RETEST_AFTER": "1m",
	} {
		bad := map[string]string{name: value}
		if _, err := schedulerConfigFromEnv(func(k string) string { return bad[k] }); err == nil {
			t.Errorf("%s=%q must be rejected", name, value)
		}
	}
}
