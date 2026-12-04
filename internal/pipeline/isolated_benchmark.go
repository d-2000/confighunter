package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/d-2000/confighunter/internal/runner"
)

// IsolatedBenchmarkPlanBuilder translates one stored config version into a
// minimal, validated engine plan. Implementations must decrypt only in the
// trusted worker and must never return raw credentials outside the plan.
type IsolatedBenchmarkPlanBuilder interface {
	BuildIsolatedPlan(context.Context, string) (runner.Plan, error)
}

// IsolatedBenchmarkResultWriter persists metadata-only outcomes. It must not
// persist Plan.ConfigJSON, credentials, grant tokens, or raw engine output.
type IsolatedBenchmarkResultWriter interface {
	RecordIsolatedResult(context.Context, string, string, runner.Result, error) error
}

// IsolatedBenchmarkRunGuard prevents a recovered queue lease from executing a
// benchmark again after its durable test run has already reached a terminal state.
type IsolatedBenchmarkRunGuard interface {
	IsolatedRunActive(context.Context, string, string) (bool, error)
}

type isolatedBenchmarkPayload struct {
	ConfigID  string `json:"config_id"`
	TestRunID string `json:"test_run_id"`
}

// ConfigureIsolatedBenchmark installs the separately gated job dependencies.
// It cannot enable execution unless the grant-bound executor was configured
// first. No default plan builder or result writer is provided.
func (w *Worker) ConfigureIsolatedBenchmark(builder IsolatedBenchmarkPlanBuilder, writer IsolatedBenchmarkResultWriter) error {
	if w == nil || w.isolated == nil || builder == nil || writer == nil {
		return ErrIsolatedRunnerNotConfigured
	}
	w.isolatedPlanBuilder = builder
	w.isolatedResultWriter = writer
	return nil
}

func (w *Worker) processIsolatedBenchmark(ctx context.Context, payload json.RawMessage) error {
	if w.isolated == nil || w.isolatedPlanBuilder == nil || w.isolatedResultWriter == nil {
		return permanentJobFailure("isolated_runner_not_configured", ErrIsolatedRunnerNotConfigured)
	}
	var input isolatedBenchmarkPayload
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.ConfigID == "" || input.TestRunID == "" {
		return permanentJobFailure("invalid_job_payload", errors.New("pipeline: invalid benchmark_isolated payload"))
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return permanentJobFailure("invalid_job_payload", errors.New("pipeline: trailing benchmark_isolated payload"))
	}
	if guard, ok := w.isolatedPlanBuilder.(IsolatedBenchmarkRunGuard); ok {
		active, err := guard.IsolatedRunActive(ctx, input.TestRunID, input.ConfigID)
		if err != nil {
			return fmt.Errorf("pipeline: inspect isolated benchmark run: %w", err)
		}
		if !active {
			return nil
		}
	}
	plan, err := w.isolatedPlanBuilder.BuildIsolatedPlan(ctx, input.ConfigID)
	if err != nil {
		result := runner.Result{ErrorCode: "plan_build_failed"}
		if writeErr := w.isolatedResultWriter.RecordIsolatedResult(ctx, input.TestRunID, input.ConfigID, result, err); writeErr != nil {
			return fmt.Errorf("pipeline: persist isolated plan failure: %w", writeErr)
		}
		return permanentJobFailure("isolated_plan_rejected", errors.New("pipeline: isolated benchmark plan was rejected"))
	}
	defer clear(plan.ConfigJSON)
	result, runErr := w.ExecuteIsolated(ctx, plan)
	if runErr == nil && (result.ErrorCode != "" || result.ExitCode != 0) {
		runErr = errors.New("pipeline: isolated executor returned a failure status")
	}
	if err := w.isolatedResultWriter.RecordIsolatedResult(ctx, input.TestRunID, input.ConfigID, result, runErr); err != nil {
		return fmt.Errorf("pipeline: persist isolated benchmark metadata: %w", err)
	}
	if runErr != nil {
		return permanentJobFailure("isolated_benchmark_failed", errors.New("pipeline: isolated benchmark execution failed"))
	}
	return nil
}
