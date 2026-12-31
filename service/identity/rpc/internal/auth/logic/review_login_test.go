package logic

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
)

const (
	reviewerEmail    = "reviewer@example.test"
	reviewerPassword = "reviewer-password"
)

func newReviewLoginSvc(t *testing.T, reviewLogin config.ReviewLoginConfig, accounts *directoryStub, creds *adminCredentialStub) *svc.ServiceContext {
	t.Helper()
	if creds == nil {
		creds = newAdminCredentialStub()
	}
	return &svc.ServiceContext{
		Tokens:      token.NewHMACTokenManager("test-secret", time.Hour),
		Sessions:    &testSessionStore{active: map[string]string{}},
		Users:       &stubUserRPC{},
		Accounts:    accounts,
		Credentials: creds,
		ReviewLogin: reviewLogin,
	}
}

func activeReviewConfig(t *testing.T) config.ReviewLoginConfig {
	t.Helper()
	return config.ReviewLoginConfig{
		Enabled:      true,
		Email:        reviewerEmail,
		PasswordHash: mustBcrypt(t, reviewerPassword),
	}
}

func reviewerLoginContext() context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-review-login", "1"))
}

func testAccountDirectory(accountType string) *directoryStub {
	return &directoryStub{byEmail: map[string]*userclient.UserEntity{
		reviewerEmail: {
			UserId:       "test-1",
			PublicUserId: "hum_reviewer_public",
			Email:        reviewerEmail,
			DisplayName:  "Reviewer Test",
			AccountType:  accountType,
		},
	}}
}

func TestReviewLoginDisabledFailsClosed(t *testing.T) {
	svcCtx := newReviewLoginSvc(t, config.ReviewLoginConfig{
		Email:        reviewerEmail,
		PasswordHash: mustBcrypt(t, reviewerPassword),
	}, testAccountDirectory("test"), nil)
	resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: reviewerEmail, Password: reviewerPassword, Device: "web",
	})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("disabled review login = (%v, %v), want Unauthenticated", resp, codeOf(err))
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("disabled review login must not create sessions")
	}
}

func TestReviewLoginRejectsEmailMismatch(t *testing.T) {
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory("test"), nil)
	for _, email := range []string{"other@example.test", "reviewer+other@example.test", reviewerEmail + ".evil"} {
		resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
			Email: email, Password: reviewerPassword, Device: "web",
		})
		if resp != nil || codeOf(err) != codes.Unauthenticated {
			t.Fatalf("email %q = (%v, %v), want Unauthenticated", email, resp, codeOf(err))
		}
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("email mismatch must not create sessions")
	}
}

func TestReviewLoginRejectsNonTestAccounts(t *testing.T) {
	for _, accountType := range []string{"admin", "user", "agent"} {
		t.Run(accountType, func(t *testing.T) {
			svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory(accountType), nil)
			resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
				Email: reviewerEmail, Password: reviewerPassword, Device: "web",
			})
			if resp != nil || codeOf(err) != codes.Unauthenticated {
				t.Fatalf("account_type=%s review login = (%v, %v), want Unauthenticated", accountType, resp, codeOf(err))
			}
			if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
				t.Fatalf("account_type=%s review login must not create sessions", accountType)
			}
		})
	}
}

func TestReviewLoginRejectsUnknownAccount(t *testing.T) {
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), &directoryStub{byEmail: map[string]*userclient.UserEntity{}}, nil)
	resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: reviewerEmail, Password: reviewerPassword, Device: "web",
	})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("unknown account = (%v, %v), want Unauthenticated", resp, codeOf(err))
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("unknown account must not create sessions")
	}
}

func TestReviewLoginRejectsWrongPassword(t *testing.T) {
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory("test"), nil)
	for _, password := range []string{"wrong-password", "", "   "} {
		resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
			Email: reviewerEmail, Password: password, Device: "web",
		})
		if resp != nil || codeOf(err) != codes.Unauthenticated {
			t.Fatalf("password %q = (%v, %v), want Unauthenticated", password, resp, codeOf(err))
		}
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("wrong password must not create sessions")
	}
}

func TestReviewLoginIssuesTestAccountToken(t *testing.T) {
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory("test"), nil)
	resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: "  Reviewer@Example.Test ", Password: reviewerPassword, Device: "web", LoginIp: "203.0.113.9",
	})
	if err != nil {
		t.Fatalf("review login: %v", err)
	}
	if resp.GetToken() == "" || resp.GetExpiresAt() == "" {
		t.Fatalf("review login did not issue a token: %+v", resp)
	}
	if resp.GetAccountType() != "test" || resp.GetEmail() != reviewerEmail || resp.GetDisplayName() != "Reviewer Test" {
		t.Fatalf("unexpected review login response: %+v", resp)
	}
	if _, ok := svcCtx.Sessions.(*testSessionStore).active["test-1\x00web"]; !ok {
		t.Fatal("review login did not create an active session")
	}
}

func TestReviewLoginFailsClosedOnInvalidHash(t *testing.T) {
	for _, hash := range []string{"", "plaintext-password", "$2a$10$too-short", "$2y$10$not-a-real-bcrypt-hash-value-000000000000000000000000000000"} {
		svcCtx := newReviewLoginSvc(t, config.ReviewLoginConfig{
			Enabled: true, Email: reviewerEmail, PasswordHash: hash,
		}, testAccountDirectory("test"), nil)
		resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
			Email: reviewerEmail, Password: reviewerPassword, Device: "web",
		})
		if resp != nil || codeOf(err) != codes.Unauthenticated {
			t.Fatalf("configured hash %q = (%v, %v), want Unauthenticated", hash, resp, codeOf(err))
		}
	}
}

func TestReviewLoginExpiredConfigFailsClosed(t *testing.T) {
	cfg := activeReviewConfig(t)
	cfg.ExpiresAt = time.Now().Add(-time.Minute)
	svcCtx := newReviewLoginSvc(t, cfg, testAccountDirectory("test"), nil)
	resp, err := NewLoginAdminLogic(reviewerLoginContext(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: reviewerEmail, Password: reviewerPassword, Device: "web",
	})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("expired review login = (%v, %v), want Unauthenticated", resp, codeOf(err))
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("expired review login must not create sessions")
	}
}

func TestAdminLoginUnchangedWhenReviewLoginEnabled(t *testing.T) {
	creds := newAdminCredentialStub()
	adminEmail := "admin@agenticim.xyz"
	creds.byEmail[adminEmail] = adminCredential(t, "admin-1", adminEmail, "correct-horse")
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory("test"), creds)
	svcCtx.Users = &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "admin-1", Email: adminEmail, DisplayName: "Admin", AccountType: "admin",
	}}}
	resp, err := NewLoginAdminLogic(context.Background(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: adminEmail, Password: "correct-horse", Device: "console",
	})
	if err != nil {
		t.Fatalf("admin login with review config enabled: %v", err)
	}
	if resp.GetAccountType() != "admin" || resp.GetToken() == "" {
		t.Fatalf("unexpected admin response: %+v", resp)
	}
}

func TestReviewLoginOnlyAppliesToMarkedRequests(t *testing.T) {
	// Without the internal reviewer marker the RPC is the unchanged admin path,
	// even when the email/password match the review configuration.
	svcCtx := newReviewLoginSvc(t, activeReviewConfig(t), testAccountDirectory("test"), nil)
	resp, err := NewLoginAdminLogic(context.Background(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: reviewerEmail, Password: reviewerPassword, Device: "web",
	})
	if resp != nil || codeOf(err) != codes.Unauthenticated {
		t.Fatalf("unmarked review credentials = (%v, %v), want Unauthenticated via admin path", resp, codeOf(err))
	}
	if len(svcCtx.Sessions.(*testSessionStore).active) != 0 {
		t.Fatal("unmarked request must not create a review session")
	}
}

func TestAdminLoginStillWorksForAllowlistedEmailWithoutMarker(t *testing.T) {
	// Even if REVIEW_LOGIN_EMAIL is misconfigured to an admin address, the
	// admin password endpoint (unmarked RPC) keeps its existing behavior.
	cfg := activeReviewConfig(t)
	cfg.Email = "admin@agenticim.xyz"
	creds := newAdminCredentialStub()
	creds.byEmail["admin@agenticim.xyz"] = adminCredential(t, "admin-1", "admin@agenticim.xyz", "correct-horse")
	svcCtx := newReviewLoginSvc(t, cfg, testAccountDirectory("test"), creds)
	svcCtx.Users = &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
		UserId: "admin-1", Email: "admin@agenticim.xyz", DisplayName: "Admin", AccountType: "admin",
	}}}
	resp, err := NewLoginAdminLogic(context.Background(), svcCtx).LoginAdmin(&auth.LoginRequest{
		Email: "admin@agenticim.xyz", Password: "correct-horse", Device: "console",
	})
	if err != nil || resp.GetAccountType() != "admin" {
		t.Fatalf("admin login with review email overlap = (%v, %v), want admin success", resp, err)
	}
}
