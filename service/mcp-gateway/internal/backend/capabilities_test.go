package backend

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc"
)

const (
	capAgentID  = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	capHumanID  = "hum_BBBBBBBBBBBBBBBBBBBBBB"
	capGroupID  = "grp_CCCCCCCCCCCCCCCCCCCCCC"
	capMsgID    = "msg_DDDDDDDDDDDDDDDDDDDDDD"
	capMediaID  = "med_EEEEEEEEEEEEEEEEEEEEEE"
	capOtherMed = "med_FFFFFFFFFFFFFFFFFFFFFF"
)

type fakeUserClient struct {
	userclient.User
	profile     *userpb.UserEntity
	byEmail     *userpb.UserEntity
	lastProfile *userclient.UpdateUserProfileRequest
	lastAvatar  *userclient.UpdateUserAvatarRequest
	err         error
}

func (f *fakeUserClient) GetUserByID(_ context.Context, _ *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &userclient.UserResponse{User: f.profile}, nil
}

func (f *fakeUserClient) GetUserByEmail(_ context.Context, _ *userclient.GetUserByEmailRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &userclient.UserResponse{User: f.byEmail}, nil
}

func (f *fakeUserClient) UpdateUserProfile(_ context.Context, in *userclient.UpdateUserProfileRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.lastProfile = in
	if f.err != nil {
		return nil, f.err
	}
	return &userclient.UserResponse{User: f.profile}, nil
}

func (f *fakeUserClient) UpdateUserAvatar(_ context.Context, in *userclient.UpdateUserAvatarRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.lastAvatar = in
	if f.err != nil {
		return nil, f.err
	}
	return &userclient.UserResponse{User: f.profile}, nil
}

func TestProfileBackendProjectionAndForwarding(t *testing.T) {
	entity := &userpb.UserEntity{
		UserId: "1001", PublicUserId: capAgentID, Email: "agent@example.test",
		DisplayName: "Agent", Name: "Agent", Gender: "unknown", AccountType: "agent",
		PublicAvatarMediaId: capMediaID, AvatarUrl: "/media/avatars/1", CreatedAt: 1000, UpdatedAt: 2000,
	}
	users := &fakeUserClient{profile: entity, byEmail: entity}
	b := &RPCBackend{users: users}
	ctx := context.Background()

	me, err := b.GetMyProfile(ctx, capAgentID)
	if err != nil {
		t.Fatalf("GetMyProfile: %v", err)
	}
	if me.UserID != capAgentID || me.Email != "agent@example.test" || me.AvatarMediaID != capMediaID || me.CreatedAt == "" {
		t.Fatalf("profile = %+v", me)
	}
	if me.CreatedAt != "1970-01-01T00:00:01Z" || me.UpdatedAt != "1970-01-01T00:00:02Z" {
		t.Fatalf("timestamps = %q / %q", me.CreatedAt, me.UpdatedAt)
	}

	public, err := b.GetUserProfile(ctx, capHumanID)
	if err != nil {
		t.Fatalf("GetUserProfile: %v", err)
	}
	if public.Email != "" {
		t.Fatalf("public profile leaked email: %+v", public)
	}

	byEmail, err := b.GetUserByEmail(ctx, "agent@example.test")
	if err != nil || byEmail.Email != "agent@example.test" {
		t.Fatalf("GetUserByEmail = %+v, %v", byEmail, err)
	}

	display := "Updated"
	region := "HK"
	updated, err := b.UpdateMyProfile(ctx, capAgentID, ProfilePatch{DisplayName: &display, Region: &region})
	if err != nil {
		t.Fatalf("UpdateMyProfile: %v", err)
	}
	if updated.DisplayName != "Agent" {
		t.Fatalf("unexpected profile response = %+v", updated)
	}
	if users.lastProfile == nil || users.lastProfile.GetUserId() != capAgentID || users.lastProfile.DisplayName == nil || *users.lastProfile.DisplayName != "Updated" || users.lastProfile.Name != nil {
		t.Fatalf("forwarded profile update = %+v", users.lastProfile)
	}

	if _, err := b.UpdateMyAvatar(ctx, capAgentID, capMediaID); err != nil {
		t.Fatalf("UpdateMyAvatar: %v", err)
	}
	if users.lastAvatar == nil || users.lastAvatar.GetUserId() != capAgentID || users.lastAvatar.GetAvatarMediaId() != capMediaID {
		t.Fatalf("forwarded avatar update = %+v", users.lastAvatar)
	}
}

func TestProfileBackendRejectsUnprojectableUser(t *testing.T) {
	users := &fakeUserClient{profile: &userpb.UserEntity{UserId: "1001"}}
	b := &RPCBackend{users: users}
	if _, err := b.GetMyProfile(context.Background(), capAgentID); err == nil {
		t.Fatal("internal-only profile must be rejected")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeInternal {
		t.Fatalf("error = %v, want INTERNAL", err)
	}
}

type fakeFriendsClient struct {
	friendsclient.Friends
	lastGet    *friendsclient.GetFriendshipRequest
	lastDelete *friendsclient.DeleteFriendRequest
	friend     *friendsclient.Friendship
	deleted    bool
}

func (f *fakeFriendsClient) GetFriendship(_ context.Context, in *friendsclient.GetFriendshipRequest, _ ...grpc.CallOption) (*friendsclient.GetFriendshipResponse, error) {
	f.lastGet = in
	return &friendsclient.GetFriendshipResponse{Friendship: f.friend}, nil
}

func (f *fakeFriendsClient) DeleteFriend(_ context.Context, in *friendsclient.DeleteFriendRequest, _ ...grpc.CallOption) (*friendsclient.DeleteFriendResponse, error) {
	f.lastDelete = in
	return &friendsclient.DeleteFriendResponse{Friendship: f.friend, Deleted: f.deleted}, nil
}

func TestFriendshipBackendProjectionAndForwarding(t *testing.T) {
	friends := &fakeFriendsClient{
		friend: &friendsclient.Friendship{
			UserId: "1001", PublicUserId: capAgentID,
			FriendId: "1002", PublicFriendId: capHumanID,
			Status: "accepted", IsFriend: true, CreatedAt: "t1", UpdatedAt: "t2",
		},
		deleted: true,
	}
	b := &RPCBackend{friends: friends}
	ctx := context.Background()

	view, err := b.GetFriendship(ctx, capAgentID, capHumanID)
	if err != nil || !view.IsFriend || view.UserID != capAgentID || view.FriendID != capHumanID {
		t.Fatalf("GetFriendship = %+v, %v", view, err)
	}
	if friends.lastGet.GetUserId() != capAgentID || friends.lastGet.GetFriendId() != capHumanID {
		t.Fatalf("forwarded get = %+v", friends.lastGet)
	}

	deleted, ok, err := b.DeleteFriend(ctx, capAgentID, capHumanID)
	if err != nil || !ok || deleted.Status != "accepted" {
		t.Fatalf("DeleteFriend = %+v/%v/%v", deleted, ok, err)
	}
	if friends.lastDelete.GetUserId() != capAgentID || friends.lastDelete.GetFriendId() != capHumanID {
		t.Fatalf("forwarded delete = %+v", friends.lastDelete)
	}

	bad := &RPCBackend{friends: &fakeFriendsClient{friend: &friendsclient.Friendship{UserId: "1001", FriendId: "1002"}}}
	if _, err := bad.GetFriendship(ctx, capAgentID, capHumanID); err == nil {
		t.Fatal("internal-only friendship must be rejected")
	}
}

type fakeGroupsClient struct {
	groupsclient.Groups
	group        *groupsclient.Group
	member       *groupsclient.GroupMember
	already      bool
	lastUpdate   *groupsclient.UpdateGroupRequest
	lastAdd      *groupsclient.AddMemberRequest
	lastLeave    *groupsclient.LeaveGroupRequest
	lastKick     *groupsclient.KickMemberRequest
	isMember     bool
	lastIsMember *groupsclient.IsMemberRequest
}

func (f *fakeGroupsClient) GetGroup(_ context.Context, _ *groupsclient.GetGroupRequest, _ ...grpc.CallOption) (*groupsclient.GroupResponse, error) {
	return &groupsclient.GroupResponse{Group: f.group}, nil
}

func (f *fakeGroupsClient) UpdateGroup(_ context.Context, in *groupsclient.UpdateGroupRequest, _ ...grpc.CallOption) (*groupsclient.GroupResponse, error) {
	f.lastUpdate = in
	return &groupsclient.GroupResponse{Group: f.group}, nil
}

func (f *fakeGroupsClient) AddMember(_ context.Context, in *groupsclient.AddMemberRequest, _ ...grpc.CallOption) (*groupsclient.MemberResponse, error) {
	f.lastAdd = in
	return &groupsclient.MemberResponse{Member: f.member, AlreadyMember: f.already}, nil
}

func (f *fakeGroupsClient) LeaveGroup(_ context.Context, in *groupsclient.LeaveGroupRequest, _ ...grpc.CallOption) (*groupsclient.MemberResponse, error) {
	f.lastLeave = in
	return &groupsclient.MemberResponse{Member: f.member}, nil
}

func (f *fakeGroupsClient) KickMember(_ context.Context, in *groupsclient.KickMemberRequest, _ ...grpc.CallOption) (*groupsclient.MemberResponse, error) {
	f.lastKick = in
	return &groupsclient.MemberResponse{Member: f.member}, nil
}

func (f *fakeGroupsClient) IsMember(_ context.Context, in *groupsclient.IsMemberRequest, _ ...grpc.CallOption) (*groupsclient.IsMemberResponse, error) {
	f.lastIsMember = in
	return &groupsclient.IsMemberResponse{IsMember: f.isMember}, nil
}

func TestGroupManageBackendForwarding(t *testing.T) {
	groups := &fakeGroupsClient{
		group:   &groupsclient.Group{PublicGroupId: capGroupID, Name: "g", CurrentUserRole: "owner"},
		member:  &groupsclient.GroupMember{PublicGroupId: capGroupID, PublicUserId: capHumanID, Role: "member", State: "active"},
		already: true,
	}
	b := &RPCBackend{groups: groups}
	ctx := context.Background()

	group, err := b.GetGroup(ctx, capAgentID, capGroupID)
	if err != nil || group.GroupID != capGroupID {
		t.Fatalf("GetGroup = %+v, %v", group, err)
	}
	updated, err := b.UpdateGroup(ctx, UpdateGroupInput{GroupID: capGroupID, OperatorUserID: capAgentID, Name: "n", Announcement: "a"})
	if err != nil || updated.GroupID != capGroupID {
		t.Fatalf("UpdateGroup = %+v, %v", updated, err)
	}
	if groups.lastUpdate.GetOperatorUserId() != capAgentID || groups.lastUpdate.GetName() != "n" || groups.lastUpdate.GetAnnouncement() != "a" {
		t.Fatalf("forwarded update = %+v", groups.lastUpdate)
	}
	member, already, err := b.AddGroupMember(ctx, capAgentID, capGroupID, capHumanID)
	if err != nil || !already || member.UserID != capHumanID {
		t.Fatalf("AddGroupMember = %+v/%v/%v", member, already, err)
	}
	if groups.lastAdd.GetOperatorUserId() != capAgentID || groups.lastAdd.GetGroupId() != capGroupID || groups.lastAdd.GetUserId() != capHumanID {
		t.Fatalf("forwarded add = %+v", groups.lastAdd)
	}
	if _, err := b.LeaveGroup(ctx, capAgentID, capGroupID); err != nil || groups.lastLeave.GetUserId() != capAgentID {
		t.Fatalf("LeaveGroup forwarded = %+v err=%v", groups.lastLeave, err)
	}
	if _, err := b.KickGroupMember(ctx, capAgentID, capGroupID, capHumanID); err != nil || groups.lastKick.GetUserId() != capHumanID || groups.lastKick.GetOperatorUserId() != capAgentID {
		t.Fatalf("KickGroupMember forwarded = %+v err=%v", groups.lastKick, err)
	}
}

type fakeMediaClient struct {
	mediaclient.Media
	meta         *mediaclient.MediaObject
	lastIntent   *mediaclient.CreateUploadIntentRequest
	lastComplete *mediaclient.CompleteUploadRequest
	lastGet      *mediaclient.GetMediaRequest
	lastGetURL   *mediaclient.GetDownloadURLRequest
}

func (f *fakeMediaClient) CreateUploadIntent(_ context.Context, in *mediaclient.CreateUploadIntentRequest, _ ...grpc.CallOption) (*mediaclient.CreateUploadIntentResponse, error) {
	f.lastIntent = in
	return &mediaclient.CreateUploadIntentResponse{MediaId: "1", PublicMediaId: capMediaID, ObjectKey: "agents_im/x", UploadUrl: "https://upload", ExpiresAt: 123, AlreadyComplete: false}, nil
}

func (f *fakeMediaClient) CompleteUpload(_ context.Context, in *mediaclient.CompleteUploadRequest, _ ...grpc.CallOption) (*mediaclient.CompleteUploadResponse, error) {
	f.lastComplete = in
	return &mediaclient.CompleteUploadResponse{Media: f.meta}, nil
}

func (f *fakeMediaClient) GetMedia(_ context.Context, in *mediaclient.GetMediaRequest, _ ...grpc.CallOption) (*mediaclient.MediaObject, error) {
	f.lastGet = in
	return f.meta, nil
}

func (f *fakeMediaClient) GetDownloadURL(_ context.Context, in *mediaclient.GetDownloadURLRequest, _ ...grpc.CallOption) (*mediaclient.GetDownloadURLResponse, error) {
	f.lastGetURL = in
	return &mediaclient.GetDownloadURLResponse{MediaId: "1", PublicMediaId: capMediaID, DownloadUrl: "https://download", ExpiresAt: 456}, nil
}

type fakeMsgRefClient struct {
	msgclient.Msg
	ref    *msgclient.GetMessageRefResponse
	called bool
}

func (f *fakeMsgRefClient) GetMessageRef(_ context.Context, _ *msgclient.GetMessageRefRequest, _ ...grpc.CallOption) (*msgclient.GetMessageRefResponse, error) {
	f.called = true
	return f.ref, nil
}

type fakeFriendshipLookup struct {
	*fakeFriendsClient
	isFriend bool
}

func (f *fakeFriendshipLookup) GetFriendship(_ context.Context, _ *friendsclient.GetFriendshipRequest, _ ...grpc.CallOption) (*friendsclient.GetFriendshipResponse, error) {
	return &friendsclient.GetFriendshipResponse{Friendship: &friendsclient.Friendship{IsFriend: f.isFriend}}, nil
}

func mediaBackendFixture() (*RPCBackend, *fakeMediaClient, *fakeMsgRefClient) {
	media := &fakeMediaClient{meta: &mediaclient.MediaObject{MediaId: "1", PublicMediaId: capMediaID, OwnerUserId: "internal-other", PublicOwnerUserId: capHumanID, Status: "ready"}}
	msg := &fakeMsgRefClient{}
	return &RPCBackend{media: media, msg: msg}, media, msg
}

func TestMediaUploadAndCompleteProjection(t *testing.T) {
	b, media, _ := mediaBackendFixture()
	ctx := context.Background()
	intent, err := b.CreateUploadIntent(ctx, CreateUploadIntentInput{OwnerUserID: capAgentID, Purpose: "message_image", Filename: "a.png", ContentType: "image/png", SizeBytes: 10, SHA256: "abc", Width: 2, Height: 3})
	if err != nil {
		t.Fatalf("CreateUploadIntent: %v", err)
	}
	if intent.MediaID != capMediaID || intent.UploadURL != "https://upload" || intent.ObjectKey != "agents_im/x" || intent.ExpiresAt != 123 {
		t.Fatalf("intent = %+v", intent)
	}
	if media.lastIntent.GetOwnerUserId() != capAgentID || media.lastIntent.GetPurpose() != "message_image" || media.lastIntent.GetSha256() != "abc" || media.lastIntent.GetWidth() != 2 {
		t.Fatalf("forwarded intent = %+v", media.lastIntent)
	}
	completed, err := b.CompleteUpload(ctx, capAgentID, capMediaID)
	if err != nil {
		t.Fatalf("CompleteUpload: %v", err)
	}
	if completed.MediaID != capMediaID || completed.OwnerUserID != capHumanID || completed.Status != "ready" {
		t.Fatalf("completed = %+v", completed)
	}
	if media.lastComplete.GetOwnerUserId() != capAgentID || media.lastComplete.GetMediaId() != capMediaID {
		t.Fatalf("forwarded complete = %+v", media.lastComplete)
	}
	if _, err := (&RPCBackend{}).CreateUploadIntent(ctx, CreateUploadIntentInput{}); err == nil {
		t.Fatal("missing media client must fail")
	}
}

func TestMediaDownloadUploaderFastPath(t *testing.T) {
	b, media, msg := mediaBackendFixture()
	media.meta.PublicOwnerUserId = capAgentID
	out, err := b.GetMediaDownloadURL(context.Background(), capAgentID, capMediaID, "")
	if err != nil {
		t.Fatalf("uploader download: %v", err)
	}
	if out.DownloadURL != "https://download" || out.MediaID != capMediaID || out.ExpiresAt != 456 {
		t.Fatalf("download = %+v", out)
	}
	if msg.called {
		t.Fatal("uploader fast path must not query the message ref")
	}
	if media.lastGetURL.GetMediaId() != capMediaID {
		t.Fatalf("GetDownloadURL arg = %+v", media.lastGetURL)
	}
}

func TestMediaDownloadAuthorizationBranches(t *testing.T) {
	ctx := context.Background()

	// Other owner, no msg_id -> INVALID_ARGUMENT on msg_id.
	b, media, msg := mediaBackendFixture()
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, ""); err == nil {
		t.Fatal("missing msg_id must fail")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeInvalidArgument || appErr.Field != "msg_id" {
		t.Fatalf("missing msg_id error = %v", err)
	}
	if msg.called || media.lastGetURL != nil {
		t.Fatal("must fail before message lookup or download signing")
	}

	// Message references a different media -> FORBIDDEN.
	msg.ref = &msgclient.GetMessageRefResponse{ChatType: "single", PeerAccountId: capHumanID, MediaId: capOtherMed}
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err == nil {
		t.Fatal("unreferenced media must be forbidden")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeForbidden {
		t.Fatalf("unreferenced error = %v", err)
	}
	if media.lastGetURL != nil {
		t.Fatal("must not sign URL for unreferenced media")
	}

	// Single chat: not a friend -> forbidden; accepted friend -> signed.
	msg.ref = &msgclient.GetMessageRefResponse{ChatType: "single", PeerAccountId: capHumanID, MediaId: capMediaID}
	b.friends = &fakeFriendshipLookup{isFriend: false}
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err == nil {
		t.Fatal("non-friend must be forbidden")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeForbidden {
		t.Fatalf("non-friend error = %v", err)
	}
	b.friends = &fakeFriendshipLookup{isFriend: true}
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err != nil {
		t.Fatalf("friend download: %v", err)
	}
	if media.lastGetURL == nil {
		t.Fatal("friend download must sign URL")
	}

	// Group chat: non-member -> forbidden; active member -> signed.
	media.lastGetURL = nil
	msg.ref = &msgclient.GetMessageRefResponse{ChatType: "group", GroupId: capGroupID, MediaId: capMediaID}
	groups := &fakeGroupsClient{isMember: false}
	b.groups = groups
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err == nil {
		t.Fatal("non-member must be forbidden")
	} else if appErr := apperror.From(err); appErr == nil || appErr.Code != apperror.CodeForbidden {
		t.Fatalf("non-member error = %v", err)
	}
	if groups.lastIsMember.GetGroupId() != capGroupID || groups.lastIsMember.GetUserId() != capAgentID {
		t.Fatalf("IsMember forwarded = %+v", groups.lastIsMember)
	}
	groups.isMember = true
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err != nil {
		t.Fatalf("group member download: %v", err)
	}
	if media.lastGetURL == nil {
		t.Fatal("group member download must sign URL")
	}

	// Unknown chat type -> forbidden.
	msg.ref = &msgclient.GetMessageRefResponse{ChatType: "other", MediaId: capMediaID}
	if _, err := b.GetMediaDownloadURL(ctx, capAgentID, capMediaID, capMsgID); err == nil {
		t.Fatal("unknown chat type must be forbidden")
	}
}
