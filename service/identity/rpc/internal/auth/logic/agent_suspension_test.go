package logic

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// agentSuspensionStub implements model.AgentSuspensionModel for unit tests.
type agentSuspensionStub struct {
	suspended map[string]bool
}

func (s *agentSuspensionStub) IsAgentSuspended(_ context.Context, accountRef string) (bool, error) {
	return s.suspended[accountRef], nil
}

func TestValidateTokenRejectsSuspendedOwnedAgent(t *testing.T) {
	svcCtx := newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{})
	svcCtx.AgentSuspension = &agentSuspensionStub{suspended: map[string]bool{"agt_AAAAAAAAAAAAAAAAAAAAAA": true}}
	raw, claims, err := svcCtx.Tokens.(*token.HMACTokenManager).IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject: "agt_AAAAAAAAAAAAAAAAAAAAAA", ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA", Audience: "https://mcp.example", TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("issue oauth agent token: %v", err)
	}
	if err := svcCtx.Sessions.SetActive(context.Background(), claims.UserID, claims.Device, claims.JTI, time.Hour); err != nil {
		t.Fatalf("set active: %v", err)
	}
	if _, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: raw}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("suspended ValidateToken code = %v, want Unauthenticated", status.Code(err))
	}
	if _, err := NewParseTokenLogic(context.Background(), svcCtx).ParseToken(&auth.ValidateTokenRequest{Token: raw}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("suspended ParseToken code = %v, want Unauthenticated", status.Code(err))
	}
}

func TestValidateTokenRejectsSuspendedOwnedAgentByInternalID(t *testing.T) {
	svcCtx := newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{})
	svcCtx.AgentSuspension = &agentSuspensionStub{suspended: map[string]bool{"1001": true}}
	raw, claims, err := svcCtx.Tokens.Issue("1001", "", "web", "")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	if err := svcCtx.Sessions.SetActive(context.Background(), claims.UserID, claims.Device, claims.JTI, time.Hour); err != nil {
		t.Fatalf("set active: %v", err)
	}
	_, err = NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: raw})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("suspended-by-internal-id code = %v, want Unauthenticated", status.Code(err))
	}
	if msg := status.Convert(err).Message(); msg == "" {
		t.Fatal("suspended rejection must carry an explicit message")
	}
}

func TestValidateTokenAllowsActiveOwnedAgent(t *testing.T) {
	svcCtx := newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{})
	svcCtx.AgentSuspension = &agentSuspensionStub{suspended: map[string]bool{}}
	raw, claims, err := svcCtx.Tokens.IssueForAccount("1001", "agt_AAAAAAAAAAAAAAAAAAAAAA", "", "agent", "web", "127.0.0.1")
	if err != nil {
		t.Fatalf("issue agent token: %v", err)
	}
	if err := svcCtx.Sessions.SetActive(context.Background(), claims.UserID, claims.Device, claims.JTI, time.Hour); err != nil {
		t.Fatalf("set active: %v", err)
	}
	if _, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: raw}); err != nil {
		t.Fatalf("active agent ValidateToken: %v", err)
	}
}

func TestLoginAgentRejectsSuspendedOwnedAgent(t *testing.T) {
	creds := newAgentCredentialsStub()
	creds.existing["agent@example.test"] = model.CredentialAuth{
		AccountID:       "1001",
		PasswordHash:    mustBcrypt(t, "correct-horse"),
		PasswordAlgo:    model.PasswordAlgoBcrypt,
		AccountType:     sharemodel.AccountTypeDBAgent,
		EmailVerifiedAt: sql.NullTime{Time: time.Now(), Valid: true},
	}
	users := &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "1001", PublicUserId: "agt_AAAAAAAAAAAAAAAAAAAAAA", Email: "agent@example.test", AccountType: "agent",
	}}}
	svcCtx := &svc.ServiceContext{
		Tokens:             token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:           &testSessionStore{active: map[string]string{}},
		Users:              users,
		Credentials:        creds,
		EmailVerifications: &stubEmailVerifications{},
		AgentCredentials:   newAgentCredentialStore(),
		AccountsGuard:      &accountsGuardStub{types: map[string]int64{}},
		AgentSuspension:    &agentSuspensionStub{suspended: map[string]bool{"1001": true, "agt_AAAAAAAAAAAAAAAAAAAAAA": true}},
		Mailer:             &mailerStub{},
	}
	_, err := NewLoginAgentLogic(context.Background(), svcCtx).LoginAgent(&auth.LoginRequest{
		Email: "agent@example.test", Password: "correct-horse", Device: "web",
	})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("suspended LoginAgent code = %v, want Unauthenticated", status.Code(err))
	}
	if svcCtx.Sessions.(*testSessionStore).active["1001\x00web"] != "" {
		t.Fatal("suspended LoginAgent created a session")
	}
}
