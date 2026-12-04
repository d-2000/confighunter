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
		AverageJitter: 10, Reliability: 90, LastMeasuredAt: now,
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
	if *got.Score != 90 {
		t.Fatalf("expected score 90, got %v", *got.Score)
	}
}
