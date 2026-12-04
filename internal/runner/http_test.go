package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeControlHTTPExecutor struct {
	calls  int
	token  string
	plan   Plan
	err    error
	result Result
}

func (f *fakeControlHTTPExecutor) ExecuteWithGrant(_ context.Context, plan Plan, token string) (Result, error) {
	f.calls++
	f.token = token
	f.plan = plan
	return f.result, f.err
}

func validRunnerRequest(t *testing.T) []byte {
	t.Helper()
	raw, err := json.Marshal(runnerRequest{
		Engine: EngineXray, ConfigJSON: json.RawMessage(`{"outbounds":[]}`),
		TargetIP: "1.1.1.1", TargetPort: 443,
		Limits: runnerWireLimits{
			TimeoutMS: 1000, MemoryBytes: 64 << 20, CPUPercent: 50, MaxProcesses: 4,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func runnerRequestForTest(body []byte, token string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Content-Type", "application/json")
	return req
}

func runnerTestToken() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, 32))
}

func TestRunnerControlHandlerPassesValidatedPlanAndGrantInMemory(t *testing.T) {
	executor := &fakeControlHTTPExecutor{result: Result{Duration: 12 * time.Millisecond}}
	handler, err := NewControlHandler(executor)
	if err != nil {
		t.Fatal(err)
	}
	token := runnerTestToken()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, runnerRequestForTest(validRunnerRequest(t), token))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if executor.calls != 1 || executor.token != token {
		t.Fatal("validated grant was not passed directly to executor")
	}
	if executor.plan.TargetIP.String() != "1.1.1.1" || executor.plan.TargetPort != 443 {
		t.Fatalf("unexpected plan: %+v", executor.plan)
	}
	if strings.Contains(recorder.Body.String(), token) {
		t.Fatal("response leaked grant token")
	}
}

func TestRunnerControlHandlerRejectsMissingOrMalformedGrant(t *testing.T) {
	executor := &fakeControlHTTPExecutor{}
	handler, err := NewControlHandler(executor)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "not-base64", base64.RawURLEncoding.EncodeToString([]byte("short"))} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, runnerRequestForTest(validRunnerRequest(t), token))
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("token %q: status = %d, want 401", token, recorder.Code)
		}
	}
	if executor.calls != 0 {
		t.Fatal("invalid grant reached executor")
	}
}

func TestRunnerControlHandlerRejectsInvalidAndUnknownRequestFields(t *testing.T) {
	executor := &fakeControlHTTPExecutor{}
	handler, err := NewControlHandler(executor)
	if err != nil {
		t.Fatal(err)
	}
	cases := [][]byte{
		[]byte(`{"engine":"xray","config_json":{},"target_ip":"127.0.0.1","target_port":443,"limits":{"timeout_ms":1000,"memory_bytes":1,"cpu_percent":1,"max_processes":1}}`),
		[]byte(`{"engine":"xray","config_json":{},"target_ip":"1.1.1.1","target_port":443,"limits":{"timeout_ms":1000,"memory_bytes":1,"cpu_percent":1,"max_processes":1},"extra":true}`),
		append(validRunnerRequest(t), []byte(" {}")...),
	}
	for i, body := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, runnerRequestForTest(body, runnerTestToken()))
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("case %d: status = %d, body = %s", i, recorder.Code, recorder.Body.String())
		}
	}
	if executor.calls != 0 {
		t.Fatal("invalid plan reached executor")
	}
}

func TestRunnerControlHandlerSanitizesExecutionErrors(t *testing.T) {
	executor := &fakeControlHTTPExecutor{err: errors.New("secret bearer token"), result: Result{ErrorCode: "sandbox_execution_failed"}}
	handler, err := NewControlHandler(executor)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, runnerRequestForTest(validRunnerRequest(t), runnerTestToken()))
	if recorder.Code != http.StatusBadGateway || strings.Contains(recorder.Body.String(), "secret bearer token") {
		t.Fatalf("unexpected error response: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestRunnerDisabledExecutorFailsClosedAndReportsNotReady(t *testing.T) {
	handler, err := NewControlHandler(DisabledExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	ready := httptest.NewRecorder()
	handler.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("ready status = %d, want 503", ready.Code)
	}
	run := httptest.NewRecorder()
	handler.ServeHTTP(run, runnerRequestForTest(validRunnerRequest(t), runnerTestToken()))
	if run.Code != http.StatusServiceUnavailable {
		t.Fatalf("run status = %d, want 503", run.Code)
	}
}

func TestRunnerControlHandlerRequiresNoStore(t *testing.T) {
	executor := &fakeControlHTTPExecutor{}
	handler, err := NewControlHandler(executor)
	if err != nil {
		t.Fatal(err)
	}
	req := runnerRequestForTest(validRunnerRequest(t), runnerTestToken())
	req.Header.Del("Cache-Control")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadRequest || executor.calls != 0 {
		t.Fatalf("status = %d calls = %d", recorder.Code, executor.calls)
	}
}
