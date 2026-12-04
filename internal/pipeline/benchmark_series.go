package pipeline

import (
	"context"
	"sort"
	"time"
)

type TCPSeriesResult struct {
	Latency      time.Duration
	Jitter       time.Duration
	SampleCount  int
	SuccessCount int
	Reliability  float64
	ErrorCode    string
}

func benchmarkProfileSettings(profile string) (int, time.Duration, bool) {
	switch profile {
	case "quick":
		return 1, 0, true
	case "standard":
		return 5, 200 * time.Millisecond, true
	case "deep":
		return 10, 250 * time.Millisecond, true
	default:
		return 0, 0, false
	}
}

// MeasureRepeated performs bounded TCP-connect samples only; it does not
// negotiate VLESS, VMess, Trojan, Shadowsocks, TLS, or proxy transports.
func (p TCPProbe) MeasureRepeated(ctx context.Context, host string, port, attempts int, interval time.Duration) TCPSeriesResult {
	if attempts < 1 || attempts > 10 {
		return TCPSeriesResult{ErrorCode: "profile_invalid"}
	}
	samples := make([]time.Duration, 0, attempts)
	lastError := ""
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return summarizeTCPMeasurements(samples, attempts, "cancelled")
		}
		latency, code := p.Measure(ctx, host, port)
		if code == "" {
			samples = append(samples, latency)
		} else {
			lastError = code
		}
		if i+1 < attempts && interval > 0 {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				return summarizeTCPMeasurements(samples, attempts, "cancelled")
			case <-timer.C:
			}
		}
	}
	return summarizeTCPMeasurements(samples, attempts, lastError)
}

func summarizeTCPMeasurements(samples []time.Duration, attempts int, lastError string) TCPSeriesResult {
	result := TCPSeriesResult{
		SampleCount: attempts,
		SuccessCount: len(samples),
	}
	if attempts > 0 {
		result.Reliability = float64(len(samples)) * 100 / float64(attempts)
	}
	if len(samples) == 0 {
		result.ErrorCode = lastError
		if result.ErrorCode == "" {
			result.ErrorCode = "tcp_connect_failed"
		}
		return result
	}

	ordered := append([]time.Duration(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		result.Latency = ordered[middle]
	} else {
		result.Latency = ordered[middle-1] + (ordered[middle]-ordered[middle-1])/2
	}
	if len(samples) > 1 {
		var total time.Duration
		for i := 1; i < len(samples); i++ {
			delta := samples[i] - samples[i-1]
			if delta < 0 {
				delta = -delta
			}
			total += delta
		}
		result.Jitter = total / time.Duration(len(samples)-1)
	}
	if len(samples) != attempts {
		result.ErrorCode = "partial_tcp_failures"
	}
	return result
}
