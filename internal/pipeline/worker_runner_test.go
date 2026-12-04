package pipeline

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/runner"
)

type fakeIsolatedExecutor struct {
	calls  int
	plan   runner.Plan
	result runner.Result
	err    error
}

func (f *fakeIsolatedExecutor) Run(_ context.Context, plan runner.Plan) (runner.Result, error) {
	f.calls++
	f.plan = plan
	return f.result, f.err
}

func TestExecuteIsolatedRequiresConfiguredCoordinator(t *testing.T) {
	var worker Worker
	result, err := worker.ExecuteIsolated(context.Background(), runner.Plan{})
	if !errors.Is(err, ErrIsolatedRunnerNotConfigured) {
		t.Fatalf("expected not-configured error, got %v", err)
	}
	if result.ErrorCode != "runner_not_configured" {
		t.Fatalf("unexpected error code %q", result.ErrorCode)
	}
}

func TestExecuteIsolatedDelegatesPlanWithoutChangingTCPPath(t *testing.T) {
	worker := &Worker{}
	fake := &fakeIsolatedExecutor{result: runner.Result{Duration: 150 * time.Millisecond}}
	if err := worker.ConfigureIsolatedRunner(fake); err != nil {
		t.Fatal(err)
	}
	plan, err := runner.NewPlan(
		runner.EngineXray, []byte(`{"outbounds":[]}`),
		netip.MustParseAddr("8.8.8.8"), 443, runner.DefaultLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}
	got, err := worker.ExecuteIsolated(context.Background(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 1 || fake.plan.TargetIP != plan.TargetIP || got.Duration != 150*time.Millisecond {
		t.Fatalf("coordinator did not receive/return expected values: calls=%d result=%+v", fake.calls, got)
	}
}

func TestConfigureIsolatedRunnerRejectsNil(t *testing.T) {
	var worker Worker
	if err := worker.ConfigureIsolatedRunner(nil); !errors.Is(err, ErrIsolatedRunnerNotConfigured) {
		t.Fatalf("expected nil coordinator rejection, got %v", err)
	}
}

type fakeIsolatedPlanBuilder struct {
	calls    int
	configID string
	plan     runner.Plan
	err      error
}

func (f *fakeIsolatedPlanBuilder) BuildIsolatedPlan(_ context.Context, configID string) (runner.Plan, error) {
	f.calls++
	f.configID = configID
	return f.plan, f.err
}

type fakeIsolatedResultWriter struct {
	calls    int
	runID    string
	configID string
	result   runner.Result
	runErr   error
}

func (f *fakeIsolatedResultWriter) RecordIsolatedResult(_ context.Context, runID, configID string, result runner.Result, runErr error) error {
	f.calls++
	f.runID, f.configID, f.result, f.runErr = runID, configID, result, runErr
	return nil
}

func TestIsolatedBenchmarkJobUsesConfiguredPlanExecutorAndMetadataWriter(t *testing.T) {
	worker := &Worker{}
	executor := &fakeIsolatedExecutor{result: runner.Result{Duration: 125 * time.Millisecond}}
	if err := worker.ConfigureIsolatedRunner(executor); err != nil {
		t.Fatal(err)
	}
	plan, err := runner.NewPlan(
		runner.EngineSingBox, []byte(`{"outbounds":[]}`),
		netip.MustParseAddr("1.1.1.1"), 443, runner.DefaultLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}
	builder := &fakeIsolatedPlanBuilder{plan: plan}
	writer := &fakeIsolatedResultWriter{}
	if err := worker.ConfigureIsolatedBenchmark(builder, writer); err != nil {
		t.Fatal(err)
	}
	job := &Job{Type:    "benchmark_isolated", Payload: []byte(`{"config_id":"config-1","test_run_id":"run-1"}`)}
	if err := worker.handle(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if builder.calls != 1 || builder.configID != "config-1" || executor.calls != 1 {
		t.Fatalf("unexpected execution calls: builder=%d executor=%d", builder.calls, executor.calls)
	}
	if writer.calls != 1 || writer.runID != "run-1" || writer.configID != "config-1" || writer.result.Duration != 125*time.Millisecond {
		t.Fatalf("unexpected result metadata: %+v", writer)
	}
}

func TestIsolatedBenchmarkJobFailsClosedWithoutDependencies(t *testing.T) {
	worker := &Worker{}
	err := worker.handle(context.Background(), &Job{
		Type: "benchmark_isolated",
		Payload: []byte(`{"config_id":"config-1","test_run_id":"run-1"}`),
	})
	var permanent *permanentJobError
	if !errors.As(err, &permanent) || permanent.code != "isolated_runner_not_configured" {
		t.Fatalf("expected fail-closed permanent error, got %v", err)
	}
}

func TestIsolatedBenchmarkJobRejectsMalformedAndUnknownPayloadFields(t *testing.T) {
	worker := &Worker{}
	executor := &fakeIsolatedExecutor{}
	if err := worker.ConfigureIsolatedRunner(executor); err != nil {
		t.Fatal(err)
	}
	plan, err := runner.NewPlan(
		runner.EngineXray, []byte(`{"outbounds":[]}`),
		netip.MustParseAddr("8.8.8.8"), 443, runner.DefaultLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}
	builder := &fakeIsolatedPlanBuilder{plan: plan}
	writer := &fakeIsolatedResultWriter{}
	if err := worker.ConfigureIsolatedBenchmark(builder, writer); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{
		`{"config_id":"config-1"}`,
		`{"config_id":"config-1","test_run_id":"run-1","token":"must-not-be-accepted"}`,
		`{"config_id":"config-1","test_run_id":"run-1"} trailing`,
	} {
		err := worker.processIsolatedBenchmark(context.Background(), []byte(payload))
		var permanent *permanentJobError
		if !errors.As(err, &permanent) || permanent.code != "invalid_job_payload" {
			t.Fatalf("expected invalid payload rejection for %q, got %v", payload, err)
		}
	}
	if builder.calls != 0 || executor.calls != 0 || writer.calls != 0 {
		t.Fatalf("invalid payload reached execution dependencies: builder=%d executor=%d writer=%d", builder.calls, executor.calls, writer.calls)
	}
}
