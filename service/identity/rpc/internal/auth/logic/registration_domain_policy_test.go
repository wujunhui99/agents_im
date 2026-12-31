package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc/codes"
)

// blockedHumanRegistrationEmails covers all four product mail domains with
// mixed case and surrounding whitespace.
var blockedHumanRegistrationEmails = []string{
	"alice@agtsi.xyz",
	"Alice@AgenticIM.xyz",
	"alice@agtim.io",
	"ALICE@AGTRSI.XYZ",
	"  Alice@AgTim.IO  ",
}

func TestRegisterRejectsBlockedRegistrationDomains(t *testing.T) {
	for _, email := range blockedHumanRegistrationEmails {
		t.Run(email, func(t *testing.T) {
			creds := newStubCredentials()
			evs := &stubEmailVerifications{latest: validEmailToken(t, "alice@agtim.io", "123456")}
			users := &stubUserRPC{created: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "usr_1"}}}
			l := NewRegisterLogic(context.Background(), newFlowSvc(creds, evs, users))

			if _, err := l.Register(&auth.RegisterRequest{Email: email, EmailVerificationCode: "123456", Password: "correct-horse"}); codeOf(err) != codes.InvalidArgument {
				t.Fatalf("Register(%q) code = %v, want InvalidArgument", email, codeOf(err))
			}
			if len(users.createReqs) != 0 {
				t.Fatalf("blocked domain must not call CreateUser: %+v", users.createReqs)
			}
			if len(creds.inserted) != 0 {
				t.Fatalf("blocked domain must not insert a credential: %+v", creds.inserted)
			}
			if !evs.consumeAt.IsZero() {
				t.Fatal("blocked domain must be rejected before consuming the verification code")
			}
		})
	}
}

func TestRequestRegistrationEmailCodeRejectsBlockedDomains(t *testing.T) {
	for _, email := range blockedHumanRegistrationEmails {
		t.Run(email, func(t *testing.T) {
			verifications := &stubEmailVerifications{}
			mailer := &mailerStub{}
			l := NewRequestRegistrationEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), verifications, mailer))

			if _, err := l.RequestRegistrationEmailCode(&auth.RegistrationEmailCodeRequest{Email: email}); codeOf(err) != codes.InvalidArgument {
				t.Fatalf("RequestRegistrationEmailCode(%q) code = %v, want InvalidArgument", email, codeOf(err))
			}
			if len(mailer.sent) != 0 || verifications.inserted != nil {
				t.Fatalf("blocked domain must not send or store a code: sent=%d inserted=%+v", len(mailer.sent), verifications.inserted)
			}
		})
	}
}

func TestRequestRegistrationEmailCodeStillSendsForPublicDomain(t *testing.T) {
	verifications := &stubEmailVerifications{}
	mailer := &mailerStub{}
	l := NewRequestRegistrationEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@example.test"), verifications, mailer))

	resp, err := l.RequestRegistrationEmailCode(&auth.RegistrationEmailCodeRequest{Email: "  Alice@Example.Test "})
	if err != nil {
		t.Fatalf("RequestRegistrationEmailCode: %v", err)
	}
	if resp.GetEmail() != "alice@example.test" || len(mailer.sent) != 1 {
		t.Fatalf("public domain response = %+v, sent=%d", resp, len(mailer.sent))
	}
}

// Existing accounts on blocked domains must keep logging in: the policy only
// guards account creation, never authentication.
func TestLoginExistingBlockedDomainAccountStillWorks(t *testing.T) {
	creds := newStubCredentials()
	creds.byEmail["alice@agtim.io"] = model.CredentialAuth{AccountID: "usr_1", PasswordHash: mustBcrypt(t, "correct-horse"), PasswordAlgo: model.PasswordAlgoBcrypt}
	users := &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "usr_1", Email: "alice@agtim.io", DisplayName: "Alice"}}}
	l := NewLoginLogic(context.Background(), newFlowSvc(creds, &stubEmailVerifications{}, users))

	resp, err := l.Login(&auth.LoginRequest{Email: "Alice@AgTim.IO", Password: "correct-horse", Device: "web"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if resp.GetToken() == "" || resp.GetEmail() != "alice@agtim.io" {
		t.Fatalf("login response = %+v", resp)
	}
}

func TestLoginWithEmailCodeExistingBlockedDomainAccountStillWorks(t *testing.T) {
	emailVerifications := validLoginCodeVerification(t, "123456")
	l := NewLoginWithEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@agtim.io"), emailVerifications, &mailerStub{}))

	resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "Alice@AgTim.IO", Code: "123456", Device: "web"})
	if err != nil {
		t.Fatalf("LoginWithEmailCode: %v", err)
	}
	if resp.GetToken() == "" || resp.GetEmail() != "alice@agtim.io" {
		t.Fatalf("email-code login response = %+v", resp)
	}
}

func TestSendLoginEmailCodeStillSendsForExistingBlockedDomainAccount(t *testing.T) {
	emailVerifications := &stubEmailVerifications{}
	mailer := &mailerStub{}
	l := NewSendLoginEmailCodeLogic(context.Background(), newEmailCodeLoginSvc(humanDirectory("alice@agtim.io"), emailVerifications, mailer))

	resp, err := l.SendLoginEmailCode(&auth.LoginEmailCodeRequest{Email: "alice@agtim.io"})
	if err != nil {
		t.Fatalf("SendLoginEmailCode: %v", err)
	}
	if resp.GetEmail() != "alice@agtim.io" || len(mailer.sent) != 1 {
		t.Fatalf("response = %+v, sent=%d", resp, len(mailer.sent))
	}
}

// Email-code login never auto-creates an account, so a blocked-domain address
// with no existing account stays rejected with the uniform Unauthenticated.
func TestLoginWithEmailCodeUnknownBlockedDomainDoesNotCreateAccount(t *testing.T) {
	users := &stubUserRPC{created: &userclient.UserResponse{User: &userclient.UserEntity{UserId: "usr_1"}}}
	svcCtx := newEmailCodeLoginSvc(&directoryStub{byEmail: map[string]*userclient.UserEntity{}}, validLoginCodeVerification(t, "123456"), &mailerStub{})
	svcCtx.Users = users
	l := NewLoginWithEmailCodeLogic(context.Background(), svcCtx)

	resp, err := l.LoginWithEmailCode(&auth.LoginWithEmailCodeRequest{Email: "ghost@agtim.io", Code: "123456"})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("response = %v, code = %v, want Unauthenticated", resp, codeOf(err))
	}
	if len(users.createReqs) != 0 {
		t.Fatalf("email-code login must not auto-create accounts: %+v", users.createReqs)
	}
}
