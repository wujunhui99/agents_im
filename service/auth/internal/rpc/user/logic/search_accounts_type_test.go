package logic

import (
	"context"
	"testing"
	"time"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSearchAccountsFiltersByAccountType(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	created := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	store.byID["u1"] = &model.AccountProfile{AccountID: "u1", EmailNormalized: "u1@example.test", AccountType: sharemodel.AccountTypeDBUser, AccountCreatedAt: created}
	store.byID["a1"] = &model.AccountProfile{AccountID: "a1", EmailNormalized: "a1@example.test", AccountType: sharemodel.AccountTypeDBAgent, AccountCreatedAt: created}
	store.byID["ad1"] = &model.AccountProfile{AccountID: "ad1", EmailNormalized: "ad1@example.test", AccountType: sharemodel.AccountTypeDBAdmin, AccountCreatedAt: created}
	store.byID["t1"] = &model.AccountProfile{AccountID: "t1", EmailNormalized: "t1@example.test", AccountType: sharemodel.AccountTypeDBTest, AccountCreatedAt: created}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	cases := []struct {
		name        string
		accountType string
		want        []string
	}{
		{"all", "", []string{"u1", "a1", "ad1", "t1"}},
		{"user", "user", []string{"u1"}},
		{"trimmed and case-insensitive", " USER ", []string{"u1"}},
		{"agent", "agent", []string{"a1"}},
		{"admin", "admin", []string{"ad1"}},
		{"test", "test", []string{"t1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := NewSearchAccountsLogic(ctx, svcCtx).SearchAccounts(&userpb.SearchAccountsRequest{AccountType: tc.accountType})
			if err != nil {
				t.Fatalf("SearchAccounts(type=%q): %v", tc.accountType, err)
			}
			got := map[string]bool{}
			for _, u := range resp.GetUsers() {
				got[u.GetUserId()] = true
			}
			if len(got) != len(tc.want) {
				t.Fatalf("type=%q users = %v, want %v", tc.accountType, got, tc.want)
			}
			for _, id := range tc.want {
				if !got[id] {
					t.Fatalf("type=%q users = %v, missing %s", tc.accountType, got, id)
				}
			}
		})
	}
}

func TestSearchAccountsAppliesAccountTypeBeforeLimit(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	older := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	store.byID["u1"] = &model.AccountProfile{AccountID: "u1", EmailNormalized: "u1@example.test", AccountType: sharemodel.AccountTypeDBUser, AccountCreatedAt: older}
	store.byID["a1"] = &model.AccountProfile{AccountID: "a1", EmailNormalized: "a1@example.test", AccountType: sharemodel.AccountTypeDBAgent, AccountCreatedAt: newer}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})
	logic := NewSearchAccountsLogic(ctx, svcCtx)

	unfiltered, err := logic.SearchAccounts(&userpb.SearchAccountsRequest{Limit: 1})
	if err != nil {
		t.Fatalf("SearchAccounts(unfiltered): %v", err)
	}
	if len(unfiltered.GetUsers()) != 1 || unfiltered.GetUsers()[0].GetUserId() != "a1" {
		t.Fatalf("unfiltered limit=1 = %+v, want newest agent a1", unfiltered.GetUsers())
	}

	filtered, err := logic.SearchAccounts(&userpb.SearchAccountsRequest{Limit: 1, AccountType: "user"})
	if err != nil {
		t.Fatalf("SearchAccounts(user): %v", err)
	}
	if len(filtered.GetUsers()) != 1 || filtered.GetUsers()[0].GetUserId() != "u1" {
		t.Fatalf("user limit=1 = %+v, want u1 (filter must apply before limit)", filtered.GetUsers())
	}
}

func TestSearchAccountsRejectsInvalidAccountType(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.byID["u1"] = &model.AccountProfile{AccountID: "u1", EmailNormalized: "u1@example.test", AccountType: sharemodel.AccountTypeDBUser}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	_, err := NewSearchAccountsLogic(ctx, svcCtx).SearchAccounts(&userpb.SearchAccountsRequest{AccountType: "human"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("SearchAccounts(type=human) err = %v, want InvalidArgument", err)
	}
}
