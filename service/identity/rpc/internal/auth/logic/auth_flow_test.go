package logic

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im_protocol/auth/v1"

	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// --- fakes ---

// stubCredentials 在内存里实现 AuthCredentialsModel 的登录/注册查询，其余方法 nil-panic（未用）。
type stubCredentials struct {
	model.AuthCredentialsModel
	byEmail  map[string]model.CredentialAuth
	emails   map[string]bool
	inserted map[string]model.CredentialAuth
}

func newStubCredentials() *stubCredentials {
	return &stubCredentials{
		byEmail:  map[string]model.CredentialAuth{},
		emails:   map[string]bool{},
		inserted: map[string]model.CredentialAuth{},
	}
}

func (s *stubCredentials) FindAuthByEmail(_ context.Context, email string) (*model.CredentialAuth, error) {
	cred, ok := s.byEmail[email]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &cred, nil
}

func (s *stubCredentials) EmailExists(_ context.Context, email string) (bool, error) {
	return s.emails[email], nil
}

func (s *stubCredentials) InsertCredential(_ context.Context, accountID string, passwordHash string, passwordAlgo int64) error {
	s.inserted[accountID] = model.CredentialAuth{AccountID: accountID, PasswordHash: passwordHash, PasswordAlgo: passwordAlgo}
	return nil
}

// stubEmailVerifications 在内存里实现验证码查询，其余方法 nil-panic（未用）。
type stubEmailVerifications struct {
	model.AuthEmailVerificationTokensModel
	latest    *model.AuthEmailVerificationTokens
	inserted  *model.AuthEmailVerificationTokens
	consumeAt time.Time
}

func (s *stubEmailVerifications) Latest(_ context.Context, _ int64, _ string) (*model.AuthEmailVerificationTokens, error) {
	if s.latest == nil {
		return nil, model.ErrNotFound
	}
	return s.latest, nil
}

func (s *stubEmailVerifications) SupersedeAndInsert(_ context.Context, data *model.AuthEmailVerificationTokens) error {
	s.inserted = data
	return nil
}

func (s *stubEmailVerifications) IncrementAttempts(_ context.Context, _ string, _ time.Time) (int64, error) {
	s.latest.AttemptCount++
	return s.latest.AttemptCount, nil
}

func (s *stubEmailVerifications) Consume(_ context.Context, _ string, now time.Time) (time.Time, error) {
	s.consumeAt = now
	return now, nil
}

// stubUserRPC 实现 userclient.User 的注册/登录三方法，其余 nil-panic（未用）。
type stubUserRPC struct {
	userclient.User
	created    *userclient.UserResponse
	createErr  error
	byID       *userclient.UserResponse
	byIDErr    error
	createReqs []*userclient.CreateUserRequest
}

func (s *stubUserRPC) CreateUser(_ context.Context, in *userclient.CreateUserRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	s.createReqs = append(s.createReqs, in)
	return s.created, s.createErr
}

func (s *stubUserRPC) GetUserByID(_ context.Context, _ *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	return s.byID, s.byIDErr
}

type testSessionStore struct {
	active map[string]middleware.Session
}

func newTestSessionStore() *testSessionStore {
	return &testSessionStore{active: map[string]middleware.Session{}}
}

func (s *testSessionStore) Create(_ context.Context, session middleware.Session, _ time.Duration, _ int) error {
	s.active[session.UserID+"\x00"+session.JTI] = session
	return nil
}

func (s *testSessionStore) Validate(_ context.Context, userID, device, jti string) error {
	if _, ok := s.active[userID+"\x00"+jti]; !ok {
		return status.Error(codes.Unauthenticated, "token session is not active")
	}
	return nil
}

func (s *testSessionStore) List(_ context.Context, userID string) ([]middleware.Session, error) {
	sessions := make([]middleware.Session, 0)
	for _, session := range s.active {
		if session.UserID == userID {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (s *testSessionStore) Revoke(_ context.Context, userID, jti string) error {
	key := userID + "\x00" + jti
	if _, ok := s.active[key]; !ok {
		return middleware.ErrSessionNotFound
	}
	delete(s.active, key)
	return nil
}

func (s *testSessionStore) RevokeAll(_ context.Context, userID, keepJTI string) (int, error) {
	revoked := 0
	for key, session := range s.active {
		if session.UserID != userID || session.JTI == keepJTI {
			continue
		}
		delete(s.active, key)
		revoked++
	}
	return revoked, nil
}

func newFlowSvc(creds model.AuthCredentialsModel, evs model.AuthEmailVerificationTokensModel, users userclient.User) *svc.ServiceContext {
	return &svc.ServiceContext{
		Tokens:             token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:           newTestSessionStore(),
		Users:              users,
		Credentials:        creds,
		EmailVerifications: evs,
	}
}

func mustBcrypt(t *testing.T, plain string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	return string(hash)
}

func codeOf(err error) codes.Code {
	return status.Code(err)
}

// --- Login ---

func TestLoginSuccessIssuesTokenWithProfile(t *testing.T) {
	creds := newStubCredentials()
	creds.byEmail["alice@example.test"] = model.CredentialAuth{AccountID: "usr_1", PasswordHash: mustBcrypt(t, "correct-horse"), PasswordAlgo: model.PasswordAlgoBcrypt}
	users := &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "usr_1", DisplayName: "Alice", Email: "alice@example.test"}}}
	l := NewLoginLogic(context.Background(), newFlowSvc(creds, &stubEmailVerifications{}, users))

	// 大小写与空白必须归一化后再匹配。
	resp, err := l.Login(&auth.LoginRequest{Email: "  Alice@Example.Test ", Password: "correct-horse", Device: "web"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if resp.GetUserId() != "usr_1" || resp.GetDisplayName() != "Alice" || resp.GetEmail() != "alice@example.test" {
		t.Fatalf("profile fields not hydrated from user domain: %+v", resp)
	}
	if resp.GetToken() == "" || resp.GetExpiresAt() == "" {
		t.Fatal("login did not issue a token")
	}
}

func TestLoginFailuresDoNotLeakAccountExistence(t *testing.T) {
	creds := newStubCredentials()
	creds.byEmail["alice@example.test"] = model.CredentialAuth{AccountID: "usr_1", PasswordHash: mustBcrypt(t, "correct-horse"), PasswordAlgo: model.PasswordAlgoBcrypt}
	l := NewLoginLogic(context.Background(), newFlowSvc(creds, &stubEmailVerifications{}, &stubUserRPC{}))

	wrongPassword, err := l.Login(&auth.LoginRequest{Email: "alice@example.test", Password: "wrong-password"})
	if codeOf(err) != codes.Unauthenticated || wrongPassword != nil {
		t.Fatalf("wrong password = (%v, %v), want Unauthenticated", wrongPassword, codeOf(err))
	}
	unknownEmail, err := l.Login(&auth.LoginRequest{Email: "ghost@example.test", Password: "whatever-pw"})
	if codeOf(err) != codes.Unauthenticated || unknownEmail != nil {
		t.Fatalf("unknown email = (%v, %v), want Unauthenticated", unknownEmail, codeOf(err))
	}
	if status.Convert(err).Message() != "invalid email or password" {
		t.Fatalf("unknown email message leaks details: %q", status.Convert(err).Message())
	}
}

func TestLoginRejectsMalformedEmail(t *testing.T) {
	l := NewLoginLogic(context.Background(), newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{}))
	if _, err := l.Login(&auth.LoginRequest{Email: "not-an-email", Password: "whatever-pw"}); codeOf(err) != codes.Unauthenticated {
		t.Fatalf("malformed email code = %v, want Unauthenticated", codeOf(err))
	}
}

// --- ValidateToken ---

func TestValidateTokenRoundTrip(t *testing.T) {
	svcCtx := newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{})
	raw, claims, err := svcCtx.Tokens.Issue("usr_1", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := svcCtx.Sessions.Create(context.Background(), middleware.Session{
		UserID: claims.UserID, JTI: claims.JTI, Device: claims.Device,
	}, time.Hour, 0); err != nil {
		t.Fatalf("set active: %v", err)
	}

	resp, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: raw})
	if err != nil {
		t.Fatalf("ValidateToken: %v", err)
	}
	if !resp.GetValid() || resp.GetUserId() != "usr_1" {
		t.Fatalf("unexpected validate response: %+v", resp)
	}
}

func TestValidateTokenRejectsInactiveSession(t *testing.T) {
	svcCtx := newFlowSvc(newStubCredentials(), &stubEmailVerifications{}, &stubUserRPC{})
	raw, _, err := svcCtx.Tokens.Issue("usr_1", "alice@example.test", "web", "")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	// 未 Create → 会话校验失败。
	if _, err := NewValidateTokenLogic(context.Background(), svcCtx).ValidateToken(&auth.ValidateTokenRequest{Token: raw}); err == nil {
		t.Fatal("validate without active session should fail")
	}
}

// --- Register ---

func validEmailToken(t *testing.T, email, code string) *model.AuthEmailVerificationTokens {
	t.Helper()
	return &model.AuthEmailVerificationTokens{
		Id:              "tok-1",
		Purpose:         model.EmailVerificationPurposeRegister,
		EmailNormalized: email,
		CodeHash:        mustBcrypt(t, code),
		CodeHashAlgo:    model.PasswordAlgoBcrypt,
		ExpiresAt:       time.Now().Add(10 * time.Minute),
		LastSentAt:      time.Now(),
	}
}

func TestRegisterSuccessCreatesUserAndCredential(t *testing.T) {
	creds := newStubCredentials()
	evs := &stubEmailVerifications{latest: validEmailToken(t, "alice@example.test", "123456")}
	users := &stubUserRPC{
		created: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "usr_1", Email: "alice@example.test"}},
	}
	l := NewRegisterLogic(context.Background(), newFlowSvc(creds, evs, users))

	resp, err := l.Register(&auth.RegisterRequest{Email: "Alice@Example.Test", EmailVerificationCode: "123456", Password: "correct-horse", Device: "web"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if resp.GetUserId() != "usr_1" || resp.GetToken() == "" {
		t.Fatalf("register did not return authed session: %+v", resp)
	}
	cred, ok := creds.inserted["usr_1"]
	if !ok || cred.PasswordAlgo != model.PasswordAlgoBcrypt {
		t.Fatalf("credential not inserted with bcrypt: %+v ok=%v", cred, ok)
	}
	if bcrypt.CompareHashAndPassword([]byte(cred.PasswordHash), []byte("correct-horse")) != nil {
		t.Fatal("inserted hash does not verify the password")
	}
	if len(users.createReqs) != 1 {
		t.Fatalf("expected one CreateUser call, got %+v", users.createReqs)
	}
	if got := users.createReqs[0].GetEmail(); got != "alice@example.test" {
		t.Fatalf("CreateUser email = %q, want normalized alice@example.test", got)
	}
	if users.createReqs[0].GetEmailVerifiedAt() == "" {
		t.Fatalf("CreateUser should carry email_verified_at: %+v", users.createReqs)
	}
}

func TestRegisterDuplicateEmailAlreadyExists(t *testing.T) {
	creds := newStubCredentials()
	creds.emails["alice@example.test"] = true
	l := NewRegisterLogic(context.Background(), newFlowSvc(creds, &stubEmailVerifications{}, &stubUserRPC{}))

	if _, err := l.Register(&auth.RegisterRequest{Email: "ALICE@example.test", EmailVerificationCode: "123456", Password: "correct-horse"}); codeOf(err) != codes.AlreadyExists {
		t.Fatalf("duplicate email code = %v, want AlreadyExists", codeOf(err))
	}
}

func TestRegisterRejectsReservedTestDomain(t *testing.T) {
	creds := newStubCredentials()
	evs := &stubEmailVerifications{latest: validEmailToken(t, "tester@test.local", "123456")}
	l := NewRegisterLogic(context.Background(), newFlowSvc(creds, evs, &stubUserRPC{}))

	if _, err := l.Register(&auth.RegisterRequest{Email: "tester@test.local", EmailVerificationCode: "123456", Password: "correct-horse"}); codeOf(err) != codes.InvalidArgument {
		t.Fatalf("reserved domain code = %v, want InvalidArgument", codeOf(err))
	}
}

func TestRegisterWrongCodeInvalidArgument(t *testing.T) {
	evs := &stubEmailVerifications{latest: validEmailToken(t, "alice@example.test", "123456")}
	l := NewRegisterLogic(context.Background(), newFlowSvc(newStubCredentials(), evs, &stubUserRPC{}))

	if _, err := l.Register(&auth.RegisterRequest{Email: "alice@example.test", EmailVerificationCode: "000000", Password: "correct-horse"}); codeOf(err) != codes.InvalidArgument {
		t.Fatalf("wrong code result = %v, want InvalidArgument", codeOf(err))
	}
}
