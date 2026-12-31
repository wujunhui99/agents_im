package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const testReviewerEmail = "reviewer@example.test"

type reviewerAuthRPC struct {
	authclient.AdminAuth
	resp  *authpb.AuthResponse
	err   error
	calls int
	req   *authpb.LoginRequest
	ctx   context.Context
}

func (f *reviewerAuthRPC) Login(ctx context.Context, in *authpb.LoginRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	f.calls++
	f.req = in
	f.ctx = ctx
	return f.resp, f.err
}

func reviewerLoginSvc(client authclient.AdminAuth, enabled bool, limiter svc.AdminLoginLimiter) *svc.ServiceContext {
	return &svc.ServiceContext{
		AdminAuthRPC:       client,
		ReviewLogin:        svc.ReviewLoginConfig{Enabled: enabled, Email: testReviewerEmail},
		ReviewLoginLimiter: limiter,
	}
}

func reviewerTestResponse() *authpb.AuthResponse {
	return &authpb.AuthResponse{
		UserId:       "test-1",
		PublicUserId: "hum_reviewer_public",
		Email:        testReviewerEmail,
		DisplayName:  "Reviewer Test",
		AccountType:  "test",
		Token:        "reviewer-token",
		ExpiresAt:    "2099-01-01T00:00:00Z",
	}
}

func TestLoginReviewerForwardsCredentialsAndReturnsTestSession(t *testing.T) {
	client := &reviewerAuthRPC{resp: reviewerTestResponse()}
	svcCtx := reviewerLoginSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
	ctx := WithClientIP(context.Background(), "203.0.113.7")
	resp, err := NewLoginReviewerLogic(ctx, svcCtx).LoginReviewer(&types.ReviewerLoginReq{
		Email: "  Reviewer@Example.Test ", Password: "reviewer-password", Device: "web",
	})
	if err != nil {
		t.Fatalf("LoginReviewer: %v", err)
	}
	if client.calls != 1 {
		t.Fatalf("login RPC calls = %d, want 1", client.calls)
	}
	if got := client.req.GetEmail(); got != testReviewerEmail {
		t.Fatalf("email forwarded = %q", got)
	}
	if got := client.req.GetPassword(); got != "reviewer-password" {
		t.Fatalf("password forwarded = %q", got)
	}
	if got := client.req.GetDevice(); got != "web" {
		t.Fatalf("device forwarded = %q", got)
	}
	if got := client.req.GetLoginIp(); got != "203.0.113.7" {
		t.Fatalf("login ip forwarded = %q", got)
	}
	md, ok := metadata.FromOutgoingContext(client.ctx)
	if !ok || len(md.Get("x-review-login")) != 1 || md.Get("x-review-login")[0] != "1" {
		t.Fatalf("reviewer login RPC did not carry the internal review marker: %v (ok=%v)", md, ok)
	}
	if resp.Data.Token != "reviewer-token" || resp.Data.AccountType != "test" || resp.Data.UserID != "hum_reviewer_public" {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
}

func TestLoginReviewerDisabledOrEmailMismatchRejectsBeforeRPC(t *testing.T) {
	cases := []struct {
		name    string
		enabled bool
		email   string
	}{
		{name: "disabled", enabled: false, email: testReviewerEmail},
		{name: "mismatch", enabled: true, email: "other@example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &reviewerAuthRPC{resp: reviewerTestResponse()}
			svcCtx := reviewerLoginSvc(client, tc.enabled, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			resp, err := NewLoginReviewerLogic(context.Background(), svcCtx).LoginReviewer(&types.ReviewerLoginReq{
				Email: tc.email, Password: "reviewer-password",
			})
			if resp != nil || !strings.Contains(err.Error(), "invalid email or password") {
				t.Fatalf("response = (%v, %v), want generic Unauthenticated", resp, err)
			}
			if client.calls != 0 {
				t.Fatalf("rejected request reached login RPC: calls = %d", client.calls)
			}
		})
	}
}

func TestLoginReviewerRejectsEmptyInputBeforeRPC(t *testing.T) {
	client := &reviewerAuthRPC{resp: reviewerTestResponse()}
	svcCtx := reviewerLoginSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
	logic := NewLoginReviewerLogic(context.Background(), svcCtx)
	for _, req := range []*types.ReviewerLoginReq{
		{Email: testReviewerEmail, Password: ""},
		{Email: testReviewerEmail, Password: "   "},
		{Email: "", Password: "reviewer-password"},
	} {
		resp, err := logic.LoginReviewer(req)
		if resp != nil || !strings.Contains(err.Error(), "invalid email or password") {
			t.Fatalf("req %+v = (%v, %v), want generic Unauthenticated", req, resp, err)
		}
	}
	if client.calls != 0 {
		t.Fatalf("empty input reached login RPC: calls = %d", client.calls)
	}
}

func TestLoginReviewerRateLimitsPerIPAndEmailWithSeparateLimiter(t *testing.T) {
	client := &reviewerAuthRPC{err: status.Error(codes.Unauthenticated, "invalid email or password")}
	adminLimiter := svc.NewFixedWindowAdminLoginLimiter(1, time.Minute)
	reviewerLimiter := svc.NewFixedWindowAdminLoginLimiter(1, time.Minute)
	svcCtx := &svc.ServiceContext{
		AdminAuthRPC:       client,
		ReviewLogin:        svc.ReviewLoginConfig{Enabled: true, Email: testReviewerEmail},
		AdminLoginLimiter:  adminLimiter,
		ReviewLoginLimiter: reviewerLimiter,
	}
	ctx := WithClientIP(context.Background(), "203.0.113.7")
	logic := NewLoginReviewerLogic(ctx, svcCtx)
	req := &types.ReviewerLoginReq{Email: testReviewerEmail, Password: "wrong-password"}

	// Exhausting the admin limiter for the same key must not affect reviewer login.
	if !adminLimiter.Allow("203.0.113.7|" + testReviewerEmail) {
		t.Fatal("admin limiter setup failed")
	}
	if _, err := logic.LoginReviewer(req); err == nil || !strings.Contains(err.Error(), "invalid email or password") {
		t.Fatalf("first reviewer attempt = %v, want RPC rejection", err)
	}
	if _, err := logic.LoginReviewer(req); err == nil || !strings.Contains(err.Error(), "too many login attempts") {
		t.Fatalf("second reviewer attempt = %v, want rate limited", err)
	}
	if client.calls != 1 {
		t.Fatalf("rate-limited attempt reached login RPC: calls = %d", client.calls)
	}

	// A different client IP has its own bucket for the same email.
	otherIP := NewLoginReviewerLogic(WithClientIP(context.Background(), "203.0.113.8"), svcCtx)
	if _, err := otherIP.LoginReviewer(req); err == nil || strings.Contains(err.Error(), "too many login attempts") {
		t.Fatalf("attempt from another IP = %v, want allowed through to RPC", err)
	}
	if client.calls != 2 {
		t.Fatalf("separate IP should reach login RPC: calls = %d", client.calls)
	}
}

func TestLoginReviewerRejectsNonTestAndAdminResponses(t *testing.T) {
	for _, accountType := range []string{"admin", "user", "agent", "", "test-admin"} {
		t.Run("account_type_"+accountType, func(t *testing.T) {
			respPayload := reviewerTestResponse()
			respPayload.AccountType = accountType
			client := &reviewerAuthRPC{resp: respPayload}
			svcCtx := reviewerLoginSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			resp, err := NewLoginReviewerLogic(context.Background(), svcCtx).LoginReviewer(&types.ReviewerLoginReq{
				Email: testReviewerEmail, Password: "reviewer-password",
			})
			if resp != nil || !strings.Contains(err.Error(), "invalid email or password") {
				t.Fatalf("account_type=%q = (%v, %v), want generic Unauthenticated", accountType, resp, err)
			}
			if appErr := apperror.From(err); appErr.Code != apperror.CodeUnauthenticated {
				t.Fatalf("code = %s, want Unauthenticated", appErr.Code)
			}
		})
	}
}

func TestLoginReviewerRejectsResponseForAnotherEmail(t *testing.T) {
	respPayload := reviewerTestResponse()
	respPayload.Email = "other@example.test"
	client := &reviewerAuthRPC{resp: respPayload}
	svcCtx := reviewerLoginSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
	resp, err := NewLoginReviewerLogic(context.Background(), svcCtx).LoginReviewer(&types.ReviewerLoginReq{
		Email: testReviewerEmail, Password: "reviewer-password",
	})
	if resp != nil || !strings.Contains(err.Error(), "invalid email or password") {
		t.Fatalf("mismatched response email = (%v, %v), want generic Unauthenticated", resp, err)
	}
}

func TestLoginReviewerRequiresLimiterAndMapsRPCErrorsGenerically(t *testing.T) {
	client := &reviewerAuthRPC{resp: reviewerTestResponse()}
	svcCtx := reviewerLoginSvc(client, true, nil)
	if _, err := NewLoginReviewerLogic(context.Background(), svcCtx).LoginReviewer(&types.ReviewerLoginReq{
		Email: testReviewerEmail, Password: "reviewer-password",
	}); err == nil {
		t.Fatal("missing limiter should fail closed")
	}
	if client.calls != 0 {
		t.Fatalf("missing limiter reached login RPC: calls = %d", client.calls)
	}

	cases := []struct {
		name string
		err  error
		code apperror.Code
	}{
		{"internal detail is hidden", errors.New("database exploded"), apperror.CodeUnauthenticated},
		{"grpc unauthenticated generic", status.Error(codes.Unauthenticated, "account not found: admin"), apperror.CodeUnauthenticated},
		{"grpc unavailable", status.Error(codes.Unavailable, "down"), apperror.CodeServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &reviewerAuthRPC{err: tc.err}
			ctx := reviewerLoginSvc(fake, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			resp, err := NewLoginReviewerLogic(context.Background(), ctx).LoginReviewer(&types.ReviewerLoginReq{
				Email: testReviewerEmail, Password: "reviewer-password",
			})
			if resp != nil {
				t.Fatalf("unexpected response: %+v", resp)
			}
			if appErr := apperror.From(err); appErr.Code != tc.code {
				t.Fatalf("error code = %s (%v), want %s", appErr.Code, err, tc.code)
			}
			if strings.Contains(err.Error(), "account not found") {
				t.Fatalf("upstream detail leaked: %v", err)
			}
		})
	}
}
