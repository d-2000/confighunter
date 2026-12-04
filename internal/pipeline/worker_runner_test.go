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
