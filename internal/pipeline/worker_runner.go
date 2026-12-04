package pipeline

import (
	"context"
	"errors"

	"github.com/d-2000/confighunter/internal/runner"
)

var ErrIsolatedRunnerNotConfigured = errors.New("pipeline: isolated runner is not configured")

// IsolatedExecutor is the in-memory grant coordinator boundary. Implementations
// must never persist or log the grant token.
type IsolatedExecutor interface {
	Run(context.Context, runner.Plan) (runner.Result, error)
}

// ConfigureIsolatedRunner installs the optional, fail-closed execution path.
// It is intended to be called once during worker startup.
func (w *Worker) ConfigureIsolatedRunner(executor IsolatedExecutor) error {
	if w == nil || executor == nil {
		return ErrIsolatedRunnerNotConfigured
	}
	w.isolated = executor
	return nil
}

// ExecuteIsolated delegates one validated plan to the grant coordinator.
// It does not enqueue jobs, persist plans, or alter the TCP benchmark path.
func (w *Worker) ExecuteIsolated(ctx context.Context, plan runner.Plan) (runner.Result, error) {
	if w == nil || w.isolated == nil {
		return runner.Result{ErrorCode: "runner_not_configured"}, ErrIsolatedRunnerNotConfigured
	}
	if ctx == nil {
		return runner.Result{ErrorCode: "invalid_context"}, runner.ErrInvalidPlan
	}
	return w.isolated.Run(ctx, plan)
}
