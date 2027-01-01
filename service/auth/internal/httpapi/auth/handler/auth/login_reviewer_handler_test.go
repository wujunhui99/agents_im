package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/service/auth/authclient"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const handlerReviewerEmail = "reviewer@example.test"

type handlerReviewAuthRPC struct {
	authclient.AdminAuth
	resp  *authpb.AuthResponse
	err   error
	calls int
	req   *authpb.LoginRequest
}

func (f *handlerReviewAuthRPC) Login(_ context.Context, in *authpb.LoginRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	f.calls++
	f.req = in
	return f.resp, f.err
}

func reviewerHandlerSvc(client authclient.AdminAuth, enabled bool, limiter svc.AdminLoginLimiter) *svc.ServiceContext {
	return &svc.ServiceContext{
		AdminAuthRPC:       client,
		ReviewLogin:        svc.ReviewLoginConfig{Enabled: enabled, Email: handlerReviewerEmail},
		ReviewLoginLimiter: limiter,
	}
}

func reviewerHandlerResponse() *authpb.AuthResponse {
	return &authpb.AuthResponse{
		UserId:       "test-1",
		PublicUserId: "hum_reviewer_public",
		Email:        handlerReviewerEmail,
		DisplayName:  "Reviewer Test",
		AccountType:  "test",
		Token:        "reviewer-token",
		ExpiresAt:    "2099-01-01T00:00:00Z",
	}
}

func reviewerLoginRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/auth/login/reviewer", strings.NewReader(`{"email":"reviewer@example.test","password":"reviewer-password","device":"web"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.7:4321"
	req.Header.Set("X-Forwarded-For", "198.51.100.5, 10.0.0.1")
	return req
}

func findResponseCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestLoginReviewerHandlerSuccessSetsSharedSessionCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	client := &handlerReviewAuthRPC{resp: reviewerHandlerResponse()}
	svcCtx := reviewerHandlerSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
	rec := httptest.NewRecorder()
	LoginReviewerHandler(svcCtx).ServeHTTP(rec, reviewerLoginRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
		Data struct {
			Token       string `json:"token"`
			AccountType string `json:"account_type"`
			UserID      string `json:"user_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Code != "OK" || body.Data.Token != "reviewer-token" || body.Data.AccountType != "test" || body.Data.UserID != "hum_reviewer_public" {
		t.Fatalf("unexpected response body: %+v", body)
	}
	if client.calls != 1 || client.req.GetEmail() != handlerReviewerEmail || client.req.GetPassword() != "reviewer-password" || client.req.GetLoginIp() != "198.51.100.5" || client.req.GetDevice() != "web" {
		t.Fatalf("unexpected RPC request: calls=%d req=%+v", client.calls, client.req)
	}

	cookies := rec.Result().Cookies()
	sessionCookie := findResponseCookie(cookies, gatewayauth.HumanSessionCookieName)
	if sessionCookie == nil || sessionCookie.Value != "reviewer-token" {
		t.Fatalf("shared session cookie = %+v", sessionCookie)
	}
	if !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.Path != "/" || sessionCookie.Domain != "" || sessionCookie.MaxAge <= 0 {
		t.Fatalf("session cookie attributes = %+v", sessionCookie)
	}
	expectedExpiry, err := time.Parse(time.RFC3339, "2099-01-01T00:00:00Z")
	if err != nil {
		t.Fatalf("parse expected expiry: %v", err)
	}
	if !sessionCookie.Expires.Equal(expectedExpiry) {
		t.Fatalf("session cookie expires = %v, want %v (same TTL as email-code login)", sessionCookie.Expires, expectedExpiry)
	}
	hintCookie := findResponseCookie(cookies, gatewayauth.HumanSessionHintCookieName)
	if hintCookie == nil || hintCookie.Value != "1" || hintCookie.HttpOnly {
		t.Fatalf("SSO hint cookie = %+v", hintCookie)
	}
	if strings.Contains(rec.Body.String(), "reviewer-password") {
		t.Fatal("response body must not contain the password")
	}
}

func TestLoginReviewerHandlerNonSharedDeviceDoesNotSetSharedCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "agtim.io")
	for _, device := range []string{"console", ""} {
		t.Run("device_"+device, func(t *testing.T) {
			client := &handlerReviewAuthRPC{resp: reviewerHandlerResponse()}
			svcCtx := reviewerHandlerSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			body := `{"email":"reviewer@example.test","password":"reviewer-password"}`
			if device != "" {
				body = `{"email":"reviewer@example.test","password":"reviewer-password","device":"` + device + `"}`
			}
			req := httptest.NewRequest(http.MethodPost, "/auth/login/reviewer", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "203.0.113.7:4321"
			req.Header.Set("X-Forwarded-For", "198.51.100.5, 10.0.0.1")
			rec := httptest.NewRecorder()
			LoginReviewerHandler(svcCtx).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if client.req.GetDevice() != device {
				t.Fatalf("rpc device = %q, want %q", client.req.GetDevice(), device)
			}
			if cookies := rec.Result().Cookies(); len(cookies) != 0 {
				t.Fatalf("non-shared device %q set cookies: %+v", device, cookies)
			}
		})
	}
}

func TestLoginReviewerHandlerDisabledAndEmailMismatchAreGenericAndSetNoCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	cases := []struct {
		name    string
		enabled bool
		email   string
	}{
		{name: "disabled", enabled: false, email: handlerReviewerEmail},
		{name: "email mismatch", enabled: true, email: "other@example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &handlerReviewAuthRPC{resp: reviewerHandlerResponse()}
			svcCtx := reviewerHandlerSvc(client, tc.enabled, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			req := reviewerLoginRequest()
			if tc.email != handlerReviewerEmail {
				req = httptest.NewRequest(http.MethodPost, "/auth/login/reviewer", strings.NewReader(`{"email":"other@example.test","password":"reviewer-password"}`))
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			LoginReviewerHandler(svcCtx).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d body=%s, want 401", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "invalid email or password") {
				t.Fatalf("body = %s, want generic auth error", rec.Body.String())
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatalf("rejected review login set cookies: %+v", rec.Result().Cookies())
			}
			if client.calls != 0 {
				t.Fatalf("rejected review login reached RPC: calls=%d", client.calls)
			}
		})
	}
}

func TestLoginReviewerHandlerRejectsAdminOrNonTestResponseWithoutCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	for _, accountType := range []string{"admin", "user", "agent", ""} {
		t.Run("account_type_"+accountType, func(t *testing.T) {
			respPayload := reviewerHandlerResponse()
			respPayload.AccountType = accountType
			client := &handlerReviewAuthRPC{resp: respPayload}
			svcCtx := reviewerHandlerSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
			rec := httptest.NewRecorder()
			LoginReviewerHandler(svcCtx).ServeHTTP(rec, reviewerLoginRequest())

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d body=%s, want 401", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "reviewer-token") || strings.Contains(rec.Body.String(), "admin") {
				t.Fatalf("non-test response leaked into body: %s", rec.Body.String())
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatalf("non-test response set cookies: %+v", rec.Result().Cookies())
			}
		})
	}
}

func TestLoginReviewerHandlerRPCErrorIsGenericAndSetsNoCookie(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	client := &handlerReviewAuthRPC{err: status.Error(codes.Unauthenticated, "account is admin")}
	svcCtx := reviewerHandlerSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(svc.ReviewLoginLimit, svc.ReviewLoginWindow))
	rec := httptest.NewRecorder()
	LoginReviewerHandler(svcCtx).ServeHTTP(rec, reviewerLoginRequest())

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%s, want 401", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "account is admin") {
		t.Fatalf("upstream message leaked: %s", rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("failed review login set cookies: %+v", rec.Result().Cookies())
	}
}

func TestLoginReviewerHandlerRateLimitsRepeatedAttempts(t *testing.T) {
	t.Setenv("SSO_COOKIE_DOMAIN", "")
	client := &handlerReviewAuthRPC{err: status.Error(codes.Unauthenticated, "invalid email or password")}
	svcCtx := reviewerHandlerSvc(client, true, svc.NewFixedWindowAdminLoginLimiter(1, time.Minute))
	handler := LoginReviewerHandler(svcCtx)

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, reviewerLoginRequest())
	if first.Code != http.StatusUnauthorized {
		t.Fatalf("first status = %d body=%s, want 401", first.Code, first.Body.String())
	}
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, reviewerLoginRequest())
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d body=%s, want 429", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), "too many login attempts") {
		t.Fatalf("second body = %s, want rate limit message", second.Body.String())
	}
	if len(second.Result().Cookies()) != 0 {
		t.Fatalf("rate-limited review login set cookies: %+v", second.Result().Cookies())
	}
	if client.calls != 1 {
		t.Fatalf("rate-limited attempt reached RPC: calls=%d", client.calls)
	}
}
