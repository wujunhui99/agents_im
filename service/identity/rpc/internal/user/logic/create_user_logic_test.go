package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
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
