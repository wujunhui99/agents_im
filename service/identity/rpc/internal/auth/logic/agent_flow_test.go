package logic

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"
	mailpb "github.com/wujunhui99/agents_im_protocol/mail/v1"

	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// --- agent-specific fakes ---

type agentCredentialStore struct {
	model.AgentCredentialsModel
	byAccount map[string]*model.AgentCredential
}

func newAgentCredentialStore() *agentCredentialStore {
	return &agentCredentialStore{byAccount: map[string]*model.AgentCredential{}}
}

func (s *agentCredentialStore) UpsertCredential(_ context.Context, accountID, clientID, secretHash, scopes string) error {
	s.byAccount[accountID] = &model.AgentCredential{ClientID: clientID, AccountID: accountID, SecretHash: secretHash, Scopes: scopes}
	return nil
}

func (s *agentCredentialStore) RotateCredential(_ context.Context, accountID, secretHash, scopes string) (*model.AgentCredential, error) {
	cred, ok := s.byAccount[accountID]
	if !ok {
		return nil, model.ErrNotFound
	}
	cred.SecretHash = secretHash
	cred.Scopes = scopes
	cred.RevokedAt = sql.NullTime{}
	return cred, nil
}

func (s *agentCredentialStore) RevokeCredential(_ context.Context, accountID string) (bool, error) {
	cred, ok := s.byAccount[accountID]
	if !ok || cred.RevokedAt.Valid {
		return false, nil
	}
	cred.RevokedAt = sql.NullTime{Time: time.Now(), Valid: true}
	return true, nil
}

func (s *agentCredentialStore) FindActiveByAccountID(_ context.Context, accountID string) (*model.AgentCredential, error) {
	cred, ok := s.byAccount[accountID]
	if !ok || cred.RevokedAt.Valid {
		return nil, model.ErrNotFound
	}
	return cred, nil
}

type agentCredentialsStub struct {
	model.AuthCredentialsModel
	existing  map[string]model.CredentialAuth
	inserted  map[string]model.CredentialAuth
	emailUsed map[string]bool
}

func newAgentCredentialsStub() *agentCredentialsStub {
	return &agentCredentialsStub{existing: map[string]model.CredentialAuth{}, inserted: map[string]model.CredentialAuth{}, emailUsed: map[string]bool{}}
}

func (s *agentCredentialsStub) FindAuthByEmailAndKind(_ context.Context, email string, _ sharemodel.AccountKind) (*model.CredentialAuth, error) {
	cred, ok := s.existing[email]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &cred, nil
}

func (s *agentCredentialsStub) EmailExistsByKind(_ context.Context, email string, _ sharemodel.AccountKind) (bool, error) {
	return s.emailUsed[email], nil
}

func (s *agentCredentialsStub) InsertCredential(_ context.Context, accountID, passwordHash string, passwordAlgo int64) error {
	s.inserted[accountID] = model.CredentialAuth{AccountID: accountID, PasswordHash: passwordHash, PasswordAlgo: passwordAlgo}
	return nil
}

type directoryStub struct {
	userclient.AccountDirectory
	byEmail map[string]*userclient.UserEntity
}

func (s *directoryStub) GetAccountByEmail(_ context.Context, in *userclient.GetAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	user, ok := s.byEmail[in.GetEmail()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

func (s *directoryStub) SetAccountEmailVerified(_ context.Context, in *userclient.SetAccountEmailVerifiedRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	user, ok := s.byEmail[in.GetEmail()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	_ = in
	return &userclient.UserResponse{User: user}, nil
}

type mailerStub struct {
	mailclientMail
	sent []*mailpb.SendTemplateEmailRequest
}

// mailclientMail keeps the embedded interface nil; only SendTemplateEmail is used.
type mailclientMail = interface {
	SendTemplateEmail(context.Context, *mailpb.SendTemplateEmailRequest, ...grpc.CallOption) (*mailpb.SendTemplateEmailResponse, error)
}

func (s *mailerStub) SendTemplateEmail(_ context.Context, in *mailpb.SendTemplateEmailRequest, _ ...grpc.CallOption) (*mailpb.SendTemplateEmailResponse, error) {
	s.sent = append(s.sent, in)
	return new(mailpb.SendTemplateEmailResponse), nil
}

type accountsGuardStub struct {
	types map[string]int64
}

func (s *accountsGuardStub) FindAccountTypeByID(_ context.Context, accountID string) (int64, error) {
	accountType, ok := s.types[accountID]
	if !ok {
		return 0, errors.New("account not found")
	}
	return accountType, nil
}

func agentSvc(creds *agentCredentialsStub, users *stubUserRPC, agentCreds *agentCredentialStore) *svc.ServiceContext {
	return &svc.ServiceContext{
		Tokens:             token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:           &testSessionStore{active: map[string]string{}},
		Users:              users,
		Accounts:           &directoryStub{byEmail: map[string]*userclient.UserEntity{}},
		Credentials:        creds,
		EmailVerifications: &stubEmailVerifications{},
		AgentCredentials:   agentCreds,
		AccountsGuard:      &accountsGuardStub{types: map[string]int64{}},
		AgentSuspension:    &agentSuspensionStub{suspended: map[string]bool{}},
		Mailer:             &mailerStub{},
	}
}

func TestAgentLoginRejectsUnverifiedEmail(t *testing.T) {
	creds := newAgentCredentialsStub()
	creds.existing["agent@example.test"] = model.CredentialAuth{
		AccountID:    "1001",
		PasswordHash: mustBcrypt(t, "correct-horse"),
		PasswordAlgo: model.PasswordAlgoBcrypt,
		AccountType:  sharemodel.AccountTypeDBAgent,
		// EmailVerifiedAt invalid = 未验证。
	}
	svcCtx := agentSvc(creds, &stubUserRPC{}, newAgentCredentialStore())

	_, err := NewLoginAgentLogic(context.Background(), svcCtx).LoginAgent(&auth.LoginRequest{
		Email: "agent@example.test", Password: "correct-horse", Device: "web",
	})
	if codeOf(err) != codes.Unauthenticated {
		t.Fatalf("unverified login code = %v, want Unauthenticated", codeOf(err))
	}
	if status.Convert(err).Message() != "email is not verified" {
		t.Fatalf("message = %q, want email is not verified", status.Convert(err).Message())
	}
}

func TestAgentLoginIssuesTokenWithAgentType(t *testing.T) {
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
	svcCtx := agentSvc(creds, users, newAgentCredentialStore())

	resp, err := NewLoginAgentLogic(context.Background(), svcCtx).LoginAgent(&auth.LoginRequest{
		Email: "agent@example.test", Password: "correct-horse", Device: "web",
	})
	if err != nil {
		t.Fatalf("LoginAgent: %v", err)
	}
	if resp.GetAccountType() != "agent" {
		t.Fatalf("account_type = %q, want agent", resp.GetAccountType())
	}
	claims, err := svcCtx.Tokens.Parse(resp.GetToken())
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.Kind() != "agent" {
		t.Fatalf("token typ = %q, want agent", claims.Kind())
	}
}

func TestRegisterAgentReturnsSecretOnceAndStoresHash(t *testing.T) {
	creds := newAgentCredentialsStub()
	users := &stubUserRPC{created: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "1002", PublicUserId: "agt_BBBBBBBBBBBBBBBBBBBBBB", Email: "new-agent@example.test", AccountType: "agent",
	}}}
	agentCreds := newAgentCredentialStore()
	svcCtx := agentSvc(creds, users, agentCreds)

	resp, err := NewRegisterAgentLogic(context.Background(), svcCtx).RegisterAgent(&auth.RegisterAgentRequest{
		Email: "new-agent@example.test", Password: "correct-horse", DisplayName: "New Agent",
	})
	if err != nil {
		t.Fatalf("RegisterAgent: %v", err)
	}
	if resp.GetClientSecret() == "" || resp.GetClientId() != "agt_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("client credential missing: %+v", resp)
	}
	// RegisterAgentResponse 故意没有 token 字段：验证前不签发。
	stored := agentCreds.byAccount["1002"]
	if stored == nil || stored.SecretHash == resp.GetClientSecret() {
		t.Fatal("client secret must be stored hashed, not plaintext")
	}
	if bcrypt.CompareHashAndPassword([]byte(stored.SecretHash), []byte(resp.GetClientSecret())) != nil {
		t.Fatal("stored hash does not match the returned secret")
	}
	if resp.GetEmailVerified() {
		t.Fatal("new agent must start unverified")
	}
}

func TestAgentCredentialRotateAndRevoke(t *testing.T) {
	agentCreds := newAgentCredentialStore()
	agentCreds.byAccount["1001"] = &model.AgentCredential{ClientID: "agt_AAAAAAAAAAAAAAAAAAAAAA", AccountID: "1001", SecretHash: "old-hash", Scopes: "mcp:message.read"}
	users := &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "1001", PublicUserId: "agt_AAAAAAAAAAAAAAAAAAAAAA", AccountType: "agent",
	}}}
	svcCtx := agentSvc(newAgentCredentialsStub(), users, agentCreds)
	svcCtx.AccountsGuard = &accountsGuardStub{types: map[string]int64{"1001": sharemodel.AccountTypeDBAgent}}

	rotate := NewRotateAgentCredentialLogic(context.Background(), svcCtx)
	resp, err := rotate.RotateAgentCredential(&auth.RotateAgentCredentialRequest{ActorId: "1001"})
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if resp.GetClientSecret() == "" || agentCreds.byAccount["1001"].SecretHash == "old-hash" {
		t.Fatal("rotate did not replace the stored secret")
	}
	if bcrypt.CompareHashAndPassword([]byte(agentCreds.byAccount["1001"].SecretHash), []byte(resp.GetClientSecret())) != nil {
		t.Fatal("rotated secret hash mismatch")
	}

	revoke := NewRevokeAgentCredentialLogic(context.Background(), svcCtx)
	revoked, err := revoke.RevokeAgentCredential(&auth.RevokeAgentCredentialRequest{ActorId: "1001"})
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if !revoked.GetRevoked() {
		t.Fatal("credential should be revoked")
	}
	if !agentCreds.byAccount["1001"].RevokedAt.Valid {
		t.Fatal("revoked_at was not set")
	}
}

func TestAgentCannotRotateAnotherAgentCredential(t *testing.T) {
	agentCreds := newAgentCredentialStore()
	agentCreds.byAccount["target"] = &model.AgentCredential{ClientID: "agt_T", AccountID: "target", SecretHash: "hash"}
	users := &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "target", PublicUserId: "agt_T", AccountType: "agent",
	}}}
	svcCtx := agentSvc(newAgentCredentialsStub(), users, agentCreds)
	svcCtx.AccountsGuard = &accountsGuardStub{types: map[string]int64{
		"attacker": sharemodel.AccountTypeDBAgent,
		"target":   sharemodel.AccountTypeDBAgent,
	}}
	_, err := NewRotateAgentCredentialLogic(context.Background(), svcCtx).RotateAgentCredential(&auth.RotateAgentCredentialRequest{
		ActorId: "attacker", AccountId: "target",
	})
	if codeOf(err) != codes.PermissionDenied {
		t.Fatalf("cross-agent rotate code = %v, want PermissionDenied", codeOf(err))
	}
}
