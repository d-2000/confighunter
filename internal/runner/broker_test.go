package runner

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeSandboxRuntime struct {
	mu             sync.Mutex
	handle         SandboxHandle
	outcome        SandboxOutcome
	createErr      error
	waitErr        error
	terminateErr   error
	removeErr      error
	createCalls    int
	waitCalls      int
	terminateCalls int
	removeCalls    int
	createSpec     SandboxSpec
	cleanupCtxOK   bool
	waitStarted    chan struct{}
	releaseWait    chan struct{}
}

func (f *fakeSandboxRuntime) Create(_ context.Context, spec SandboxSpec) (SandboxHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	f.createSpec = spec
	return f.handle, f.createErr
}

func (f *fakeSandboxRuntime) Wait(ctx context.Context, _ SandboxHandle) (SandboxOutcome, error) {
	f.mu.Lock()
	f.waitCalls++
	started, release := f.waitStarted, f.releaseWait
	f.waitStarted = nil
	outcome, waitErr := f.outcome, f.waitErr
	f.mu.Unlock()
	if started != nil {
		close(started)
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return SandboxOutcome{}, ctx.Err()
		}
	}
	return outcome, waitErr
}

func (f *fakeSandboxRuntime) Terminate(ctx context.Context, _ SandboxHandle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminateCalls++
	f.cleanupCtxOK = f.cleanupCtxOK || ctx.Err() == nil
	return f.terminateErr
}

func (f *fakeSandboxRuntime) Remove(ctx context.Context, _ SandboxHandle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeCalls++
	f.cleanupCtxOK = f.cleanupCtxOK || ctx.Err() == nil
	return f.removeErr
}

func newFakeBroker(t *testing.T, runtime SandboxRuntime) *BrokerExecutor {
	t.Helper()
	broker, err := NewBrokerExecutor(runtime)
	if err != nil {
		t.Fatal(err)
	}
	return broker
}

func TestBrokerExecutesAndAlwaysCleansSandbox(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:  SandboxHandle{ID: "sandbox-123"},
		outcome: SandboxOutcome{Result: Result{Duration: 20 * time.Millisecond}},
	}
	broker := newFakeBroker(t, runtime)
	result, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if err != nil || result.Duration != 20*time.Millisecond {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if runtime.createCalls != 1 || runtime.waitCalls != 1 || runtime.terminateCalls != 1 || runtime.removeCalls != 1 {
		t.Fatalf("runtime lifecycle calls: create=%d wait=%d terminate=%d remove=%d",
			runtime.createCalls, runtime.waitCalls, runtime.terminateCalls, runtime.removeCalls)
	}
	if broker.State() != BrokerReady || !runtime.cleanupCtxOK {
		t.Fatalf("broker state=%s cleanup context valid=%v", broker.State(), runtime.cleanupCtxOK)
	}
	if len(runtime.createSpec.ConfigJSON) == 0 || runtime.createSpec.GrantToken != validGrantToken() {
		t.Fatal("typed sandbox spec was not passed to runtime")
	}
}

func TestBrokerRejectsInvalidRequestBeforeRuntime(t *testing.T) {
	runtime := &fakeSandboxRuntime{handle: SandboxHandle{ID: "sandbox-123"}}
	broker := newFakeBroker(t, runtime)
	plan := validPlan(t)
	plan.TargetPort = 0
	if _, err := broker.ExecuteWithGrant(context.Background(), plan, validGrantToken()); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("error=%v", err)
	}
	if _, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), "invalid"); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("invalid grant error=%v", err)
	}
	if runtime.createCalls != 0 {
		t.Fatalf("invalid request reached runtime %d times", runtime.createCalls)
	}
}

func TestBrokerCleansSandboxAfterWaitFailure(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:  SandboxHandle{ID: "sandbox-123"},
		waitErr: errors.New("sensitive engine output"),
	}
	broker := newFakeBroker(t, runtime)
	result, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxWait) || result.ErrorCode != "sandbox_execution_failed" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if runtime.terminateCalls != 1 || runtime.removeCalls != 1 || broker.State() != BrokerReady {
		t.Fatalf("terminate=%d remove=%d state=%s", runtime.terminateCalls, runtime.removeCalls, broker.State())
	}
	if err.Error() == "sensitive engine output" {
		t.Fatal("raw runtime error escaped broker")
	}
}

func TestBrokerLatchesUnhealthyOnCleanupFailureAndBlocksNextRun(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:    SandboxHandle{ID: "sandbox-123"},
		removeErr: errors.New("runtime remove failed"),
	}
	broker := newFakeBroker(t, runtime)
	result, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxCleanup) || result.ErrorCode != "sandbox_cleanup_failed" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if err.Error() == "runtime remove failed" {
		t.Fatal("raw runtime cleanup error escaped broker")
	}
	if broker.State() != BrokerUnhealthy {
		t.Fatalf("state=%s, want unhealthy", broker.State())
	}
	_, err = broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrBrokerUnhealthy) || runtime.createCalls != 1 {
		t.Fatalf("second run err=%v create calls=%d", err, runtime.createCalls)
	}
}

func TestBrokerLatchesUnhealthyWhenCreateFailsWithoutHandle(t *testing.T) {
	runtime := &fakeSandboxRuntime{createErr: errors.New("runtime response lost")}
	broker := newFakeBroker(t, runtime)
	_, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxCreate) || broker.State() != BrokerUnhealthy {
		t.Fatalf("err=%v state=%s", err, broker.State())
	}
	_, err = broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrBrokerUnhealthy) || runtime.createCalls != 1 {
		t.Fatalf("second run err=%v create calls=%d", err, runtime.createCalls)
	}
}

func TestBrokerCleansAfterCancellation(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:      SandboxHandle{ID: "sandbox-123"},
		waitStarted: make(chan struct{}),
		releaseWait: make(chan struct{}),
	}
	broker := newFakeBroker(t, runtime)
	ctx, cancel := context.WithCancel(context.Background())
	waitStarted := runtime.waitStarted
	done := make(chan error, 1)
	go func() {
		_, err := broker.ExecuteWithGrant(ctx, validPlan(t), validGrantToken())
		done <- err
	}()
	<-waitStarted
	cancel()
	if err := <-done; !errors.Is(err, ErrSandboxWait) {
		t.Fatalf("error=%v", err)
	}
	if runtime.terminateCalls != 1 || runtime.removeCalls != 1 || broker.State() != BrokerReady {
		t.Fatalf("terminate=%d remove=%d state=%s", runtime.terminateCalls, runtime.removeCalls, broker.State())
	}
}

func TestBrokerSerializesRuns(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:      SandboxHandle{ID: "sandbox-123"},
		waitStarted: make(chan struct{}),
		releaseWait: make(chan struct{}),
	}
	broker := newFakeBroker(t, runtime)
	waitStarted := runtime.waitStarted
	firstDone := make(chan error, 1)
	go func() {
		_, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
		firstDone <- err
	}()
	<-waitStarted
	if broker.State() != BrokerRunning {
		t.Fatalf("state=%s while wait is blocked, want running", broker.State())
	}
	secondDone := make(chan error, 1)
	go func() {
		_, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
		secondDone <- err
	}()
	close(runtime.releaseWait)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	if runtime.createCalls != 2 || runtime.terminateCalls != 2 || runtime.removeCalls != 2 {
		t.Fatalf("unexpected serialized lifecycle: create=%d terminate=%d remove=%d",
			runtime.createCalls, runtime.terminateCalls, runtime.removeCalls)
	}
}

func TestBrokerRejectsInvalidRuntimeHandleAndFailsClosed(t *testing.T) {
	runtime := &fakeSandboxRuntime{handle: SandboxHandle{ID: "../host-path"}}
	broker := newFakeBroker(t, runtime)
	_, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxCreate) || broker.State() != BrokerUnhealthy {
		t.Fatalf("err=%v state=%s", err, broker.State())
	}
	if runtime.waitCalls != 0 || runtime.terminateCalls != 0 || runtime.removeCalls != 0 {
		t.Fatal("invalid runtime handle was used for execution or cleanup")
	}
}

type panicTerminateRuntime struct {
	*fakeSandboxRuntime
}

func (p *panicTerminateRuntime) Terminate(context.Context, SandboxHandle) error {
	p.terminateCalls++
	panic("runtime panic with sensitive data")
}

func TestBrokerCleansPartialCreateWhenHandleIsReturned(t *testing.T) {
	runtime := &fakeSandboxRuntime{
		handle:    SandboxHandle{ID: "partial-sandbox"},
		createErr: errors.New("create returned after partial allocation"),
	}
	broker := newFakeBroker(t, runtime)
	_, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxCreate) {
		t.Fatalf("error=%v", err)
	}
	if runtime.terminateCalls != 1 || runtime.removeCalls != 1 || broker.State() != BrokerReady {
		t.Fatalf("terminate=%d remove=%d state=%s", runtime.terminateCalls, runtime.removeCalls, broker.State())
	}
}

func TestBrokerAttemptsRemoveAfterTerminatePanics(t *testing.T) {
	base := &fakeSandboxRuntime{handle: SandboxHandle{ID: "sandbox-123"}}
	runtime := &panicTerminateRuntime{fakeSandboxRuntime: base}
	broker := newFakeBroker(t, runtime)
	result, err := broker.ExecuteWithGrant(context.Background(), validPlan(t), validGrantToken())
	if !errors.Is(err, ErrSandboxCleanup) || result.ErrorCode != "sandbox_cleanup_failed" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if base.removeCalls != 1 || broker.State() != BrokerUnhealthy {
		t.Fatalf("remove calls=%d state=%s", base.removeCalls, broker.State())
	}
	if err.Error() == "runtime panic with sensitive data" {
		t.Fatal("runtime panic leaked")
	}
}
