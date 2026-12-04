package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const maxRunnerRequestBytes = maxConfigBytes + (4 << 10)

// DisabledExecutor is used until a reviewed sandbox implementation is
// available. It keeps the control service alive but fails every run closed.
type DisabledExecutor struct{}

func (DisabledExecutor) ExecuteWithGrant(context.Context, Plan, string) (Result, error) {
	return Result{ErrorCode: "sandbox_unavailable"}, ErrSandboxUnavailable
}

func (DisabledExecutor) ExecutionEnabled() bool { return false }

// NewControlHandler exposes the private runner control API. The executor must
// consume the grant only in memory and must establish its egress path through
// the grant-protected gateway; this package never launches host processes.
func NewControlHandler(executor GrantExecutor) (http.Handler, error) {
	if executor == nil || isNilExecutor(executor) {
		return nil, ErrSandboxUnavailable
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeRunnerJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if readiness, ok := executor.(interface{ ExecutionEnabled() bool }); ok && !readiness.ExecutionEnabled() {
			writeRunnerJSON(w, http.StatusServiceUnavailable, runnerResponse{ErrorCode: "sandbox_unavailable"})
			return
		}
		writeRunnerJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("POST /v1/run", func(w http.ResponseWriter, r *http.Request) {
		handleRunnerRequest(w, r, executor)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	}), nil
}

func handleRunnerRequest(w http.ResponseWriter, r *http.Request, executor GrantExecutor) {
	if r.Header.Get("Cache-Control") != "no-store" {
		writeRunnerJSON(w, http.StatusBadRequest, runnerResponse{ErrorCode: "cache_policy_required"})
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !validGrantToken(token) {
		writeRunnerJSON(w, http.StatusUnauthorized, runnerResponse{ErrorCode: "grant_invalid"})
		return
	}
	defer func() {
		// The token is immutable string data, but do not retain it beyond this
		// request or attach it to any response or diagnostic.
		token = ""
	}()

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRunnerRequestBytes))
	if err != nil || len(raw) == 0 || len(raw) > maxRunnerRequestBytes {
		writeRunnerJSON(w, http.StatusRequestEntityTooLarge, runnerResponse{ErrorCode: "runner_request_invalid"})
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var input runnerRequest
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeRunnerJSON(w, http.StatusBadRequest, runnerResponse{ErrorCode: "runner_request_invalid"})
		return
	}
	targetIP, err := netip.ParseAddr(input.TargetIP)
	if err != nil || input.Limits.TimeoutMS <= 0 || input.Limits.TimeoutMS > maxTimeout.Milliseconds() {
		writeRunnerJSON(w, http.StatusBadRequest, runnerResponse{ErrorCode: "execution_plan_invalid"})
		return
	}
	plan, err := NewPlan(input.Engine, input.ConfigJSON, targetIP, input.TargetPort, Limits{
		Timeout:      time.Duration(input.Limits.TimeoutMS) * time.Millisecond,
		MemoryBytes:  input.Limits.MemoryBytes,
		CPUPercent:   input.Limits.CPUPercent,
		MaxProcesses: input.Limits.MaxProcesses,
	})
	if err != nil {
		writeRunnerJSON(w, http.StatusBadRequest, runnerResponse{ErrorCode: "execution_plan_invalid"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), plan.Limits.Timeout)
	defer cancel()
	result, runErr := executor.ExecuteWithGrant(ctx, plan, token)
	if errors.Is(runErr, ErrSandboxUnavailable) {
		writeRunnerJSON(w, http.StatusServiceUnavailable, runnerResponse{ErrorCode: "sandbox_unavailable"})
		return
	}
	if runErr != nil {
		code := result.ErrorCode
		if !validRunnerErrorCode(code) || code == "" {
			code = "sandbox_execution_failed"
		}
		writeRunnerJSON(w, http.StatusBadGateway, runnerResponse{ErrorCode: code})
		return
	}
	if result.Duration < 0 || result.Duration > plan.Limits.Timeout || !validRunnerErrorCode(result.ErrorCode) {
		writeRunnerJSON(w, http.StatusBadGateway, runnerResponse{ErrorCode: "sandbox_response_invalid"})
		return
	}
	writeRunnerJSON(w, http.StatusOK, runnerResponse{
		DurationMS: result.Duration.Milliseconds(),
		ExitCode:   result.ExitCode,
		ErrorCode:  result.ErrorCode,
	})
}

func validGrantToken(token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		clear(decoded)
		return false
	}
	clear(decoded)
	return true
}

func writeRunnerJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
