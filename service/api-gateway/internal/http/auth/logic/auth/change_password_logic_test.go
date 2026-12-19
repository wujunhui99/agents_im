package auth

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type recordingPasswordAuth struct {
	authclient.PasswordAuth
	req   *authpb.ChangePasswordRequest
	resp  *authpb.ChangePasswordResponse
	err   error
	calls int
}

func (r *recordingPasswordAuth) ChangePassword(_ context.Context, in *authpb.ChangePasswordRequest, _ ...grpc.CallOption) (*authpb.ChangePasswordResponse, error) {
	r.calls++
	r.req = in
	if r.err != nil {
		return nil, r.err
	}
	if r.resp != nil {
		return r.resp, nil
	}
	return &authpb.ChangePasswordResponse{Changed: true}, nil
}

type stubLimiter struct {
	allowed bool
	keys    []string
}

func (s *stubLimiter) Allow(accountID string) bool {
	s.keys = append(s.keys, accountID)
	return s.allowed
}

func authenticatedContext(accountID string, accountType string) context.Context {
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, accountID)
	if accountType != "" {
		ctx = context.WithValue(ctx, ctxuser.AccountTypeClaim, accountType)
	}
	return ctx
}

func TestChangePasswordUsesAccountFromToken(t *testing.T) {
	rpc := &recordingPasswordAuth{}
	svcCtx := &svc.ServiceContext{PasswordAuth: rpc}

	resp, err := NewChangePasswordLogic(authenticatedContext("acct-1", "human"), svcCtx).ChangePassword(&types.ChangePasswordReq{
		Password: "new-password-1",
	})
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if rpc.calls != 1 {
		t.Fatalf("rpc calls = %d, want 1", rpc.calls)
	}
	if got := rpc.req.GetAccountId(); got != "acct-1" {
		t.Fatalf("rpc account_id = %q, want acct-1 (from JWT)", got)
	}
	if got := rpc.req.GetPassword(); got != "new-password-1" {
		t.Fatalf("rpc password not forwarded: %q", got)
	}
	if !resp.Data.Changed || resp.Code != string(apperror.CodeOK) {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestChangePasswordRequiresAuthentication(t *testing.T) {
	rpc := &recordingPasswordAuth{}
	_, err := NewChangePasswordLogic(context.Background(), &svc.ServiceContext{PasswordAuth: rpc}).ChangePassword(&types.ChangePasswordReq{Password: "new-password-1"})
	if apperror.From(err).Code != apperror.CodeUnauthenticated {
		t.Fatalf("code = %v, want unauthenticated", apperror.From(err).Code)
	}
	if rpc.calls != 0 {
		t.Fatal("rpc must not be called without a token")
	}
}

func TestChangePasswordRejectsAgentToken(t *testing.T) {
	rpc := &recordingPasswordAuth{}
	_, err := NewChangePasswordLogic(authenticatedContext("agent-1", "agent"), &svc.ServiceContext{PasswordAuth: rpc}).ChangePassword(&types.ChangePasswordReq{Password: "new-password-1"})
	if apperror.From(err).Code != apperror.CodeForbidden {
		t.Fatalf("code = %v, want forbidden", apperror.From(err).Code)
	}
	if rpc.calls != 0 {
		t.Fatal("agent token must not reach identity-rpc")
	}
}

func TestChangePasswordRateLimitedPerAccount(t *testing.T) {
	rpc := &recordingPasswordAuth{}
	limiter := &stubLimiter{allowed: false}
	svcCtx := &svc.ServiceContext{PasswordAuth: rpc, PasswordChangeLimiter: limiter}

	_, err := NewChangePasswordLogic(authenticatedContext("acct-1", "human"), svcCtx).ChangePassword(&types.ChangePasswordReq{Password: "new-password-1"})
	if apperror.From(err).Code != apperror.CodeRateLimited {
		t.Fatalf("code = %v, want rate limited", apperror.From(err).Code)
	}
	if len(limiter.keys) != 1 || limiter.keys[0] != "acct-1" {
		t.Fatalf("limiter keys = %v, want [acct-1]", limiter.keys)
	}
	if rpc.calls != 0 {
		t.Fatal("rate-limited request must not reach identity-rpc")
	}
}

func TestChangePasswordMapsRPCErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want apperror.Code
	}{
		{name: "invalid argument", err: status.Error(codes.InvalidArgument, "password too short"), want: apperror.CodeInvalidArgument},
		{name: "permission denied", err: status.Error(codes.PermissionDenied, "forbidden"), want: apperror.CodeForbidden},
		{name: "not found", err: status.Error(codes.NotFound, "not found"), want: apperror.CodeNotFound},
		{name: "unauthenticated", err: status.Error(codes.Unauthenticated, "no auth"), want: apperror.CodeUnauthenticated},
		{name: "resource exhausted", err: status.Error(codes.ResourceExhausted, "slow down"), want: apperror.CodeRateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &recordingPasswordAuth{err: tc.err}
			_, err := NewChangePasswordLogic(authenticatedContext("acct-1", "human"), &svc.ServiceContext{PasswordAuth: rpc}).ChangePassword(&types.ChangePasswordReq{Password: "new-password-1"})
			if got := apperror.From(err).Code; got != tc.want {
				t.Fatalf("code = %v, want %v", got, tc.want)
			}
		})
	}
}
