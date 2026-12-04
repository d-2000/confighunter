package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"time"

	"github.com/d-2000/confighunter/internal/egress"
)

var (
	ErrGrantUnavailable       = errors.New("runner: egress grant service is unavailable")
	ErrGrantIssueFailed       = errors.New("runner: egress grant could not be issued")
	ErrGrantedExecutionFailed = errors.New("runner: isolated execution failed")
	ErrGrantRevocationFailed  = errors.New("runner: egress grant revocation failed")
)

const (
	grantCleanupTimeout = 3 * time.Second
	grantByteBudget     = int64(16 << 20)
)

// GrantIssuer is implemented by the bounded HMAC-authenticated egress client.
type GrantIssuer interface {
	IssueGrant(context.Context, egress.GrantRequest) (egress.GrantToken, error)
	RevokeGrant(context.Context, string) error
}

// GrantExecutor accepts the bearer token only for the lifetime of one in-memory
// execution request. Implementations must not persist it or include it in logs.
type GrantExecutor interface {
	ExecuteWithGrant(context.Context, Plan, string) (Result, error)
}

type GrantCoordinator struct {
	issuer   GrantIssuer
	executor GrantExecutor
	now      func() time.Time
}

func NewGrantCoordinator(issuer GrantIssuer, executor GrantExecutor) (*GrantCoordinator, error) {
	if issuer == nil || executor == nil {
		return nil, ErrGrantUnavailable
	}
	return &GrantCoordinator{issuer: issuer, executor: executor, now: time.Now}, nil
}

// Run issues one pinned-target grant, passes it directly to the isolated
// executor, and revokes it regardless of execution outcome. The token is never
// included in a Plan, job payload, result, or error.
func (c *GrantCoordinator) Run(ctx context.Context, plan Plan) (Result, error) {
	if c == nil || c.issuer == nil || c.executor == nil {
		return Result{ErrorCode: "grant_unavailable"}, ErrGrantUnavailable
	}
	if err := plan.Validate(); err != nil {
		return Result{ErrorCode: "invalid_execution_plan"}, err
	}
	if ctx == nil {
		return Result{ErrorCode: "invalid_context"}, ErrInvalidPlan
	}

	maxDuration := ceilSecond(plan.Limits.Timeout)
	ttl := maxDuration + 10*time.Second
	if ttl > 2*time.Minute {
		return Result{ErrorCode: "grant_policy_rejected"}, ErrInvalidPlan
	}
	grant, err := c.issuer.IssueGrant(ctx, egress.GrantRequest{
		TargetIP:       plan.TargetIP,
		TargetPort:     plan.TargetPort,
		TTL:            ttl,
		MaxDuration:    maxDuration,
		MaxConnections: 1,
		MaxBytes:       grantByteBudget,
	})
	if err != nil {
		return Result{ErrorCode: "grant_issue_failed"}, ErrGrantIssueFailed
	}

	// A malformed response may still represent a live grant. Attempt cleanup
	// before returning, without ever exposing the returned token.
	decoded, decodeErr := base64.RawURLEncoding.DecodeString(grant.Token)
	if decodeErr != nil || len(decoded) != 32 || !grant.ExpiresAt.After(c.now()) {
		_ = c.revoke(grant.Token)
		return Result{ErrorCode: "grant_response_invalid"}, ErrGrantIssueFailed
	}

	result, executeErr := c.executor.ExecuteWithGrant(ctx, plan, grant.Token)
	revokeErr := c.revoke(grant.Token)
	if executeErr != nil {
		result = Result{ErrorCode: "sandbox_execution_failed"}
		executeErr = ErrGrantedExecutionFailed
	}
	if revokeErr != nil {
		return Result{ErrorCode: "grant_cleanup_failed"}, errors.Join(executeErr, ErrGrantRevocationFailed)
	}
	if executeErr != nil {
		return result, executeErr
	}
	return result, nil
}

func (c *GrantCoordinator) revoke(token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), grantCleanupTimeout)
	defer cancel()
	return c.issuer.RevokeGrant(ctx, token)
}

func ceilSecond(value time.Duration) time.Duration {
	return ((value + time.Second - 1) / time.Second) * time.Second
}
