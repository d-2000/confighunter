package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testGrantToken() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, 32))
}

func TestRunnerClientSendsGrantOnlyInAuthorizationHeader(t *testing.T) {
	token := testGrantToken()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/run" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("authorization header did not contain grant")
		}
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("request must disable intermediary caching")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if _, exists := body["grant_token"]; exists {
			t.Fatal("grant token must not be serialized in request body")
		}
		if body["target_ip"] != "1.1.1.1" {
			t.Fatalf("unexpected target: %#v", body["target_ip"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"duration_ms":12,"exit_code":0,"error_code":""}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.ExecuteWithGrant(context.Background(), validPlan(t), token)
	if err != nil {
		t.Fatal(err)
	}
	if result.Duration != 12*time.Millisecond || result.ExitCode != 0 || result.ErrorCode != "" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestRunnerClientRejectsNonPrivateAndNonIPEndpoints(t *testing.T) {
	for _, endpoint := range []string{
		"http://runner.internal:8080",
		"http://8.8.8.8:8080",
		"https://127.0.0.1:8080",
		"http://0.0.0.0:8080",
		"http://127.0.0.1",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if _, err := NewClient(endpoint, nil); !errors.Is(err, ErrInvalidRunnerClient) {
				t.Fatalf("NewClient error = %v", err)
			}
		})
	}
}

func TestRunnerClientRejectsInvalidGrantAndPlanBeforeNetwork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ExecuteWithGrant(context.Background(), validPlan(t), "not-a-token"); !errors.Is(err, ErrInvalidRunnerClient) {
		t.Fatalf("invalid token error = %v", err)
	}
	plan := validPlan(t)
	plan.TargetPort = 0
	if _, err := client.ExecuteWithGrant(context.Background(), plan, testGrantToken()); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("invalid plan error = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("invalid request reached runner")
	}
}

func TestRunnerClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetRequests.Add(1)
		_, _ = w.Write([]byte(`{"duration_ms":1,"exit_code":0,"error_code":""}`))
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, nil, target.URL+"/v1/run", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	client, err := NewClient(redirect.URL, redirect.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ExecuteWithGrant(context.Background(), validPlan(t), testGrantToken())
	if !errors.Is(err, ErrRunnerRejected) {
		t.Fatalf("error = %v, want ErrRunnerRejected", err)
	}
	if targetRequests.Load() != 0 {
		t.Fatal("runner client followed a redirect")
	}
}

func TestRunnerClientRejectsMalformedOrUnboundedResponse(t *testing.T) {
	cases := []string{
		`{"duration_ms":-1,"exit_code":0,"error_code":""}`,
		`{"duration_ms":999999,"exit_code":0,"error_code":""}`,
		`{"duration_ms":1,"exit_code":0,"error_code":"secret token"}`,
		`{"duration_ms":1,"exit_code":0,"error_code":"","extra":true}`,
		`{"duration_ms":1,"exit_code":0,"error_code":""} {}`,
	}
	for i, response := range cases {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()
			client, err := NewClient(server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.ExecuteWithGrant(context.Background(), validPlan(t), testGrantToken()); !errors.Is(err, ErrInvalidRunnerReply) {
				t.Fatalf("error = %v, want ErrInvalidRunnerReply", err)
			}
		})
	}
}

func TestRunnerClientDoesNotExposeTransportErrorsOrToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()
	client, err := NewClient(server.URL, &http.Client{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	token := testGrantToken()
	_, err = client.ExecuteWithGrant(context.Background(), validPlan(t), token)
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("transport error leaked token or was empty: %v", err)
	}
}
