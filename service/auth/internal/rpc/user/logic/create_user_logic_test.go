package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The central CreateUser boundary rejects NEW human accounts on the product's
// own mail domains regardless of which caller (email registration, OAuth
// first-login, or future alternate sign-in flows) invokes it.
func TestCreateUserRejectsBlockedHumanRegistrationDomains(t *testing.T) {
	for _, email := range []string{
		"alice@agtsi.xyz",
		"Alice@AgenticIM.xyz",
		"alice@agtim.io",
		"ALICE@AGTRSI.XYZ",
		"  Alice <alice@AgTim.IO>  ",
	} {
		t.Run(email, func(t *testing.T) {
			store := newFakeStore()
			svcCtx := newTestSvc(store, &fakeAvatarValidator{})
			resp, err := NewCreateUserLogic(context.Background(), svcCtx).CreateUser(&userpb.CreateUserRequest{
				Email:       email,
				DisplayName: "Alice",
				AccountType: "user",
			})
			if resp != nil || status.Code(err) != codes.InvalidArgument {
				t.Fatalf("CreateUser(%q) = (%v, %v), want InvalidArgument", email, resp, status.Code(err))
			}
			if len(store.byID) != 0 {
				t.Fatalf("blocked domain must not persist an account: %+v", store.byID)
			}
		})
	}
}

func TestCreateUserPersistsSanitizedFirstTouchAttributionForHumans(t *testing.T) {
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})
	ctx := signupattr.WithContext(context.Background(), signupattr.Attribution{
		SignupOrigin: "https://www.agtim.io/register?utm_source=ignored",
		UTMSource:    " Hacker News ",
		UTMMedium:    "Launch",
		UTMCampaign:  "first-users-2027-01",
		UTMContent:   "Show HN / launch post<script>",
		UTMTerm:      "agent-email",
		Referrer:     "https://news.ycombinator.com/item?id=1&token=secret#frag",
	})
	created, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "attributed@example.test", DisplayName: "Attributed", AccountType: "user",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	accountID := created.GetUser().GetUserId()
	got, ok := store.attributions[accountID]
	if !ok {
		t.Fatalf("expected attribution row for human account %s", accountID)
	}
	if got.SignupOrigin != "agtim.io" || got.UTMSource != "hacker-news" || got.UTMMedium != "launch" ||
		got.UTMCampaign != "first-users-2027-01" || got.UTMTerm != "agent-email" {
		t.Fatalf("unexpected sanitized attribution: %+v", got)
	}
	if got.Referrer != "https://news.ycombinator.com/item" {
		t.Fatalf("referrer = %q, want query/fragment stripped", got.Referrer)
	}
	if got.UTMContent == "" || got.UTMContent == "Show HN / launch post<script>" {
		t.Fatalf("utm_content was not sanitized: %q", got.UTMContent)
	}
}

func TestCreateUserSkipsAttributionForAgentsAndUnattributedHumans(t *testing.T) {
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})
	ctx := signupattr.WithContext(context.Background(), signupattr.Attribution{
		SignupOrigin: "agtim.io",
		UTMSource:    "producthunt",
	})
	agent, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "agent-attributed@agtim.io", DisplayName: "Agent", AccountType: "agent",
	})
	if err != nil {
		t.Fatalf("CreateUser(agent): %v", err)
	}
	if _, ok := store.attributions[agent.GetUser().GetUserId()]; ok {
		t.Fatalf("agent account must never receive signup attribution")
	}
	human, err := NewCreateUserLogic(context.Background(), svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "plain@example.test", DisplayName: "Plain", AccountType: "user",
	})
	if err != nil {
		t.Fatalf("CreateUser(human): %v", err)
	}
	if _, ok := store.attributions[human.GetUser().GetUserId()]; ok {
		t.Fatalf("human without attribution context must not receive a guessed row")
	}
}

func TestCreateUserAllowsPublicDomainAndNonHumanAgentOnBlockedDomain(t *testing.T) {
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})
	ctx := context.Background()

	human, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "alice@example.test", DisplayName: "Alice", AccountType: "user",
	})
	if err != nil {
		t.Fatalf("CreateUser(public domain): %v", err)
	}
	if got := human.GetUser().GetEmail(); got != "alice@example.test" {
		t.Fatalf("created email = %q", got)
	}

	// The policy only blocks new HUMAN accounts; Agent accounts are not human
	// registration and must keep working even on the product's own domains.
	agent, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "agent@agtim.io", DisplayName: "Agent", AccountType: "agent",
	})
	if err != nil {
		t.Fatalf("CreateUser(agent on blocked domain): %v", err)
	}
	if rec := store.byID[agent.GetUser().GetUserId()]; rec == nil || rec.AccountType != model.AccountTypeAgent {
		t.Fatalf("agent account not stored as agent: %+v", rec)
	}

	// The legacy agtim.xyz domain is intentionally not in the explicit list.
	legacy, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: "legacy@agtim.xyz", DisplayName: "Legacy", AccountType: "user",
	})
	if err != nil {
		t.Fatalf("CreateUser(legacy agtim.xyz): %v", err)
	}
	if legacy.GetUser().GetEmail() != "legacy@agtim.xyz" {
		t.Fatalf("legacy email = %q", legacy.GetUser().GetEmail())
	}
}
