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

func TestCalculateSourceCombinesQualityFetchOriginalitySupplyAndBreadth(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateSource(SourceInput{
		SourceID: "src", Observations: 10, SuccessRate: 80, UniqueConfigs: 10, LastFetchedAt: now,
		RecentConfigs: 4, OriginalConfigs: 5, TestedConfigs: 10, MedianConfigScore: 90,
	}, now)
	if got.Status != "scored" || got.Score == nil {
		t.Fatalf("expected scored source, got %#v", got)
	}
	// 0.45*90 + 0.20*80 + 0.15*50 + 0.10*40 + 0.10*50
	if *got.Score != 73 {
		t.Fatalf("expected score 73, got %v", *got.Score)
	}
	if got.Confidence != 100 {
		t.Fatalf("expected full confidence with full coverage, got %v", got.Confidence)
	}
}

func TestCalculateSourceNeedsTestedConfigsBeforeScoring(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	got := CalculateSource(SourceInput{
		SourceID: "src", Observations: 10, SuccessRate: 100, UniqueConfigs: 500, LastFetchedAt: now,
		RecentConfigs: 500, OriginalConfigs: 500, TestedConfigs: MinimumTestedConfigs - 1, MedianConfigScore: 100,
	}, now)
	if got.Status != "insufficient_data" || got.Score != nil {
		t.Fatalf("a reachable source with untested configs must not be scored: %#v", got)
	}
	if ready, _ := got.Components["config_quality_ready"].(bool); ready {
		t.Fatalf("config_quality_ready must be false: %#v", got.Components)
	}
}

func TestCalculateSourceRanksWorkingConfigsAboveReachableJunk(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	junk := CalculateSource(SourceInput{
		SourceID: "junk", Observations: 30, SuccessRate: 100, UniqueConfigs: 500, LastFetchedAt: now,
		RecentConfigs: 500, OriginalConfigs: 500, TestedConfigs: 20, MedianConfigScore: 5,
	}, now)
	good := CalculateSource(SourceInput{
		SourceID: "good", Observations: 30, SuccessRate: 90, UniqueConfigs: 40, LastFetchedAt: now,
		RecentConfigs: 3, OriginalConfigs: 10, TestedConfigs: 20, MedianConfigScore: 85,
	}, now)
	if junk.Score == nil || good.Score == nil || *good.Score <= *junk.Score {
		t.Fatalf("source with working configs must outrank reachable junk: good=%v junk=%v", good.Score, junk.Score)
	}
}

func TestCalculateSourceCoverageLowersConfidenceNotScore(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	base := SourceInput{
		SourceID: "src", Observations: 10, SuccessRate: 100, UniqueConfigs: 200, LastFetchedAt: now,
		OriginalConfigs: 200, RecentConfigs: 10, MedianConfigScore: 80,
	}
	partial, full := base, base
	partial.TestedConfigs = 5
	full.TestedConfigs = 20
	p, f := CalculateSource(partial, now), CalculateSource(full, now)
	if p.Score == nil || f.Score == nil || *p.Score != *f.Score {
		t.Fatalf("coverage must not change the score: %v vs %v", p.Score, f.Score)
	}
	if p.Confidence >= f.Confidence {
		t.Fatalf("coverage must raise confidence: partial=%v full=%v", p.Confidence, f.Confidence)
	}
}

func TestSameOutcomeIgnoresConfidenceDriftButNotScoreChanges(t *testing.T) {
	score := func(v float64) *float64 { return &v }
	cur := currentScore{id: "1", score: score(80), status: "scored", observations: 5}
	if !sameOutcome(cur, score(80.001), "scored", 5) {
		t.Fatal("rounding noise must not create a history row")
	}
	if sameOutcome(cur, score(81), "scored", 5) {
		t.Fatal("a changed score must create a history row")
	}
	if sameOutcome(cur, score(80), "scored", 6) {
		t.Fatal("a changed observation count must create a history row")
	}
	if sameOutcome(cur, nil, "insufficient_data", 5) {
		t.Fatal("a status change must create a history row")
	}
	empty := currentScore{id: "2", status: "insufficient_data"}
	if !sameOutcome(empty, nil, "insufficient_data", 0) {
		t.Fatal("an unchanged insufficient-data row must be refreshed in place")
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
