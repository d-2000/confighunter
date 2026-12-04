package runner

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

type fakeExecutor struct {
	called bool
	plan   Plan
}

func (f *fakeExecutor) Execute(_ context.Context, plan Plan) (Result, error) {
	f.called = true
	f.plan = plan
	return Result{Duration: 10 * time.Millisecond}, nil
}

type cancelExecutor struct{}

func (cancelExecutor) Execute(ctx context.Context, _ Plan) (Result, error) {
	<-ctx.Done()
	return Result{}, ctx.Err()
}

func validPlan(t *testing.T) Plan {
	t.Helper()
	plan, err := NewPlan(EngineXray, []byte(`{"outbounds":[]}`), netip.MustParseAddr("1.1.1.1"), 443, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestPlanRejectsNonPublicTargets(t *testing.T) {
	for _, target := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "192.0.2.1"} {
		t.Run(target, func(t *testing.T) {
			_, err := NewPlan(EngineXray, []byte(`{}`), netip.MustParseAddr(target), 443, DefaultLimits())
			if !errors.Is(err, ErrInvalidPlan) {
				t.Fatalf("error = %v, want ErrInvalidPlan", err)
			}
		})
	}
}

func TestPlanRejectsUnboundedConfigurationAndLimits(t *testing.T) {
	large := make([]byte, maxConfigBytes+1)
	_, err := NewPlan(EngineXray, large, netip.MustParseAddr("1.1.1.1"), 443, DefaultLimits())
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("large config error = %v", err)
	}
	limits := DefaultLimits()
	limits.MemoryBytes = maxMemoryBytes + 1
	_, err = NewPlan(EngineSingBox, []byte(`{}`), netip.MustParseAddr("1.1.1.1"), 443, limits)
	if !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("memory limit error = %v", err)
	}
}

func TestServiceFailsClosedWithoutExecutor(t *testing.T) {
	if _, err := NewService(nil); !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("NewService error = %v", err)
	}
	var service *Service
	if _, err := service.Run(context.Background(), validPlan(t)); !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("Run error = %v", err)
	}
}

func TestServiceRejectsTypedNilExecutor(t *testing.T) {
	var executor *fakeExecutor
	if _, err := NewService(executor); !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("NewService typed-nil error = %v", err)
	}
}

func TestServicePassesValidatedPlanToExecutor(t *testing.T) {
	executor := &fakeExecutor{}
	service, err := NewService(executor)
	if err != nil {
		t.Fatal(err)
	}
	plan := validPlan(t)
	if _, err := service.Run(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if !executor.called || executor.plan.TargetIP.String() != "1.1.1.1" {
		t.Fatal("validated execution plan was not passed to executor")
	}
}

func TestServiceClassifiesParentCancellation(t *testing.T) {
	service, err := NewService(cancelExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := service.Run(ctx, validPlan(t))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if result.ErrorCode != "execution_canceled" {
		t.Fatalf("ErrorCode = %q, want execution_canceled", result.ErrorCode)
	}
}
