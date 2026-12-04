package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/d-2000/confighunter/internal/egress"
)

type fakeGrantIssuer struct {
	request       egress.GrantRequest
	issuedToken   string
	issueErr      error
	revokeErr     error
	issueCalls    int
	revokeCalls   int
	revokedToken  string
	revokeContext bool
}

func (f *fakeGrantIssuer) IssueGrant(_ context.Context, request egress.GrantRequest) (egress.GrantToken, error) {
	f.issueCalls++
	f.request = request
	return egress.GrantToken{Token: f.issuedToken, ExpiresAt: time.Now().Add(time.Minute)}, f.issueErr
}

func (f *fakeGrantIssuer) RevokeGrant(ctx context.Context, token string) error {
	f.revokeCalls++
	f.revokedToken = token
	f.revokeContext = ctx.Err() == nil
	return f.revokeErr
}

type fakeGrantedExecutor struct {
	calls int
	token string
	plan  Plan
	err   error
}

func (f *fakeGrantedExecutor) ExecuteWithGrant(_ context.Context, plan Plan, token string) (Result, error) {
	f.calls++
	f.plan = plan
	f.token = token
	return Result{Duration: 12 * time.Millisecond}, f.err
}

type grantExecutorFunc func(context.Context, Plan, string) (Result, error)

func (f grantExecutorFunc) ExecuteWithGrant(ctx context.Context, plan Plan, token string) (Result, error) {
	return f(ctx, plan, token)
}

func validGrantToken() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, 32))
}

func TestGrantCoordinatorIssuesBoundedPinnedGrantAndRevokes(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken()}
	executor := &fakeGrantedExecutor{}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	plan := validPlan(t)
	result, err := coordinator.Run(context.Background(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if result.ErrorCode != "" || executor.calls != 1 || issuer.issueCalls != 1 || issuer.revokeCalls != 1 {
		t.Fatalf("result=%+v executor=%d issue=%d revoke=%d", result, executor.calls, issuer.issueCalls, issuer.revokeCalls)
	}
	if issuer.request.TargetIP != plan.TargetIP || issuer.request.TargetPort != plan.TargetPort ||
		issuer.request.MaxConnections != 1 || issuer.request.MaxBytes != grantByteBudget ||
		issuer.request.MaxDuration != plan.Limits.Timeout || issuer.request.TTL <= issuer.request.MaxDuration {
		t.Fatalf("grant request is not narrowly bounded: %+v", issuer.request)
	}
	if executor.token != issuer.issuedToken || issuer.revokedToken != issuer.issuedToken {
		t.Fatal("issued token was not passed only to executor and revocation")
	}
	if !issuer.revokeContext {
		t.Fatal("revocation must use a fresh bounded cleanup context")
	}
}

func TestGrantCoordinatorRevokesWhenExecutionFails(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken()}
	executor := &fakeGrantedExecutor{err: errors.New("sensitive executor detail")}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	result, err := coordinator.Run(context.Background(), validPlan(t))
	if !errors.Is(err, ErrGrantedExecutionFailed) || err.Error() == "sensitive executor detail" {
		t.Fatalf("error=%v", err)
	}
	if result.ErrorCode != "sandbox_execution_failed" || issuer.revokeCalls != 1 {
		t.Fatalf("result=%+v revoke calls=%d", result, issuer.revokeCalls)
	}
}

func TestGrantCoordinatorReportsRevocationFailure(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken(), revokeErr: errors.New("control API unavailable")}
	executor := &fakeGrantedExecutor{}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	result, err := coordinator.Run(context.Background(), validPlan(t))
	if !errors.Is(err, ErrGrantRevocationFailed) || result.ErrorCode != "grant_cleanup_failed" {
		t.Fatalf("result=%+v error=%v", result, err)
	}
}

func TestGrantCoordinatorDoesNotExecuteWhenGrantIssueFails(t *testing.T) {
	issuer := &fakeGrantIssuer{issueErr: errors.New("control API unavailable")}
	executor := &fakeGrantedExecutor{}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	_, err = coordinator.Run(context.Background(), validPlan(t))
	if !errors.Is(err, ErrGrantIssueFailed) || executor.calls != 0 || issuer.revokeCalls != 0 {
		t.Fatalf("error=%v executor calls=%d revoke calls=%d", err, executor.calls, issuer.revokeCalls)
	}
}

func TestGrantCoordinatorRejectsMissingDependencies(t *testing.T) {
	if _, err := NewGrantCoordinator(nil, &fakeGrantedExecutor{}); !errors.Is(err, ErrGrantUnavailable) {
		t.Fatalf("error=%v", err)
	}
	if _, err := NewGrantCoordinator(&fakeGrantIssuer{}, nil); !errors.Is(err, ErrGrantUnavailable) {
		t.Fatalf("error=%v", err)
	}
}

func TestGrantCoordinatorNeverIssuesForInvalidPlan(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken()}
	executor := &fakeGrantedExecutor{}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	plan := validPlan(t)
	plan.TargetIP = netip.MustParseAddr("127.0.0.1")
	_, err = coordinator.Run(context.Background(), plan)
	if !errors.Is(err, ErrInvalidPlan) || issuer.issueCalls != 0 || executor.calls != 0 {
		t.Fatalf("error=%v issue calls=%d executor calls=%d", err, issuer.issueCalls, executor.calls)
	}
}

func TestGrantCoordinatorCleansUpMalformedGrantReply(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken()}
	executor := &fakeGrantedExecutor{}
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	issuer.issuedToken = "malformed"
	_, err = coordinator.Run(context.Background(), validPlan(t))
	if !errors.Is(err, ErrGrantIssueFailed) || issuer.revokeCalls != 1 || executor.calls != 0 {
		t.Fatalf("error=%v revoke calls=%d executor calls=%d", err, issuer.revokeCalls, executor.calls)
	}
}

func TestGrantCoordinatorRevokesWhenExecutorPanics(t *testing.T) {
	issuer := &fakeGrantIssuer{issuedToken: validGrantToken()}
	executor := grantExecutorFunc(func(context.Context, Plan, string) (Result, error) {
		panic("panic included sensitive request data")
	})
	coordinator, err := NewGrantCoordinator(issuer, executor)
	if err != nil {
		t.Fatal(err)
	}
	result, err := coordinator.Run(context.Background(), validPlan(t))
	if !errors.Is(err, ErrGrantedExecutionFailed) || err.Error() == "panic included sensitive request data" {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	if result.ErrorCode != "sandbox_execution_failed" || issuer.revokeCalls != 1 {
		t.Fatalf("result=%+v revoke calls=%d", result, issuer.revokeCalls)
	}
}
