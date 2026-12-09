package auth

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	"google.golang.org/grpc"
)

type recordingPasskeyRPC struct {
	loginBeginReq        *authpb.PasskeyLoginBeginRequest
	loginBeginResult     *authpb.PasskeyLoginBeginResponse
	loginBeginErr        error
	registrationBeginReq *authpb.PasskeyRegistrationBeginRequest
	registrationResult   *authpb.PasskeyRegistrationBeginResponse
	listResult           *authpb.ListPasskeysResponse
	revokeResult         *authpb.RevokePasskeyResponse
	revokeErr            error
	calls                int
}

func (r *recordingPasskeyRPC) PasskeyRegistrationBegin(_ context.Context, in *authpb.PasskeyRegistrationBeginRequest, _ ...grpc.CallOption) (*authpb.PasskeyRegistrationBeginResponse, error) {
	r.calls++
	r.registrationBeginReq = in
	return r.registrationResult, nil
}

func (r *recordingPasskeyRPC) PasskeyRegistrationFinish(_ context.Context, in *authpb.PasskeyRegistrationFinishRequest, _ ...grpc.CallOption) (*authpb.PasskeyCredentialResponse, error) {
	return &authpb.PasskeyCredentialResponse{Credential: &authpb.PasskeyCredential{Id: "pk_1", Name: in.GetName()}}, nil
}

func (r *recordingPasskeyRPC) PasskeyLoginBegin(_ context.Context, in *authpb.PasskeyLoginBeginRequest, _ ...grpc.CallOption) (*authpb.PasskeyLoginBeginResponse, error) {
	r.calls++
	r.loginBeginReq = in
	return r.loginBeginResult, r.loginBeginErr
}

func (r *recordingPasskeyRPC) PasskeyLoginFinish(_ context.Context, _ *authpb.PasskeyLoginFinishRequest, _ ...grpc.CallOption) (*authpb.AuthResponse, error) {
	return &authpb.AuthResponse{UserId: "hum_1", Token: "token", ExpiresAt: "2099-01-01T00:00:00Z"}, nil
}

func (r *recordingPasskeyRPC) ListPasskeys(_ context.Context, _ *authpb.ListPasskeysRequest, _ ...grpc.CallOption) (*authpb.ListPasskeysResponse, error) {
	return r.listResult, nil
}

func (r *recordingPasskeyRPC) RenamePasskey(_ context.Context, in *authpb.RenamePasskeyRequest, _ ...grpc.CallOption) (*authpb.PasskeyCredentialResponse, error) {
	return &authpb.PasskeyCredentialResponse{Credential: &authpb.PasskeyCredential{Id: in.GetPasskeyId(), Name: in.GetName()}}, nil
}

func (r *recordingPasskeyRPC) RevokePasskey(_ context.Context, _ *authpb.RevokePasskeyRequest, _ ...grpc.CallOption) (*authpb.RevokePasskeyResponse, error) {
	return r.revokeResult, r.revokeErr
}

func passkeyTestContext(accountID, ip string) context.Context {
	ctx := context.Background()
	if accountID != "" {
		ctx = context.WithValue(ctx, ctxuser.UserIDClaim, accountID)
	}
	return WithClientIP(ctx, ip)
}

func TestPasskeyLoginBeginUnwrapsPublicKeyAndForwardsIP(t *testing.T) {
	rpc := &recordingPasskeyRPC{
		loginBeginResult: &authpb.PasskeyLoginBeginResponse{
			CeremonyId:       "ceremony-1",
			PublicKeyJson:    `{"publicKey":{"challenge":"abc","rp":{"id":"agtim.xyz"},"userVerification":"preferred"}}`,
			ExpiresInSeconds: 300,
		},
	}
	ctx := passkeyTestContext("", "203.0.113.10")
	resp, err := NewPasskeyLoginBeginLogic(ctx, &svc.ServiceContext{PasskeyAuth: rpc}).PasskeyLoginBegin()
	if err != nil {
		t.Fatalf("begin login: %v", err)
	}
	if rpc.loginBeginReq.GetClientIp() != "203.0.113.10" {
		t.Fatalf("client ip = %q", rpc.loginBeginReq.GetClientIp())
	}
	if resp.Data.CeremonyID != "ceremony-1" || resp.Data.ExpiresIn != 300 {
		t.Fatalf("unexpected response: %+v", resp.Data)
	}
	var options map[string]any
	if err := json.Unmarshal(resp.Data.PublicKey, &options); err != nil {
		t.Fatalf("public key is not JSON: %v", err)
	}
	if _, nested := options["publicKey"]; nested {
		t.Fatalf("public_key must be unwrapped, got %s", string(resp.Data.PublicKey))
	}
	if options["challenge"] != "abc" {
		t.Fatalf("challenge missing: %s", string(resp.Data.PublicKey))
	}
}

func TestPasskeyRegistrationBeginUsesJWTAccountNotRequestBody(t *testing.T) {
	rpc := &recordingPasskeyRPC{
		registrationResult: &authpb.PasskeyRegistrationBeginResponse{
			CeremonyId:    "ceremony-2",
			PublicKeyJson: `{"publicKey":{"challenge":"xyz"}}`,
		},
	}
	ctx := passkeyTestContext("acct_alice", "203.0.113.11")
	if _, err := NewPasskeyRegistrationBeginLogic(ctx, &svc.ServiceContext{PasskeyAuth: rpc}).PasskeyRegistrationBegin(); err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	if rpc.registrationBeginReq.GetAccountId() != "acct_alice" {
		t.Fatalf("account id = %q", rpc.registrationBeginReq.GetAccountId())
	}
}

func TestPasskeyRegistrationBeginRequiresAuthentication(t *testing.T) {
	rpc := &recordingPasskeyRPC{}
	_, err := NewPasskeyRegistrationBeginLogic(passkeyTestContext("", "203.0.113.11"),
		&svc.ServiceContext{PasskeyAuth: rpc}).PasskeyRegistrationBegin()
	if err == nil || apperror.From(err).Code != apperror.CodeUnauthenticated {
		t.Fatalf("anonymous registration error = %v", err)
	}
	if rpc.calls != 0 {
		t.Fatal("anonymous registration must not call the passkey RPC")
	}
}

func TestPasskeyOptionsAreRejectedWhenMalformed(t *testing.T) {
	rpc := &recordingPasskeyRPC{
		loginBeginResult: &authpb.PasskeyLoginBeginResponse{
			CeremonyId:    "ceremony-3",
			PublicKeyJson: "not-json",
		},
	}
	_, err := NewPasskeyLoginBeginLogic(passkeyTestContext("", ""),
		&svc.ServiceContext{PasskeyAuth: rpc}).PasskeyLoginBegin()
	if err == nil {
		t.Fatal("malformed options must fail")
	}
	if apperror.From(err).Code != apperror.CodeInternal {
		t.Fatalf("malformed options code = %v", apperror.From(err).Code)
	}
}

func TestListPasskeysMapsFallbackAndEmptyLastUsed(t *testing.T) {
	rpc := &recordingPasskeyRPC{
		listResult: &authpb.ListPasskeysResponse{
			FallbackLoginAvailable: true,
			Credentials: []*authpb.PasskeyCredential{
				{Id: "pk_1", Name: "Laptop", CreatedAt: "2026-01-01T00:00:00Z", Transports: []string{"internal"}},
			},
		},
	}
	resp, err := NewListPasskeysLogic(passkeyTestContext("acct_alice", ""),
		&svc.ServiceContext{PasskeyAuth: rpc}).ListPasskeys()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !resp.Data.FallbackLoginAvailable || len(resp.Data.Credentials) != 1 {
		t.Fatalf("unexpected list: %+v", resp.Data)
	}
	if resp.Data.Credentials[0].LastUsedAt != "" || resp.Data.Credentials[0].Transports[0] != "internal" {
		t.Fatalf("unexpected credential: %+v", resp.Data.Credentials[0])
	}
}

func TestRevokePasskeyInternalErrorIsNotReportedAsSuccess(t *testing.T) {
	rpc := &recordingPasskeyRPC{revokeErr: errors.New("unused")}
	// 通过 gRPC status 还原领域码的路径由 rpcerror 单测覆盖；这里验证 BFF 把
	// 非 gRPC 的本地错误按 Internal 处理而不是伪成功。
	_, err := NewRevokePasskeyLogic(passkeyTestContext("acct_alice", ""),
		&svc.ServiceContext{PasskeyAuth: rpc}).RevokePasskey("pk_1")
	if err == nil {
		t.Fatal("revoke should fail")
	}
	if apperror.From(err).Code != apperror.CodeInternal {
		t.Fatalf("unexpected code: %v", apperror.From(err).Code)
	}
}
