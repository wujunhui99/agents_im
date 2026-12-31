package auth

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	"google.golang.org/grpc"
)

func TestRegisterCallsAuthRPCAndPreservesProfileFields(t *testing.T) {
	client := &recordingAuthRPC{
		authResp: &authpb.AuthResponse{
			UserId:        "usr_1",
			Identifier:    "alice",
			Email:         "alice@example.test",
			DisplayName:   "Alice",
			Name:          "Alice Liddell",
			Gender:        "female",
			BirthDate:     "1996-05-02",
			Region:        "Shanghai",
			AccountType:   "user",
			AvatarMediaId: "med_avatar_1",
			AvatarUrl:     "/media/avatars/med_avatar_1",
			Token:         "[REDACTED]",
			ExpiresAt:     "2026-05-27T00:00:00Z",
		},
	}
	svcCtx := &svc.ServiceContext{AuthRPC: client}

	resp, err := NewRegisterLogic(context.Background(), svcCtx).Register(&types.RegisterReq{
		Email:                 "alice@example.test",
		EmailVerificationCode: "[REDACTED]",
		DisplayName:           "Alice",
		Name:                  "Alice Liddell",
		Gender:                "female",
		BirthDate:             "1996-05-02",
		Region:                "Shanghai",
	})
	if err != nil {
		t.Fatalf("Register returned error: %v", err)
	}

	if client.registerReq == nil {
		t.Fatalf("Register did not call auth RPC")
	}
	if got := client.registerReq.GetEmail(); got != "alice@example.test" {
		t.Fatalf("Register did not forward email to auth RPC: %q", got)
	}
	if got := resp.Data.Email; got != "alice@example.test" {
		t.Fatalf("Register response did not preserve email: %q", got)
	}
	if got := resp.Data.DisplayName; got != "Alice" {
		t.Fatalf("Register response did not preserve display name: %q", got)
	}
	if got := resp.Data.AvatarMediaID; got != "med_avatar_1" {
		t.Fatalf("Register response did not preserve avatar media id: %q", got)
	}
}

func TestValidateTokenCallsAuthRPC(t *testing.T) {
	client := &recordingAuthRPC{
		validateResp: &authpb.ValidateTokenResponse{
			Valid:      true,
			UserId:     "usr_1",
			Identifier: "alice",
			ExpiresAt:  "2026-05-27T00:00:00Z",
		},
	}
	svcCtx := &svc.ServiceContext{AuthRPC: client}

	resp, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&types.ValidateTokenReq{Token: "[REDACTED]"})
	if err != nil {
		t.Fatalf("ValidateToken returned error: %v", err)
	}

	if client.validateReq == nil {
		t.Fatalf("ValidateToken did not call auth RPC")
	}
	if !resp.Data.Valid || resp.Data.UserID != "usr_1" || resp.Data.Identifier != "alice" {
		t.Fatalf("unexpected validate response: %+v", resp.Data)
	}
}

type recordingAuthRPC struct {
	authclient.Auth

	registerReq      *authpb.RegisterRequest
	sendLoginReq     *authpb.LoginEmailCodeRequest
	loginWithCodeReq *authpb.LoginWithEmailCodeRequest
	adminLoginReq    *authpb.LoginRequest
	adminLoginCalls  int
	authResp         *authpb.AuthResponse
	validateReq      *authpb.ValidateTokenRequest
	validateResp     *authpb.ValidateTokenResponse
	sendLoginResp    *authpb.LoginEmailCodeResponse
}

func (c *recordingAuthRPC) Register(_ context.Context, in *authpb.RegisterRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	c.registerReq = in
	return c.authResp, nil
}

func (c *recordingAuthRPC) SendLoginEmailCode(_ context.Context, in *authpb.LoginEmailCodeRequest, _ ...grpc.CallOption) (*authpb.LoginEmailCodeResponse, error) {
	c.sendLoginReq = in
	return c.sendLoginResp, nil
}

func (c *recordingAuthRPC) LoginWithEmailCode(_ context.Context, in *authpb.LoginWithEmailCodeRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	c.loginWithCodeReq = in
	return c.authResp, nil
}

func (c *recordingAuthRPC) Login(_ context.Context, in *authpb.LoginRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	c.adminLoginReq = in
	c.adminLoginCalls++
	return c.authResp, nil
}

func (c *recordingAuthRPC) EnsureAdminCredential(_ context.Context, in *authpb.EnsureAdminCredentialRequest, _ ...grpc.CallOption) (*authpb.EnsureAdminCredentialResponse, error) {
	return &authpb.EnsureAdminCredentialResponse{UserId: in.GetUserId()}, nil
}

func (c *recordingAuthRPC) ValidateToken(_ context.Context, in *authpb.ValidateTokenRequest, _ ...grpc.CallOption) (*authpb.ValidateTokenResponse, error) {
	c.validateReq = in
	return c.validateResp, nil
}

func TestRegisterRejectsLegacyIdentifier(t *testing.T) {
	client := &recordingAuthRPC{}
	svcCtx := &svc.ServiceContext{AuthRPC: client}

	_, err := NewRegisterLogic(context.Background(), svcCtx).Register(&types.RegisterReq{
		Identifier:            "alice",
		Email:                 "alice@example.test",
		EmailVerificationCode: "123456",
	})
	if err == nil || !strings.Contains(err.Error(), "use email") {
		t.Fatalf("legacy identifier should fail with a use-email error, got %v", err)
	}
	if client.registerReq != nil {
		t.Fatal("legacy identifier must not reach auth-rpc")
	}
}

func TestSendLoginEmailCodeForwardsEmail(t *testing.T) {
	client := &recordingAuthRPC{sendLoginResp: &authpb.LoginEmailCodeResponse{
		Email:         "alice@example.test",
		ExpireMinutes: 10,
	}}
	svcCtx := &svc.ServiceContext{LoginAuthRPC: client}

	resp, err := NewSendLoginEmailCodeLogic(context.Background(), svcCtx).SendLoginEmailCode(&types.LoginEmailCodeReq{Email: "alice@example.test"})
	if err != nil {
		t.Fatalf("SendLoginEmailCode returned error: %v", err)
	}
	if client.sendLoginReq == nil || client.sendLoginReq.GetEmail() != "alice@example.test" {
		t.Fatalf("email was not forwarded to auth RPC: %+v", client.sendLoginReq)
	}
	if resp.Data.Email != "alice@example.test" || resp.Data.ExpireMinutes != 10 {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
}

func TestLoginWithEmailCodeForwardsCredentialsAndReturnsToken(t *testing.T) {
	client := &recordingAuthRPC{authResp: &authpb.AuthResponse{
		UserId:       "usr_1",
		PublicUserId: "usr_public_1",
		Email:        "alice@example.test",
		DisplayName:  "Alice",
		Token:        "[REDACTED]",
		ExpiresAt:    "2026-05-27T00:00:00Z",
	}}
	svcCtx := &svc.ServiceContext{LoginAuthRPC: client}

	resp, err := NewLoginWithEmailCodeLogic(context.Background(), svcCtx).LoginWithEmailCode(&types.LoginWithEmailCodeReq{
		Email:  "alice@example.test",
		Code:   "123456",
		Device: "web",
	})
	if err != nil {
		t.Fatalf("LoginWithEmailCode returned error: %v", err)
	}
	if client.loginWithCodeReq == nil {
		t.Fatal("LoginWithEmailCode did not call auth RPC")
	}
	if got := client.loginWithCodeReq.GetEmail(); got != "alice@example.test" {
		t.Fatalf("email = %q", got)
	}
	if got := client.loginWithCodeReq.GetCode(); got != "123456" {
		t.Fatalf("code = %q", got)
	}
	if got := client.loginWithCodeReq.GetDevice(); got != "web" {
		t.Fatalf("device = %q", got)
	}
	if resp.Data.Token != "[REDACTED]" || resp.Data.Email != "alice@example.test" {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
}

func TestLoginWithEmailCodeRequiresEmailAndCode(t *testing.T) {
	client := &recordingAuthRPC{}
	svcCtx := &svc.ServiceContext{LoginAuthRPC: client}

	if _, err := NewLoginWithEmailCodeLogic(context.Background(), svcCtx).LoginWithEmailCode(&types.LoginWithEmailCodeReq{Code: "123456"}); err == nil {
		t.Fatal("missing email should fail")
	}
	if _, err := NewLoginWithEmailCodeLogic(context.Background(), svcCtx).LoginWithEmailCode(&types.LoginWithEmailCodeReq{Email: "alice@example.test"}); err == nil {
		t.Fatal("missing code should fail")
	}
	if client.loginWithCodeReq != nil {
		t.Fatal("invalid request must not reach auth-rpc")
	}
}

func TestLoginAdminWithPasswordForwardsCredentialsAndReturnsToken(t *testing.T) {
	client := &recordingAuthRPC{authResp: &authpb.AuthResponse{
		UserId:       "usr_admin",
		PublicUserId: "hum_admin",
		Email:        "admin@agenticim.xyz",
		DisplayName:  "Admin",
		AccountType:  "admin",
		Token:        "[REDACTED]",
		ExpiresAt:    "2026-05-27T00:00:00Z",
	}}
	svcCtx := &svc.ServiceContext{
		AdminAuthRPC:      client,
		AdminLoginLimiter: svc.NewFixedWindowAdminLoginLimiter(svc.AdminLoginLimit, svc.AdminLoginWindow),
	}
	ctx := WithClientIP(context.Background(), "203.0.113.7")

	resp, err := NewLoginAdminWithPasswordLogic(ctx, svcCtx).LoginAdminWithPassword(&types.LoginReq{
		Email:    "  admin@agenticim.xyz ",
		Password: "correct-horse",
		Device:   "web",
	})
	if err != nil {
		t.Fatalf("LoginAdminWithPassword returned error: %v", err)
	}
	if client.adminLoginReq == nil {
		t.Fatal("LoginAdminWithPassword did not call the admin login RPC")
	}
	if got := client.adminLoginReq.GetEmail(); got != "admin@agenticim.xyz" {
		t.Fatalf("email = %q", got)
	}
	if got := client.adminLoginReq.GetPassword(); got != "correct-horse" {
		t.Fatalf("password = %q", got)
	}
	if got := client.adminLoginReq.GetDevice(); got != "web" {
		t.Fatalf("device = %q", got)
	}
	if got := client.adminLoginReq.GetLoginIp(); got != "203.0.113.7" {
		t.Fatalf("login ip = %q", got)
	}
	if resp.Data.Token != "[REDACTED]" || resp.Data.AccountType != "admin" {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
}

func TestLoginAdminWithPasswordRejectsMissingInputAndLegacyIdentifier(t *testing.T) {
	client := &recordingAuthRPC{}
	svcCtx := &svc.ServiceContext{
		AdminAuthRPC:      client,
		AdminLoginLimiter: svc.NewFixedWindowAdminLoginLimiter(svc.AdminLoginLimit, svc.AdminLoginWindow),
	}
	logic := NewLoginAdminWithPasswordLogic(context.Background(), svcCtx)

	if _, err := logic.LoginAdminWithPassword(&types.LoginReq{Identifier: "admin", Password: "correct-horse"}); err == nil || !strings.Contains(err.Error(), "use email") {
		t.Fatalf("legacy identifier should fail with a use-email error, got %v", err)
	}
	if _, err := logic.LoginAdminWithPassword(&types.LoginReq{Email: "admin@agenticim.xyz"}); err == nil {
		t.Fatal("missing password should fail")
	}
	if _, err := logic.LoginAdminWithPassword(&types.LoginReq{Password: "correct-horse"}); err == nil {
		t.Fatal("missing email should fail")
	}
	if client.adminLoginCalls != 0 {
		t.Fatal("invalid input must not reach the admin login RPC")
	}
}

func TestLoginAdminWithPasswordRateLimitsRepeatedAttempts(t *testing.T) {
	client := &recordingAuthRPC{authResp: &authpb.AuthResponse{Token: "[REDACTED]", AccountType: "admin"}}
	svcCtx := &svc.ServiceContext{
		AdminAuthRPC:      client,
		AdminLoginLimiter: svc.NewFixedWindowAdminLoginLimiter(1, time.Minute),
	}
	logic := NewLoginAdminWithPasswordLogic(context.Background(), svcCtx)
	req := &types.LoginReq{Email: "admin@agenticim.xyz", Password: "wrong-password"}

	if _, err := logic.LoginAdminWithPassword(req); err != nil {
		t.Fatalf("first attempt should reach the RPC: %v", err)
	}
	if _, err := logic.LoginAdminWithPassword(req); err == nil || !strings.Contains(err.Error(), "too many login attempts") {
		t.Fatalf("second attempt should be rate limited, got %v", err)
	}
	if client.adminLoginCalls != 1 {
		t.Fatalf("rate-limited attempt reached the RPC: calls = %d", client.adminLoginCalls)
	}
}

func TestLoginAdminWithPasswordRequiresLimiter(t *testing.T) {
	client := &recordingAuthRPC{}
	svcCtx := &svc.ServiceContext{AdminAuthRPC: client}

	if _, err := NewLoginAdminWithPasswordLogic(context.Background(), svcCtx).LoginAdminWithPassword(&types.LoginReq{
		Email: "admin@agenticim.xyz", Password: "correct-horse",
	}); err == nil {
		t.Fatal("missing limiter should fail closed")
	}
	if client.adminLoginCalls != 0 {
		t.Fatal("missing limiter must not call the admin login RPC")
	}
}
