package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeBearerTokenValidation(t *testing.T) {
	valid := "chp_" + strings.Repeat("a", 43)
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "valid", value: "Bearer " + valid, want: valid},
		{name: "missing scheme", value: valid},
		{name: "wrong scheme", value: "Basic " + valid},
		{name: "embedded whitespace", value: "Bearer " + valid[:10] + " " + valid[10:]},
		{name: "too short", value: "Bearer short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("Authorization", tt.value)
			if got := probeBearerToken(r); got != tt.want {
				t.Fatalf("probeBearerToken() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequireProbeLease(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  bool
	}{
		{value: "2f1c0d80-7e6b-4a0f-8b51-8a7f9e1d22a1", want: true},
		{value: "not-a-uuid", want: false},
		{value: "2f1c0d807e6b4a0f8b518a7f9e1d22a1", want: false},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("X-Probe-Lease", tt.value)
		if got := requireProbeLease(r); got != tt.want {
			t.Fatalf("requireProbeLease(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestDecodeProbeJSONRejectsUnknownAndTrailingValues(t *testing.T) {
	for _, body := range []string{
		`{"status":"success","unexpected":true}`,
		`{"status":"success"} {"status":"failed"}`,
		`{"status":`,
	} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		w := httptest.NewRecorder()
		var input probeResultRequest
		if decodeProbeJSON(w, r, &input, 4096) {
			t.Fatalf("decodeProbeJSON accepted %q", body)
		}
		if w.Code != http.StatusBadRequest {
			t.Fatalf("decodeProbeJSON status = %d, want 400", w.Code)
		}
	}
}

func TestDecodeProbeJSONAcceptsBoundedResult(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"status":"success","latency_ms":12.5}`))
	w := httptest.NewRecorder()
	var input probeResultRequest
	if !decodeProbeJSON(w, r, &input, 4096) {
		t.Fatalf("decodeProbeJSON rejected valid request: %s", w.Body.String())
	}
	if input.Status != "success" || input.LatencyMS == nil || *input.LatencyMS != 12.5 {
		t.Fatalf("decoded result = %#v", input)
	}
}
