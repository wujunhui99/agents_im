package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMain(m *testing.M) {
	httpx.SetErrorHandlerCtx(response.GoZeroErrorHandlerCtx)
	os.Exit(m.Run())
}

type fakeChangePasswordRPC struct {
	authclient.PasswordAuth
	calls int
	req   *authpb.ChangePasswordRequest
	err   error
}

func (f *fakeChangePasswordRPC) ChangePassword(_ context.Context, in *authpb.ChangePasswordRequest, _ ...grpc.CallOption) (*authpb.ChangePasswordResponse, error) {
	f.calls++
	f.req = in
	if f.err != nil {
		return nil, f.err
	}
	if strings.TrimSpace(in.GetPassword()) == "" {
		return nil, status.Error(codes.InvalidArgument, "password is required")
	}
	return &authpb.ChangePasswordResponse{Changed: true}, nil
}

type allowLimiter struct {
	allowed bool
}

func (l allowLimiter) Allow(string) bool { return l.allowed }

type changePasswordBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Changed bool `json:"changed"`
	} `json:"data"`
}

func serveChangePassword(t *testing.T, svcCtx *svc.ServiceContext, body string, ctx context.Context) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/auth/password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	recorder := httptest.NewRecorder()
	ChangePasswordHandler(svcCtx).ServeHTTP(recorder, req)
	return recorder
}

func tokenContext(accountType string) context.Context {
	ctx := context.WithValue(context.Background(), ctxuser.UserIDClaim, "acct-1")
	if accountType != "" {
		ctx = context.WithValue(ctx, ctxuser.AccountTypeClaim, accountType)
	}
	return ctx
}

func decodeChangePasswordBody(t *testing.T, recorder *httptest.ResponseRecorder) changePasswordBody {
	t.Helper()
	var body changePasswordBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
	}
	return body
}

func TestChangePasswordHandlerWithoutTokenIs401(t *testing.T) {
	rpc := &fakeChangePasswordRPC{}
	recorder := serveChangePassword(t, &svc.ServiceContext{PasswordAuth: rpc}, `{"password":"new-password-1"}`, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", recorder.Code, recorder.Body.String())
	}
	if body := decodeChangePasswordBody(t, recorder); body.Code != "UNAUTHENTICATED" {
		t.Fatalf("code = %q, want UNAUTHENTICATED", body.Code)
	}
	if rpc.calls != 0 {
		t.Fatal("identity-rpc must not be called without a token")
	}
}

func TestChangePasswordHandlerSuccess(t *testing.T) {
	rpc := &fakeChangePasswordRPC{}
	recorder := serveChangePassword(t, &svc.ServiceContext{PasswordAuth: rpc}, `{"password":"new-password-1"}`, tokenContext("human"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	body := decodeChangePasswordBody(t, recorder)
	if body.Code != "OK" || !body.Data.Changed {
		t.Fatalf("unexpected body: %+v", body)
	}
	if rpc.req.GetAccountId() != "acct-1" || rpc.req.GetPassword() != "new-password-1" {
		t.Fatalf("rpc request = %+v", rpc.req)
	}
}

func TestChangePasswordHandlerMissingBodyIs400(t *testing.T) {
	rpc := &fakeChangePasswordRPC{}
	for _, body := range []string{"", `{}`} {
		recorder := serveChangePassword(t, &svc.ServiceContext{PasswordAuth: rpc}, body, tokenContext("human"))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400; body=%s", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestChangePasswordHandlerRejectsAgentToken(t *testing.T) {
	rpc := &fakeChangePasswordRPC{}
	recorder := serveChangePassword(t, &svc.ServiceContext{PasswordAuth: rpc}, `{"password":"new-password-1"}`, tokenContext("agent"))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", recorder.Code, recorder.Body.String())
	}
	if rpc.calls != 0 {
		t.Fatal("agent token must not reach identity-rpc")
	}
}

func TestChangePasswordHandlerMapsRPCErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{name: "password invalid", err: status.Error(codes.InvalidArgument, "password must be 8 to 128 characters"), want: http.StatusBadRequest, code: "INVALID_ARGUMENT"},
		{name: "account forbidden", err: status.Error(codes.PermissionDenied, "password change is not allowed for this account"), want: http.StatusForbidden, code: "FORBIDDEN"},
		{name: "account not found", err: status.Error(codes.NotFound, "account not found"), want: http.StatusNotFound, code: "NOT_FOUND"},
		{name: "rate limited", err: status.Error(codes.ResourceExhausted, "slow down"), want: http.StatusTooManyRequests, code: "RATE_LIMITED"},
		{name: "internal", err: status.Error(codes.Internal, "boom"), want: http.StatusInternalServerError, code: "INTERNAL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &fakeChangePasswordRPC{err: tc.err}
			recorder := serveChangePassword(t, &svc.ServiceContext{PasswordAuth: rpc}, `{"password":"new-password-1"}`, tokenContext("human"))
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.want, recorder.Body.String())
			}
			if body := decodeChangePasswordBody(t, recorder); body.Code != tc.code {
				t.Fatalf("code = %q, want %q", body.Code, tc.code)
			}
		})
	}
}

func TestChangePasswordHandlerPerAccountRateLimit(t *testing.T) {
	rpc := &fakeChangePasswordRPC{}
	svcCtx := &svc.ServiceContext{
		PasswordAuth:          rpc,
		PasswordChangeLimiter: svc.NewFixedWindowPasswordChangeLimiter(10, time.Minute),
	}
	for i := 0; i < 10; i++ {
		recorder := serveChangePassword(t, svcCtx, `{"password":"new-password-1"}`, tokenContext("human"))
		if recorder.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d; body=%s", i+1, recorder.Code, recorder.Body.String())
		}
	}
	recorder := serveChangePassword(t, svcCtx, `{"password":"new-password-1"}`, tokenContext("human"))
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("11th attempt status = %d, want 429; body=%s", recorder.Code, recorder.Body.String())
	}
	if rpc.calls != 10 {
		t.Fatalf("rpc calls = %d, want 10 (11th blocked by limiter)", rpc.calls)
	}
}
