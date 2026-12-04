package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sync"
	"time"
)

var (
	ErrBrokerUnhealthy = errors.New("runner: broker is unhealthy")
	ErrSandboxCreate   = errors.New("runner: sandbox creation failed")
	ErrSandboxWait     = errors.New("runner: sandbox execution failed")
	ErrSandboxCleanup  = errors.New("runner: sandbox cleanup failed")
)

const (
	sandboxCleanupTimeout = 5 * time.Second
	maxSandboxIDLength    = 128
)

var sandboxIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// BrokerState is an operational state, not evidence that a runtime has passed
// the adversarial isolation requirements in the sandbox-boundary ADR.
type BrokerState string

const (
	BrokerReady     BrokerState = "ready"
	BrokerRunning   BrokerState = "running"
	BrokerUnhealthy BrokerState = "unhealthy"
)

// SandboxHandle is an opaque identifier returned by the trusted runtime.
// It is never accepted from a worker request or exposed in an API response.
type SandboxHandle struct {
	ID string
}

// SandboxSpec is a closed, typed request. Runtime implementations must map it
// to fixed image, command, mounts, capabilities, network and security policy;
// callers cannot supply arbitrary runtime options.
type SandboxSpec struct {
	Engine     Engine
	ConfigJSON []byte
	TargetIP   netip.Addr
	TargetPort uint16
	Limits     Limits
	GrantToken string
}

type SandboxOutcome struct {
	Result Result
}

// SandboxRuntime is the narrow trusted-runtime contract. Implementations must
// make Create atomic or return a handle for any partially-created resource.
// Wait must return only bounded exit metadata; it must not return raw output.
type SandboxRuntime interface {
	Create(context.Context, SandboxSpec) (SandboxHandle, error)
	Wait(context.Context, SandboxHandle) (SandboxOutcome, error)
	Terminate(context.Context, SandboxHandle) error
	Remove(context.Context, SandboxHandle) error
}

// BrokerExecutor serializes disposable runs and permanently fails closed after
// an uncertain create or any termination/removal failure. It does not choose
// or implement a container/VM runtime.
type BrokerExecutor struct {
	runMu   sync.Mutex
	stateMu sync.RWMutex
	runtime SandboxRuntime
	state   BrokerState
}

func NewBrokerExecutor(runtime SandboxRuntime) (*BrokerExecutor, error) {
	if runtime == nil || isNilExecutor(runtime) {
		return nil, ErrSandboxUnavailable
	}
	return &BrokerExecutor{runtime: runtime, state: BrokerReady}, nil
}

func (b *BrokerExecutor) State() BrokerState {
	if b == nil {
		return BrokerUnhealthy
	}
	b.stateMu.RLock()
	defer b.stateMu.RUnlock()
	return b.state
}

func (b *BrokerExecutor) setState(state BrokerState) {
	b.stateMu.Lock()
	b.state = state
	b.stateMu.Unlock()
}

func (b *BrokerExecutor) ExecuteWithGrant(ctx context.Context, plan Plan, token string) (result Result, runErr error) {
	if b == nil || b.runtime == nil {
		return Result{ErrorCode: "sandbox_unavailable"}, ErrSandboxUnavailable
	}
	if ctx == nil || plan.Validate() != nil || !validBrokerGrant(token) {
		return Result{ErrorCode: "execution_plan_invalid"}, ErrInvalidPlan
	}

	// Only one run may own the runtime at a time. This also prevents a new run
	// while cleanup is in progress.
	b.runMu.Lock()
	defer b.runMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{ErrorCode: "execution_canceled"}, err
	}
	if b.State() == BrokerUnhealthy {
		return Result{ErrorCode: "broker_unhealthy"}, ErrBrokerUnhealthy
	}
	b.setState(BrokerRunning)

	spec := SandboxSpec{
		Engine: plan.Engine, ConfigJSON: append([]byte(nil), plan.ConfigJSON...),
		TargetIP: plan.TargetIP, TargetPort: plan.TargetPort,
		Limits: plan.Limits, GrantToken: token,
	}
	defer clear(spec.ConfigJSON)

	var handle SandboxHandle
	cleanupRequired := false
	defer func() {
		if recovered := recover(); recovered != nil {
			result = Result{ErrorCode: "sandbox_execution_failed"}
			runErr = ErrSandboxWait
			b.setState(BrokerUnhealthy)
		}
		if cleanupRequired {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), sandboxCleanupTimeout)
			defer cancel()
			terminateErr := safeTerminate(b.runtime, cleanupCtx, handle)
			removeErr := safeRemove(b.runtime, cleanupCtx, handle)
			if terminateErr != nil || removeErr != nil {
				b.setState(BrokerUnhealthy)
				result = Result{ErrorCode: "sandbox_cleanup_failed"}
				runErr = errors.Join(ErrSandboxCleanup, terminateErr, removeErr)
				return
			}
		}
		if b.State() != BrokerUnhealthy {
			b.setState(BrokerReady)
		}
	}()

	var createErr error
	handle, createErr = b.runtime.Create(ctx, spec)
	validHandle := sandboxIDPattern.MatchString(handle.ID) && len(handle.ID) <= maxSandboxIDLength
	if createErr != nil {
		// If creation partially succeeded, a valid handle lets us attempt
		// termination/removal. Otherwise orphan cleanup cannot be verified.
		if validHandle {
			cleanupRequired = true
		} else {
			b.setState(BrokerUnhealthy)
		}
		return Result{ErrorCode: "sandbox_create_failed"}, ErrSandboxCreate
	}
	if !validHandle {
		b.setState(BrokerUnhealthy)
		return Result{ErrorCode: "sandbox_handle_invalid"}, ErrSandboxCreate
	}
	cleanupRequired = true

	outcome, waitErr := b.runtime.Wait(ctx, handle)
	if waitErr != nil {
		return Result{ErrorCode: "sandbox_execution_failed"}, ErrSandboxWait
	}
	if outcome.Result.Duration < 0 || outcome.Result.Duration > plan.Limits.Timeout ||
		len(outcome.Result.ErrorCode) > 64 || !validRunnerErrorCode(outcome.Result.ErrorCode) {
		return Result{ErrorCode: "sandbox_response_invalid"}, ErrInvalidRunnerReply
	}
	return outcome.Result, nil
}

func validBrokerGrant(token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		clear(decoded)
		return false
	}
	clear(decoded)
	return true
}

// String intentionally omits the runtime handle, grant and config.
func (s SandboxSpec) String() string {
	return fmt.Sprintf("sandbox-spec{engine:%s,target:%s:%d}", s.Engine, s.TargetIP, s.TargetPort)
}


// Runtime cleanup is isolated from panics so one broken cleanup method does
// not prevent the broker from attempting the other cleanup operation.
func safeTerminate(runtime SandboxRuntime, ctx context.Context, handle SandboxHandle) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrSandboxCleanup
		}
	}()
	return runtime.Terminate(ctx, handle)
}

func safeRemove(runtime SandboxRuntime, ctx context.Context, handle SandboxHandle) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrSandboxCleanup
		}
	}()
	return runtime.Remove(ctx, handle)
}
