package pipeline

import (
	"reflect"
	"testing"
	"time"
)

func TestBenchmarkProfileSettings(t *testing.T) {
	tests := []struct {
		profile string
		attempts int
		interval time.Duration
		valid bool
	}{
		{"quick", 1, 0, true},
		{"standard", 5, 200 * time.Millisecond, true},
		{"deep", 10, 250 * time.Millisecond, true},
		{"unknown", 0, 0, false},
	}
	for _, test := range tests {
		attempts, interval, valid := benchmarkProfileSettings(test.profile)
		if attempts != test.attempts || interval != test.interval || valid != test.valid {
			t.Fatalf("%s: got (%d, %s, %v)", test.profile, attempts, interval, valid)
		}
	}
}

func TestSummarizeTCPMeasurements(t *testing.T) {
	got := summarizeTCPMeasurements([]time.Duration{10 * time.Millisecond, 30 * time.Millisecond, 20 * time.Millisecond}, 4, "tcp_timeout")
	if got.Latency != 20*time.Millisecond || got.Jitter != 15*time.Millisecond ||
		got.SampleCount != 4 || got.SuccessCount != 3 || got.Reliability != 75 ||
		got.ErrorCode != "partial_tcp_failures" {
		t.Fatalf("unexpected summary: %+v", got)
	}
}

func TestSummarizeTCPMeasurementsNoSuccess(t *testing.T) {
	got := summarizeTCPMeasurements(nil, 5, "tcp_timeout")
	if got.Latency != 0 || got.Jitter != 0 || got.SampleCount != 5 ||
		got.SuccessCount != 0 || got.Reliability != 0 || got.ErrorCode != "tcp_timeout" {
		t.Fatalf("unexpected summary: %+v", got)
	}
}

func TestSummarizeTCPMeasurementsDoesNotMutateSamples(t *testing.T) {
	samples := []time.Duration{30, 10, 20}
	before := append([]time.Duration(nil), samples...)
	_ = summarizeTCPMeasurements(samples, 3, "")
	if !reflect.DeepEqual(samples, before) {
		t.Fatalf("input samples were mutated: %v", samples)
	}
}
