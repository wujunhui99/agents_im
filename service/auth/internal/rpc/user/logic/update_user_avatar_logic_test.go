package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

func newTestSvc(store *fakeStore, val *fakeAvatarValidator) *svc.ServiceContext {
	return &svc.ServiceContext{
		Accounts:          newFakeAccountsModel(store),
		Profiles:          newFakeProfilesModel(store),
		AgentProfiles:     newFakeAgentProfilesModel(store),
		SignupAttribution: &fakeSignupAttributionModel{store: store},
		AvatarValidator:   val,
	}
}

func TestUpdateUserAvatarValidatesThenUpdates(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.byID["acct1"] = &model.AccountProfile{AccountID: "acct1", EmailNormalized: "acct1@example.test"}
	val := &fakeAvatarValidator{}
	svcCtx := newTestSvc(store, val)

	// media id 现为雪花 bigint(#550),wire 走十进制串;校验 string↔int64 边界往返。
	const mediaID = "1930000000000000001"
	resp, err := NewUpdateUserAvatarLogic(ctx, svcCtx).UpdateUserAvatar(&userpb.UpdateUserAvatarRequest{
		UserId:        "acct1",
		AvatarMediaId: mediaID,
	})
	if err != nil {
		t.Fatalf("UpdateUserAvatar: %v", err)
	}
	if val.calls != 1 {
		t.Fatalf("expected avatar validator called once, got %d", val.calls)
	}
	if got := resp.GetUser().GetAvatarMediaId(); got != mediaID {
		t.Fatalf("avatar_media_id = %q", got)
	}
	if got := resp.GetUser().GetAvatarUrl(); got != "/media/avatars/"+mediaID {
		t.Fatalf("avatar_url = %q", got)
	}
}

func TestUpdateUserProfileMirrorsDisplayNameToName(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.byID["acct1"] = &model.AccountProfile{AccountID: "acct1", EmailNormalized: "acct1@example.test", DisplayName: "old", Name: "old"}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	display := "New Name"
	resp, err := NewUpdateUserProfileLogic(ctx, svcCtx).UpdateUserProfile(&userpb.UpdateUserProfileRequest{
		UserId:      "acct1",
		DisplayName: &display,
	})
	if err != nil {
		t.Fatalf("UpdateUserProfile: %v", err)
	}
	if resp.GetUser().GetDisplayName() != "New Name" || resp.GetUser().GetName() != "New Name" {
		t.Fatalf("expected display_name+name mirrored, got display=%q name=%q",
			resp.GetUser().GetDisplayName(), resp.GetUser().GetName())
	}
}

func TestGetUsersByIDsReturnsFoundSubset(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.byID["a"] = &model.AccountProfile{AccountID: "a", EmailNormalized: "a@example.test"}
	store.byID["b"] = &model.AccountProfile{AccountID: "b", EmailNormalized: "b@example.test"}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	resp, err := NewGetUsersByIDsLogic(ctx, svcCtx).GetUsersByIDs(&userpb.GetUsersByIDsRequest{
		UserIds: []string{"a", " ", "missing", "a"},
	})
	if err != nil {
		t.Fatalf("GetUsersByIDs: %v", err)
	}
	if len(resp.GetUsers()) != 1 {
		t.Fatalf("expected 1 found (a, deduped; b not requested), got %d", len(resp.GetUsers()))
	}
}
