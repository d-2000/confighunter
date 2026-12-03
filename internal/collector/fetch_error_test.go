package collector

import (
	"context"
	"testing"
)

func TestPermanentFetchErrorClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "unsafe URL", err: ErrUnsafeURL, want: true},
		{name: "unsafe DNS", err: ErrUnsafeDNS, want: true},
		{name: "unsupported content", err: ErrUnsupportedContentType, want: true},
		{name: "response too large", err: ErrResponseTooBig, want: true},
		{name: "HTTP 404", err: &HTTPStatusError{StatusCode: 404}, want: true},
		{name: "HTTP 408", err: &HTTPStatusError{StatusCode: 408}, want: false},
		{name: "HTTP 425", err: &HTTPStatusError{StatusCode: 425}, want: false},
		{name: "HTTP 429", err: &HTTPStatusError{StatusCode: 429}, want: false},
		{name: "HTTP 500", err: &HTTPStatusError{StatusCode: 500}, want: false},
		{name: "timeout", err: context.DeadlineExceeded, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPermanentFetchError(tc.err); got != tc.want {
				t.Fatalf("IsPermanentFetchError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestFetchErrorCodeIncludesHTTPStatus(t *testing.T) {
	if got := FetchErrorCode(&HTTPStatusError{StatusCode: 429}); got != "http_429" {
		t.Fatalf("FetchErrorCode() = %q, want http_429", got)
	}
}
