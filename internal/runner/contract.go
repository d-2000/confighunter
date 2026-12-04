// Package runner defines the fail-closed contract for isolated proxy-engine runs.
//
// It intentionally contains no direct process launcher. A concrete Executor
// must provide OS/container isolation and an enforced egress gateway before
// this service can execute untrusted engine configuration.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"time"

	"github.com/d-2000/confighunter/internal/netpolicy"
)

type Engine string

const (
	EngineXray    Engine = "xray"
	EngineSingBox Engine = "sing-box"
)

var (
	ErrSandboxUnavailable = errors.New("runner: isolated sandbox executor is unavailable")
	ErrInvalidPlan        = errors.New("runner: invalid execution plan")
)

const (
	maxConfigBytes = 256 << 10
	maxTimeout     = 20 * time.Second
	maxMemoryBytes = 256 << 20
	maxProcesses   = 32
)

type Limits struct {
	Timeout      time.Duration
	MemoryBytes  int64
	CPUPercent   int
	MaxProcesses int
}

func DefaultLimits() Limits {
	return Limits{
		Timeout:      maxTimeout,
		MemoryBytes:  maxMemoryBytes,
		CPUPercent:   100,
		MaxProcesses: maxProcesses,
	}
}

// Plan contains only generated engine JSON and a single pre-resolved public
// destination. It has no host paths, environment variables, arbitrary argv,
// mount declarations, or shell command fields.
type Plan struct {
	Engine     Engine
	ConfigJSON []byte
	TargetIP   netip.Addr
	TargetPort uint16
	Limits     Limits
}

func NewPlan(engine Engine, configJSON []byte, targetIP netip.Addr, targetPort uint16, limits Limits) (Plan, error) {
	plan := Plan{
		Engine: engine, ConfigJSON: append([]byte(nil), configJSON...),
		TargetIP: targetIP, TargetPort: targetPort, Limits: limits,
	}
	if err := plan.Validate(); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (p Plan) Validate() error {
	if p.Engine != EngineXray && p.Engine != EngineSingBox {
		return fmt.Errorf("%w: unsupported engine", ErrInvalidPlan)
	}
	if len(p.ConfigJSON) == 0 || len(p.ConfigJSON) > maxConfigBytes || !json.Valid(p.ConfigJSON) {
		return fmt.Errorf("%w: engine configuration must be bounded valid JSON", ErrInvalidPlan)
	}
	if !netpolicy.IsPublicAddr(p.TargetIP) || p.TargetPort == 0 {
		return fmt.Errorf("%w: target must be one pinned public IP and port", ErrInvalidPlan)
	}
	l := p.Limits
	if l.Timeout <= 0 || l.Timeout > maxTimeout ||
		l.MemoryBytes <= 0 || l.MemoryBytes > maxMemoryBytes ||
		l.CPUPercent <= 0 || l.CPUPercent > 100 ||
		l.MaxProcesses <= 0 || l.MaxProcesses > maxProcesses {
		return fmt.Errorf("%w: resource limits exceed hard ceilings", ErrInvalidPlan)
	}
	return nil
}

type Result struct {
	Duration  time.Duration
	ExitCode  int
	ErrorCode string
}

// Executor is the only extension point allowed to start an engine. Production
// implementations must enforce the isolation contract documented in
// docs/runner-isolation.md. No unsafe process-execution fallback is provided.
type Executor interface {
	Execute(context.Context, Plan) (Result, error)
}

type Service struct {
	executor Executor
}

func isNilExecutor(executor Executor) bool {
	if executor == nil {
		return true
	}
	value := reflect.ValueOf(executor)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func NewService(executor Executor) (*Service, error) {
	if isNilExecutor(executor) {
		return nil, ErrSandboxUnavailable
	}
	return &Service{executor: executor}, nil
}

func (s *Service) Run(parent context.Context, plan Plan) (Result, error) {
	if s == nil || isNilExecutor(s.executor) {
		return Result{ErrorCode: "sandbox_unavailable"}, ErrSandboxUnavailable
	}
	if err := plan.Validate(); err != nil {
		return Result{ErrorCode: "invalid_execution_plan"}, err
	}
	ctx, cancel := context.WithTimeout(parent, plan.Limits.Timeout)
	defer cancel()
	plan.ConfigJSON = append([]byte(nil), plan.ConfigJSON...)
	result, err := s.executor.Execute(ctx, plan)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return Result{ErrorCode: "execution_canceled"}, ctx.Err()
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Result{ErrorCode: "execution_timeout"}, ctx.Err()
		}
	}
	if err != nil {
		return Result{ErrorCode: "sandbox_execution_failed"}, err
	}
	if len(result.ErrorCode) > 64 {
		result.ErrorCode = "sandbox_execution_failed"
	}
	return result, nil
}
