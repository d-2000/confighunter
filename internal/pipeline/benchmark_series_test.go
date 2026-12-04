package pipeline

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestBenchmarkProfileSettings(t *testing.T) {
	tests := []struct {
		profile  string
		attempts int
		interval time.Duration
		valid    bool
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

type countingBenchmarkDialer struct {
	calls int
}

func (d *countingBenchmarkDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	d.calls++
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

func TestMeasureRepeatedRunsConfiguredNumberOfSamples(t *testing.T) {
	dialer := &countingBenchmarkDialer{}
	probe := TCPProbe{Dialer: dialer, Timeout: time.Second}
	got := probe.MeasureRepeated(context.Background(), "1.1.1.1", 443, 3, 0)
	if dialer.calls != 3 || got.SampleCount != 3 || got.SuccessCount != 3 || got.Reliability != 100 || got.ErrorCode != "" {
		t.Fatalf("calls=%d result=%+v", dialer.calls, got)
	}
}

func TestMeasureRepeatedRejectsUnboundedSampleCount(t *testing.T) {
	dialer := &countingBenchmarkDialer{}
	got := (TCPProbe{Dialer: dialer}).MeasureRepeated(context.Background(), "1.1.1.1", 443, 11, 0)
	if got.ErrorCode != "profile_invalid" || dialer.calls != 0 {
		t.Fatalf("calls=%d result=%+v", dialer.calls, got)
	}
}
