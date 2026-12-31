package logic

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc/codes"
)

type adminCredentialStub struct {
	model.AuthCredentialsModel
	byEmail  map[string]model.CredentialAuth
	upserted map[string]model.CredentialAuth
}

func newAdminCredentialStub() *adminCredentialStub {
	return &adminCredentialStub{byEmail: map[string]model.CredentialAuth{}, upserted: map[string]model.CredentialAuth{}}
}

func (s *adminCredentialStub) FindAuthByEmailAndKind(_ context.Context, email string, _ sharemodel.AccountKind) (*model.CredentialAuth, error) {
	cred, ok := s.byEmail[email]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &cred, nil
}

func (s *adminCredentialStub) UpsertPassword(_ context.Context, accountID, passwordHash string, passwordAlgo int64) (bool, error) {
	_, existed := s.upserted[accountID]
	s.upserted[accountID] = model.CredentialAuth{AccountID: accountID, PasswordHash: passwordHash, PasswordAlgo: passwordAlgo}
	return !existed, nil
}

type adminAccountsGuardStub struct {
	model.AccountsGuardModel
	byID map[string]int64
}

func (s *adminAccountsGuardStub) FindAccountTypeByID(_ context.Context, accountID string) (int64, error) {
	accountType, ok := s.byID[accountID]
	if !ok {
		return 0, model.ErrNotFound
	}
	return accountType, nil
}

func newAdminLoginSvc(creds *adminCredentialStub, user *userclient.UserEntity) *svc.ServiceContext {
	return &svc.ServiceContext{
		Tokens:      token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:    &testSessionStore{active: map[string]string{}},
		Users:       &stubUserRPC{byID: &userclient.UserResponse{User: user}},
		Credentials: creds,
	}
}

func adminCredential(t *testing.T, accountID, email, password string) model.CredentialAuth {
	t.Helper()
	return model.CredentialAuth{
		AccountID:    accountID,
		PasswordHash: mustBcrypt(t, password),
		PasswordAlgo: model.PasswordAlgoBcrypt,
		AccountType:  sharemodel.AccountTypeDBAdmin,
	}
}

func TestLoginAdminIssuesTokenForAdmin(t *testing.T) {
	creds := newAdminCredentialStub()
	creds.byEmail["admin@agenticim.xyz"] = adminCredential(t, "admin-1", "admin@agenticim.xyz", "correct-horse")
	svcCtx := newAdminLoginSvc(creds, &userclient.UserEntity{
		UserId: "admin-1", Email: "admin@agenticim.xyz", DisplayName: "Admin", AccountType: "admin",
	})

	resp, err := NewLoginAdminLogic(context.Background(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: "  Admin@AgenticIM.xyz ", Password: "correct-horse", Device: "console",
	})
	if err != nil {
		t.Fatalf("LoginAdmin: %v", err)
	}
	if resp.GetToken() == "" || resp.GetAccountType() != "admin" || resp.GetEmail() != "admin@agenticim.xyz" {
		t.Fatalf("unexpected admin login response: %+v", resp)
	}
	if _, ok := svcCtx.Sessions.(*testSessionStore).active["admin-1\x00console"]; !ok {
		t.Fatal("admin login did not create an active console session")
	}
}

func TestLoginAdminRejectsNonAdminAccounts(t *testing.T) {
	for _, accountType := range []int64{sharemodel.AccountTypeDBUser, sharemodel.AccountTypeDBTest, sharemodel.AccountTypeDBAgent} {
		creds := newAdminCredentialStub()
		cred := adminCredential(t, "acct-1", "alice@example.test", "correct-horse")
		cred.AccountType = accountType
		creds.byEmail["alice@example.test"] = cred
		svcCtx := newAdminLoginSvc(creds, &userclient.UserEntity{
			UserId: "acct-1", Email: "alice@example.test", AccountType: "user",
		})
		resp, err := NewLoginAdminLogic(context.Background(), svcCtx).LoginAdmin(&auth.LoginRequest{
			Email: "alice@example.test", Password: "correct-horse",
		})
		if resp != nil || codeOf(err) != codes.Unauthenticated {
			t.Fatalf("account_type=%d login = (%v, %v), want Unauthenticated", accountType, resp, codeOf(err))
		}
	}
}

func TestLoginAdminUsesGenericFailureForBadInput(t *testing.T) {
	creds := newAdminCredentialStub()
	creds.byEmail["admin@agenticim.xyz"] = adminCredential(t, "admin-1", "admin@agenticim.xyz", "correct-horse")
	svcCtx := newAdminLoginSvc(creds, &userclient.UserEntity{
		UserId: "admin-1", Email: "admin@agenticim.xyz", AccountType: "admin",
	})
	logic := NewLoginAdminLogic(context.Background(), svcCtx)
	cases := []*auth.LoginRequest{
		{Email: "admin@agenticim.xyz", Password: "wrong-password"},
		{Email: "missing@example.test", Password: "correct-horse"},
		{Email: "not-an-email", Password: "correct-horse"},
		{Email: "admin@agenticim.xyz", Password: "short"},
	}
	for _, req := range cases {
		resp, err := logic.LoginAdmin(req)
		if resp != nil || codeOf(err) != codes.Unauthenticated {
			t.Fatalf("bad login (%+v) = (%v, %v), want Unauthenticated", req, resp, codeOf(err))
		}
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("failed logins must not create sessions")
	}
}

func TestEnsureAdminCredentialUpsertsPasswordForAdmin(t *testing.T) {
	creds := newAdminCredentialStub()
	svcCtx := &svc.ServiceContext{
		Credentials:   creds,
		AccountsGuard: &adminAccountsGuardStub{byID: map[string]int64{"admin-1": model.AccountTypeDBAdmin}},
	}
	resp, err := NewEnsureAdminCredentialLogic(context.Background(), svcCtx).EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{
		UserId: "admin-1", Password: "correct-horse",
	})
	if err != nil {
		t.Fatalf("EnsureAdminCredential: %v", err)
	}
	if !resp.GetCreated() {
		t.Fatal("first credential ensure should report created")
	}
	stored := creds.upserted["admin-1"]
	if stored.PasswordAlgo != model.PasswordAlgoBcrypt || bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("correct-horse")) != nil {
		t.Fatalf("stored credential is not a bcrypt hash of the configured password: %+v", stored)
	}

	// A second ensure updates the existing credential (the configured secret is authoritative).
	second, err := NewEnsureAdminCredentialLogic(context.Background(), svcCtx).EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{
		UserId: "admin-1", Password: "rotated-horse",
	})
	if err != nil {
		t.Fatalf("EnsureAdminCredential rotate: %v", err)
	}
	if second.GetCreated() {
		t.Fatal("rotating an existing credential must not report created")
	}
	if bcrypt.CompareHashAndPassword([]byte(creds.upserted["admin-1"].PasswordHash), []byte("rotated-horse")) != nil {
		t.Fatal("password credential was not rotated")
	}
}

func TestEnsureAdminCredentialRejectsNonAdminAndMissingAccount(t *testing.T) {
	creds := newAdminCredentialStub()
	guard := &adminAccountsGuardStub{byID: map[string]int64{
		"admin-1": model.AccountTypeDBAdmin,
		"user-1":  sharemodel.AccountTypeDBUser,
	}}
	svcCtx := &svc.ServiceContext{Credentials: creds, AccountsGuard: guard}
	logic := NewEnsureAdminCredentialLogic(context.Background(), svcCtx)

	if _, err := logic.EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{UserId: "user-1", Password: "correct-horse"}); codeOf(err) != codes.PermissionDenied {
		t.Fatalf("non-admin ensure = %v, want PermissionDenied", codeOf(err))
	}
	if _, err := logic.EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{UserId: "missing", Password: "correct-horse"}); codeOf(err) != codes.NotFound {
		t.Fatalf("missing account ensure = %v, want NotFound", codeOf(err))
	}
	if _, err := logic.EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{UserId: "admin-1", Password: "short"}); codeOf(err) != codes.InvalidArgument {
		t.Fatalf("short password ensure = %v, want InvalidArgument", codeOf(err))
	}
	if _, err := logic.EnsureAdminCredential(&auth.EnsureAdminCredentialRequest{UserId: " ", Password: "correct-horse"}); codeOf(err) != codes.InvalidArgument {
		t.Fatalf("missing user_id ensure = %v, want InvalidArgument", codeOf(err))
	}
	if len(creds.upserted) != 0 {
		t.Fatal("rejected ensure calls must not write credentials")
	}
}
