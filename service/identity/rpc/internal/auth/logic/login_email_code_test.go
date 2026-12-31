package logic

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc/codes"
)

// newEmailCodeLoginSvc 组装只包含邮箱验证码登录所需依赖的 ServiceContext。
func newEmailCodeLoginSvc(accounts *directoryStub, emailVerifications *stubEmailVerifications, mailer *mailerStub) *svc.ServiceContext {
	return &svc.ServiceContext{
		Tokens:             token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:           &testSessionStore{active: map[string]string{}},
		Users:              &stubUserRPC{},
		Accounts:           accounts,
		Credentials:        newStubCredentials(),
		EmailVerifications: emailVerifications,
		AgentSuspension:    &agentSuspensionStub{suspended: map[string]bool{}},
		Mailer:             mailer,
	}
}

func humanDirectory(email string) *directoryStub {
	return &directoryStub{byEmail: map[string]*userclient.UserEntity{
		email: {UserId: "usr_1", PublicUserId: "usr_public_1", Email: email, DisplayName: "Alice", AccountType: "user"},
	}}
}

func TestSendLoginEmailCodeSendsOnlyForExistingAccount(t *testing.T) {
	emailVerifications := &stubEmailVerifications{}
	mailer := &mailerStub{}
	l := NewSendLoginEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), emailVerifications, mailer))

	resp, err := l.SendLoginEmailCode(&auth.LoginEmailCodeRequest{Email: "  Alice@Example.Test "})
	if err != nil {
		t.Fatalf("SendLoginEmailCode: %v", err)
	}
	if resp.GetEmail() != "alice@example.test" || resp.GetExpireMinutes() != 10 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("mail sent = %d, want 1", len(mailer.sent))
	}
	if got := mailer.sent[0].GetRecipients(); len(got) != 1 || got[0] != "alice@example.test" {
		t.Fatalf("recipients = %v", got)
	}
	if emailVerifications.inserted == nil || emailVerifications.inserted.Purpose != model.EmailVerificationPurposeLogin {
		t.Fatalf("token purpose = %+v, want login purpose", emailVerifications.inserted)
	}
}

func TestSendLoginEmailCodeDoesNotLeakUnknownAccount(t *testing.T) {
	mailer := &mailerStub{}
	l := NewSendLoginEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(&directoryStub{byEmail: map[string]*userclient.UserEntity{}}, &stubEmailVerifications{}, mailer))

	resp, err := l.SendLoginEmailCode(&auth.LoginEmailCodeRequest{Email: "ghost@example.test"})
	if err != nil {
		t.Fatalf("unknown email must not error: %v", err)
	}
	if resp.GetEmail() != "ghost@example.test" || resp.GetExpireMinutes() != 10 {
		t.Fatalf("unknown account response differs: %+v", resp)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("mail sent for unknown account: %d", len(mailer.sent))
	}
}

func TestSendLoginEmailCodeSilentlySkipsCooldown(t *testing.T) {
	emailVerifications := &stubEmailVerifications{latest: &model.AuthEmailVerificationTokens{
		Id:              "token_1",
		Purpose:         model.EmailVerificationPurposeLogin,
		EmailNormalized: "alice@example.test",
		LastSentAt:      time.Now().UTC(),
		ExpiresAt:       time.Now().UTC().Add(time.Minute),
	}}
	mailer := &mailerStub{}
	l := NewSendLoginEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), emailVerifications, mailer))

	resp, err := l.SendLoginEmailCode(&auth.LoginEmailCodeRequest{Email: "alice@example.test"})
	if err != nil {
		t.Fatalf("SendLoginEmailCode cooldown: %v", err)
	}
	if resp.GetExpireMinutes() != 10 {
		t.Fatalf("cooldown response = %+v", resp)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("cooldown must not resend, sent=%d", len(mailer.sent))
	}
}

func validLoginCodeVerification(t *testing.T, code string) *stubEmailVerifications {
	t.Helper()
	return &stubEmailVerifications{latest: &model.AuthEmailVerificationTokens{
		Id:              "token_1",
		Purpose:         model.EmailVerificationPurposeLogin,
		EmailNormalized: "alice@example.test",
		CodeHash:        mustBcrypt(t, code),
		CodeHashAlgo:    model.PasswordAlgoBcrypt,
		ExpiresAt:       time.Now().UTC().Add(5 * time.Minute),
		LastSentAt:      time.Now().UTC(),
	}}
}

func TestLoginWithEmailCodeIssuesToken(t *testing.T) {
	emailVerifications := validLoginCodeVerification(t, "123456")
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), emailVerifications, &mailerStub{}))

	resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{
		Email:  "  Alice@Example.Test ",
		Code:   "123456",
		Device: "web",
	})
	if err != nil {
		t.Fatalf("LoginWithEmailCode: %v", err)
	}
	if resp.GetToken() == "" || resp.GetExpiresAt() == "" {
		t.Fatal("login did not issue a token")
	}
	if resp.GetEmail() != "alice@example.test" || resp.GetDisplayName() != "Alice" {
		t.Fatalf("profile not hydrated: %+v", resp)
	}
	if emailVerifications.consumeAt.IsZero() {
		t.Fatal("verification code was not consumed")
	}
}

func TestLoginWithEmailCodeRejectsWrongOrExpiredCode(t *testing.T) {
	cases := []struct {
		name     string
		verifier *stubEmailVerifications
	}{
		{name: "wrong code", verifier: validLoginCodeVerification(t, "123456")},
		{name: "expired", verifier: &stubEmailVerifications{latest: &model.AuthEmailVerificationTokens{
			Id:              "token_1",
			Purpose:         model.EmailVerificationPurposeLogin,
			EmailNormalized: "alice@example.test",
			CodeHash:        mustBcrypt(t, "123456"),
			CodeHashAlgo:    model.PasswordAlgoBcrypt,
			ExpiresAt:       time.Now().UTC().Add(-time.Minute),
			LastSentAt:      time.Now().UTC().Add(-time.Hour),
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), tc.verifier, &mailerStub{}))
			resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "alice@example.test", Code: "000000"})
			if resp != nil || codeOf(err) != codes.Unauthenticated {
				t.Fatalf("response = %v, code = %v, want Unauthenticated", resp, codeOf(err))
			}
			if !tc.verifier.consumeAt.IsZero() {
				t.Fatal("invalid code must not be consumed")
			}
		})
	}
}

func TestLoginWithEmailCodeRejectsUnknownAccountUniformly(t *testing.T) {
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(&directoryStub{byEmail: map[string]*userclient.UserEntity{}}, validLoginCodeVerification(t, "123456"), &mailerStub{}))
	resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "ghost@example.test", Code: "123456"})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("response = %v, code = %v, want Unauthenticated", resp, codeOf(err))
	}
}

func TestLoginWithEmailCodeRejectsMalformedCodeBeforeLookup(t *testing.T) {
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), validLoginCodeVerification(t, "123456"), &mailerStub{}))
	for _, code := range []string{"", "12345", "abcdef"} {
		if _, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "alice@example.test", Code: code}); codeOf(err) != codes.Unauthenticated {
			t.Fatalf("code %q = %v, want Unauthenticated", code, codeOf(err))
		}
	}
}

func TestLoginWithEmailCodeRejectsExceededAttempts(t *testing.T) {
	verifier := validLoginCodeVerification(t, "123456")
	verifier.latest.AttemptCount = maxVerificationAttempts
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), verifier, &mailerStub{}))

	resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "alice@example.test", Code: "123456"})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("response = %v, code = %v, want Unauthenticated", resp, codeOf(err))
	}
}

func TestLoginWithEmailCodeIncrementsAttemptsOnWrongCode(t *testing.T) {
	verifier := validLoginCodeVerification(t, "123456")
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), verifier, &mailerStub{}))

	if _, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "alice@example.test", Code: "000000"}); codeOf(err) != codes.Unauthenticated {
		t.Fatalf("wrong code = %v, want Unauthenticated", codeOf(err))
	}
	if verifier.latest.AttemptCount != 1 {
		t.Fatalf("attempt count = %d, want 1", verifier.latest.AttemptCount)
	}
}
