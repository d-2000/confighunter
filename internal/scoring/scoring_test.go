package scoring

import (
	"testing"
	"time"
)

func TestCalculateConfigRequiresIndependentObservations(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	input := ConfigInput{
		ConfigID: "cfg", Observations: 2, MedianLatency: 50,
		AverageJitter: 5, Reliability: 100, LastMeasuredAt: now,
	}
	got := CalculateConfig(input, now)
	if got.Status != "insufficient_data" || got.Score != nil {
		t.Fatalf("expected insufficient data without a score, got %#v", got)
	}
	if got.Confidence != 20 {
		t.Fatalf("expected confidence 20, got %v", got.Confidence)
	}
}

func TestCalculateConfigScoresOnlyTCPMetrics(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateConfig(ConfigInput{
		ConfigID: "cfg", Observations: 5, MedianLatency: 100,
		AverageJitter: 10, HasLatency: true, HasJitter: true, Reliability: 90, LastMeasuredAt: now,
	}, now)
	if got.Status != "scored" || got.Score == nil {
		t.Fatalf("expected scored result, got %#v", got)
	}
	if *got.Score <= 0 || *got.Score > 100 {
		t.Fatalf("score outside 0..100: %v", *got.Score)
	}
	if got.Components["measurement_scope"] != "tcp_connect" {
		t.Fatalf("TCP-only scope missing: %#v", got.Components)
	}
}

func TestCalculateConfigExpiresStaleObservations(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateConfig(ConfigInput{
		ConfigID: "cfg", Observations: 10, MedianLatency: 100,
		AverageJitter: 10, Reliability: 100, LastMeasuredAt: now.Add(-31 * 24 * time.Hour),
	}, now)
	if got.Status != "insufficient_data" || got.Score != nil {
		t.Fatalf("expected stale data to be excluded, got %#v", got)
	}
}

func TestCalculateSourceRequiresFreshHistory(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateSource(SourceInput{
		SourceID: "src", Observations: 2, SuccessRate: 100,
		UniqueConfigs: 20, LastFetchedAt: now,
	}, now)
	if got.Status != "insufficient_data" || got.Score != nil {
		t.Fatalf("expected insufficient source data, got %#v", got)
	}
}

func TestCalculateSourceCombinesReliabilityAndBreadth(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateSource(SourceInput{
		SourceID: "src", Observations: 10, SuccessRate: 80,
		UniqueConfigs: 10, LastFetchedAt: now,
	}, now)
	if got.Status != "scored" || got.Score == nil {
		t.Fatalf("expected scored source, got %#v", got)
	}
	if *got.Score != 74 {
		t.Fatalf("expected score 74, got %v", *got.Score)
	}
}

func TestCalculateConfigDoesNotInventMissingLatencyOrJitter(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateConfig(ConfigInput{
		ConfigID: "cfg", Observations: 5, Reliability: 80, LastMeasuredAt: now,
	}, now)
	if got.Status != "scored" || got.Score == nil || *got.Score != 80 {
		t.Fatalf("missing metrics must not be treated as zero latency or jitter: %#v", got)
	}
	if _, ok := got.Components["latency_score"]; ok {
		t.Fatalf("latency score should be absent without measurements: %#v", got.Components)
	}
	if _, ok := got.Components["jitter_score"]; ok {
		t.Fatalf("jitter score should be absent without repeated samples: %#v", got.Components)
	}
}


func TestCalculateConfigPreservesNormalizedRegion(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateConfig(ConfigInput{
		ConfigID: "cfg", Region: " Iran-VPS ", Observations: 3,
		Reliability: 80, LastMeasuredAt: now,
	}, now)
	if got.Region != "iran-vps" {
		t.Fatalf("region = %q, want iran-vps", got.Region)
	}
	if got.Status != "scored" {
		t.Fatalf("expected enough observations to score, got %#v", got)
	}
}

func TestCalculateConfigDefaultsMissingRegionToGlobal(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateConfig(ConfigInput{
		ConfigID: "cfg", Observations: 3, Reliability: 80, LastMeasuredAt: now,
	}, now)
	if got.Region != "global" {
		t.Fatalf("region = %q, want global", got.Region)
	}
}
