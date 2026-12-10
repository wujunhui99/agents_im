package logic

import (
	"context"
	"errors"
	"strings"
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
	"google.golang.org/grpc/status"
)

// changePasswordCredentials implements the two model methods the change-password
// flow touches: UpsertPassword (write) and FindAuthByEmail (verify the new
// password through the normal login path).
type changePasswordCredentials struct {
	model.AuthCredentialsModel
	rows    map[string]*fakeCredentialRow
	byEmail map[string]string
}

func newChangePasswordCredentials() *changePasswordCredentials {
	return &changePasswordCredentials{
		rows:    map[string]*fakeCredentialRow{},
		byEmail: map[string]string{},
	}
}

func (m *changePasswordCredentials) UpsertPassword(_ context.Context, accountID string, passwordHash string, passwordAlgo int64) (bool, error) {
	_, existed := m.rows[accountID]
	m.rows[accountID] = &fakeCredentialRow{hash: passwordHash, algo: passwordAlgo}
	return !existed, nil
}

func (m *changePasswordCredentials) FindAuthByEmail(_ context.Context, email string) (*model.CredentialAuth, error) {
	accountID, ok := m.byEmail[email]
	if !ok {
		return nil, model.ErrNotFound
	}
	row, ok := m.rows[accountID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.CredentialAuth{
		AccountID:    accountID,
		PasswordHash: row.hash,
		PasswordAlgo: row.algo,
		AccountType:  sharemodel.AccountTypeDBUser,
	}, nil
}

func newChangePasswordTestSvc(t *testing.T, creds *changePasswordCredentials, guard *fakeAccountsGuard) *svc.ServiceContext {
	t.Helper()
	return &svc.ServiceContext{
		Tokens:        token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:      &testSessionStore{active: map[string]string{}},
		Users:         &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "acct-1", PublicUserId: "usr_public_1", Email: "alice@example.test", DisplayName: "Alice", AccountType: "user"}}},
		Credentials:   creds,
		AccountsGuard: guard,
	}
}

func TestChangePasswordUpdatesHashAndKeepsCurrentSession(t *testing.T) {
	creds := newChangePasswordCredentials()
	creds.rows["acct-1"] = &fakeCredentialRow{hash: mustBcrypt(t, "old-password-1"), algo: passwordAlgoDBBcrypt}
	creds.byEmail["alice@example.test"] = "acct-1"
	guard := &fakeAccountsGuard{types: map[string]int64{"acct-1": sharemodel.AccountTypeDBUser}}
	svcCtx := newChangePasswordTestSvc(t, creds, guard)

	login := NewLoginLogic(context.Background(), svcCtx)
	oldLogin, err := login.Login(&auth.LoginRequest{Email: "alice@example.test", Password: "old-password-1", Device: "web"})
	if err != nil {
		t.Fatalf("login with old password before change: %v", err)
	}

	resp, err := NewChangePasswordLogic(context.Background(), svcCtx).ChangePassword(&auth.ChangePasswordRequest{
		AccountId: "acct-1",
		Password:  "new-password-2",
	})
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if !resp.GetChanged() {
		t.Fatal("ChangePassword did not report changed")
	}

	row := creds.rows["acct-1"]
	if row == nil || row.algo != passwordAlgoDBBcrypt {
		t.Fatalf("credential row not updated as bcrypt: %+v", row)
	}
	if bcrypt.CompareHashAndPassword([]byte(row.hash), []byte("new-password-2")) != nil {
		t.Fatal("stored hash does not verify the new password")
	}
	if bcrypt.CompareHashAndPassword([]byte(row.hash), []byte("old-password-1")) == nil {
		t.Fatal("old password still verifies after change")
	}

	// 当前请求的 JWT/会话不被密码更新踢掉（必须在重新登录之前断言：单设备
	// 会话会被同 device 的新登录替换，那是既有语义，不是密码更新导致的）。
	if _, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: oldLogin.GetToken()}); err != nil {
		t.Fatalf("current session was invalidated by password change: %v", err)
	}

	// 新密码可登录；旧密码失效（统一 Unauthenticated，不暴露原因）。
	if _, err := login.Login(&auth.LoginRequest{Email: "alice@example.test", Password: "new-password-2", Device: "web"}); err != nil {
		t.Fatalf("login with new password: %v", err)
	}
	if _, err := login.Login(&auth.LoginRequest{Email: "alice@example.test", Password: "old-password-1", Device: "web"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("login with old password code = %v, want Unauthenticated", status.Code(err))
	}
}

func TestChangePasswordRejectsAgentAccount(t *testing.T) {
	creds := newChangePasswordCredentials()
	creds.rows["agent-1"] = &fakeCredentialRow{hash: mustBcrypt(t, "agent-password-1"), algo: passwordAlgoDBBcrypt}
	guard := &fakeAccountsGuard{types: map[string]int64{"agent-1": sharemodel.AccountTypeDBAgent}}
	svcCtx := newChangePasswordTestSvc(t, creds, guard)

	_, err := NewChangePasswordLogic(context.Background(), svcCtx).ChangePassword(&auth.ChangePasswordRequest{
		AccountId: "agent-1",
		Password:  "attacker-password",
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("agent account code = %v, want PermissionDenied", status.Code(err))
	}
	if bcrypt.CompareHashAndPassword([]byte(creds.rows["agent-1"].hash), []byte("agent-password-1")) != nil {
		t.Fatal("agent credential must not be modified")
	}
}

func TestChangePasswordRejectsShortPassword(t *testing.T) {
	creds := newChangePasswordCredentials()
	guard := &fakeAccountsGuard{types: map[string]int64{"acct-1": sharemodel.AccountTypeDBUser}}
	svcCtx := newChangePasswordTestSvc(t, creds, guard)

	_, err := NewChangePasswordLogic(context.Background(), svcCtx).ChangePassword(&auth.ChangePasswordRequest{
		AccountId: "acct-1",
		Password:  "short",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("short password code = %v, want InvalidArgument", status.Code(err))
	}
	if len(creds.rows) != 0 {
		t.Fatal("no credential should be written for a rejected password")
	}
}

// 未知账号与 Agent 账号必须返回同一错误，避免经重置密码接口枚举账号。
func TestChangePasswordDoesNotLeakUnknownOrDisallowedAccount(t *testing.T) {
	creds := newChangePasswordCredentials()
	guard := &fakeAccountsGuard{types: map[string]int64{"agent-1": sharemodel.AccountTypeDBAgent}}
	svcCtx := newChangePasswordTestSvc(t, creds, guard)
	logic := NewChangePasswordLogic(context.Background(), svcCtx)

	_, agentErr := logic.ChangePassword(&auth.ChangePasswordRequest{AccountId: "agent-1", Password: "some-password-1"})
	_, ghostErr := logic.ChangePassword(&auth.ChangePasswordRequest{AccountId: "ghost-account", Password: "some-password-1"})
	if status.Code(agentErr) != codes.PermissionDenied || status.Code(ghostErr) != codes.PermissionDenied {
		t.Fatalf("codes = agent %v ghost %v, want both PermissionDenied", status.Code(agentErr), status.Code(ghostErr))
	}
	if status.Convert(agentErr).Message() != status.Convert(ghostErr).Message() {
		t.Fatalf("messages differ: agent %q ghost %q", status.Convert(agentErr).Message(), status.Convert(ghostErr).Message())
	}
	if len(creds.rows) != 0 {
		t.Fatal("no credential should be written for unknown/disallowed accounts")
	}
}

func TestChangePasswordRequiresAccountID(t *testing.T) {
	creds := newChangePasswordCredentials()
	svcCtx := newChangePasswordTestSvc(t, creds, &fakeAccountsGuard{types: map[string]int64{}})

	_, err := NewChangePasswordLogic(context.Background(), svcCtx).ChangePassword(&auth.ChangePasswordRequest{
		AccountId: "   ",
		Password:  "some-password-1",
	})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing account id code = %v, want Unauthenticated", status.Code(err))
	}
}

// 任何错误文案都不得回显用户提交的密码明文。
func TestChangePasswordErrorsDoNotLeakPassword(t *testing.T) {
	creds := newChangePasswordCredentials()
	guard := &fakeAccountsGuard{types: map[string]int64{"acct-1": sharemodel.AccountTypeDBUser}}
	svcCtx := newChangePasswordTestSvc(t, creds, guard)
	const secret = "SuperSecret-Password-123"

	_, err := NewChangePasswordLogic(context.Background(), svcCtx).ChangePassword(&auth.ChangePasswordRequest{
		AccountId: "ghost-account",
		Password:  secret,
	})
	if err == nil {
		t.Fatal("expected error for unknown account")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(status.Convert(err).Message(), secret) {
		t.Fatalf("error leaked password: %v", err)
	}
	if errors.Is(err, model.ErrNotFound) {
		t.Fatal("unknown account must not surface ErrNotFound")
	}
}

func TestAllowsPasswordChangeAccountTypes(t *testing.T) {
	allowed := []int64{sharemodel.AccountTypeDBAdmin, sharemodel.AccountTypeDBUser, sharemodel.AccountTypeDBTest}
	for _, accountType := range allowed {
		if !allowsPasswordChange(accountType) {
			t.Fatalf("account_type %d should allow password change", accountType)
		}
	}
	if allowsPasswordChange(sharemodel.AccountTypeDBAgent) {
		t.Fatal("agent account must not allow password change")
	}
	if allowsPasswordChange(99) {
		t.Fatal("unknown account_type must not allow password change")
	}
}
