package gateway_test

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/gateway"
)

const (
	parityFriendID = "hum_BBBBBBBBBBBBBBBBBBBBBB"
	parityGroupID  = "grp_CCCCCCCCCCCCCCCCCCCCCC"
	parityMsgID    = "msg_DDDDDDDDDDDDDDDDDDDDDD"
	parityMediaID  = "med_EEEEEEEEEEEEEEEEEEEEEE"
)

// parityBackend embeds the baseline fakeBackend and adds the issue #715
// capability ports with recording fields so the gateway tests can assert what
// each MCP handler forwarded.
type parityBackend struct {
	*fakeBackend
	lastPatch        backend.ProfilePatch
	lastAvatar       string
	lastFriendTarget string
	lastGroupUpdate  backend.UpdateGroupInput
	lastAddMember    [3]string
	lastKick         [3]string
	lastLeave        [2]string
	lastUpload       backend.CreateUploadIntentInput
	lastComplete     [2]string
	lastDownload     [3]string
	err              error
}

func (p *parityBackend) GetMyProfile(_ context.Context, userID string) (*backend.UserProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &backend.UserProfile{UserID: userID, Email: "agent@example.test", DisplayName: "Agent"}, nil
}

func (p *parityBackend) GetUserProfile(_ context.Context, userID string) (*backend.UserProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &backend.UserProfile{UserID: userID, DisplayName: "Peer"}, nil
}

func (p *parityBackend) GetUserByEmail(_ context.Context, email string) (*backend.UserProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &backend.UserProfile{UserID: parityFriendID, Email: email, DisplayName: "Peer"}, nil
}

func (p *parityBackend) UpdateMyProfile(_ context.Context, userID string, patch backend.ProfilePatch) (*backend.UserProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastPatch = patch
	return &backend.UserProfile{UserID: userID, DisplayName: "Updated"}, nil
}

func (p *parityBackend) UpdateMyAvatar(_ context.Context, userID, mediaID string) (*backend.UserProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastAvatar = mediaID
	return &backend.UserProfile{UserID: userID, AvatarMediaID: mediaID}, nil
}

func (p *parityBackend) GetFriendship(_ context.Context, userID, friendID string) (*backend.Friendship, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &backend.Friendship{UserID: userID, FriendID: friendID, Status: "accepted", IsFriend: true}, nil
}

func (p *parityBackend) DeleteFriend(_ context.Context, userID, friendID string) (*backend.Friendship, bool, error) {
	if p.err != nil {
		return nil, false, p.err
	}
	p.lastFriendTarget = friendID
	return &backend.Friendship{UserID: userID, FriendID: friendID, Status: "deleted"}, true, nil
}

func (p *parityBackend) GetGroup(_ context.Context, userID, groupID string) (*backend.Group, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &backend.Group{GroupID: groupID, Name: "Parity Group", CurrentUserRole: "owner"}, nil
}

func (p *parityBackend) UpdateGroup(_ context.Context, in backend.UpdateGroupInput) (*backend.Group, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastGroupUpdate = in
	return &backend.Group{GroupID: in.GroupID, Name: in.Name, Announcement: in.Announcement, CurrentUserRole: "owner"}, nil
}

func (p *parityBackend) AddGroupMember(_ context.Context, operatorUserID, groupID, userID string) (*backend.GroupMember, bool, error) {
	if p.err != nil {
		return nil, false, p.err
	}
	p.lastAddMember = [3]string{operatorUserID, groupID, userID}
	memberID := userID
	if memberID == "" {
		memberID = operatorUserID
	}
	return &backend.GroupMember{UserID: memberID, State: "active"}, false, nil
}

func (p *parityBackend) LeaveGroup(_ context.Context, userID, groupID string) (*backend.GroupMember, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastLeave = [2]string{userID, groupID}
	return &backend.GroupMember{UserID: userID, State: "left"}, nil
}

func (p *parityBackend) KickGroupMember(_ context.Context, operatorUserID, groupID, userID string) (*backend.GroupMember, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastKick = [3]string{operatorUserID, groupID, userID}
	return &backend.GroupMember{UserID: userID, State: "left"}, nil
}

func (p *parityBackend) CreateUploadIntent(_ context.Context, in backend.CreateUploadIntentInput) (*backend.UploadIntent, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastUpload = in
	return &backend.UploadIntent{MediaID: parityMediaID, ObjectKey: "agents_im/abc", UploadURL: "https://upload.example/put", ExpiresAt: 1234}, nil
}

func (p *parityBackend) CompleteUpload(_ context.Context, userID, mediaID string) (*backend.MediaObject, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastComplete = [2]string{userID, mediaID}
	return &backend.MediaObject{MediaID: mediaID, OwnerUserID: userID, Purpose: "message_image", Status: "ready", SizeBytes: 10}, nil
}

func (p *parityBackend) GetMediaDownloadURL(_ context.Context, userID, mediaID, msgID string) (*backend.MediaDownloadURL, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.lastDownload = [3]string{userID, mediaID, msgID}
	return &backend.MediaDownloadURL{MediaID: mediaID, DownloadURL: "https://download.example/get", ExpiresAt: 999}, nil
}

type parityEnv struct {
	*testEnv
	parity *parityBackend
}

func newParityEnv(t *testing.T) *parityEnv {
	t.Helper()
	cfg := config.Config{
		Name:       "mcp-gateway",
		PublicURL:  testPublic,
		IssuerURL:  testIssuer,
		DataSource: "postgres://test",
		TokenAuth:  appconfig.JWTAuthConfig{AccessSecret: "test-secret", AccessExpire: 3600},
		RateLimit:  config.RateLimitConfig{RPS: 1000, Burst: 1000, MaxBuckets: 1000},
	}
	be := &parityBackend{fakeBackend: &fakeBackend{}}
	audit := &fakeAudit{}
	tokens := token.NewHMACTokenManager(cfg.TokenAuth.AccessSecret, time.Hour)
	validator := auth.New(tokens, cfg.PublicURL, cfg.IssuerURL, cfg.PublicURL+"/.well-known/oauth-protected-resource", revocationFake{active: true})
	srv := gateway.New(gateway.Options{
		Config:    cfg,
		Backend:   be,
		Audit:     audit,
		Validator: validator,
		Logger:    log.New(io.Discard, "", 0),
	})
	return &parityEnv{
		testEnv: &testEnv{handler: srv.Handler(), tokens: tokens, audit: audit},
		parity:  be,
	}
}

func TestUserCapabilityToolsListedWithScopesAndAnnotations(t *testing.T) {
	env := newParityEnv(t)
	tools := env.listTools(t, scope.AgentManage)
	want := map[string]struct {
		scope       string
		readOnly    bool
		destructive bool
	}{
		"get_my_profile":       {scope.AgentManage, true, false},
		"update_my_profile":    {scope.AgentManage, false, true},
		"update_my_avatar":     {scope.AgentManage, false, true},
		"get_user_profile":     {scope.ContactRead, true, false},
		"get_user_by_email":    {scope.ContactRead, true, false},
		"list_my_agents":       {scope.ContactRead, true, false},
		"get_friendship":       {scope.ContactRead, true, false},
		"delete_friend":        {scope.ContactWrite, false, true},
		"create_group":         {scope.GroupWrite, false, false},
		"get_group":            {scope.GroupRead, true, false},
		"update_group":         {scope.GroupWrite, false, true},
		"add_group_member":     {scope.GroupWrite, false, false},
		"leave_group":          {scope.GroupWrite, false, true},
		"kick_group_member":    {scope.GroupWrite, false, true},
		"create_upload_intent": {scope.MediaWrite, false, false},
		"complete_upload":      {scope.MediaWrite, false, true},
		"get_media_url":        {scope.MediaWrite, true, false},
	}
	for name, wantSpec := range want {
		tool := findTool(t, tools, name)
		if got := tool.Meta["agents_im/scope"]; got != wantSpec.scope {
			t.Fatalf("%s scope = %v, want %s", name, got, wantSpec.scope)
		}
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != wantSpec.readOnly {
			t.Fatalf("%s annotations = %+v, want readOnly=%v", name, tool.Annotations, wantSpec.readOnly)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != wantSpec.destructive {
			t.Fatalf("%s annotations = %+v, want destructive=%v", name, tool.Annotations, wantSpec.destructive)
		}
	}
}

func TestProfileToolsUseAuthenticatedAgentAndValidateFields(t *testing.T) {
	env := newParityEnv(t)
	profile := env.callTool(t, scope.AgentManage, "get_my_profile", map[string]any{})
	if profile.IsError {
		t.Fatalf("get_my_profile failed: %s", profile.text())
	}
	data, _ := profile.StructuredContent["profile"].(map[string]any)
	if data["user_id"] != testAgentID || data["email"] != "agent@example.test" {
		t.Fatalf("profile = %+v", profile.StructuredContent)
	}

	emptyUpdate := env.callTool(t, scope.AgentManage, "update_my_profile", map[string]any{})
	assertStructuredError(t, emptyUpdate, "INVALID_ARGUMENT", "", "at least one")

	updated := env.callTool(t, scope.AgentManage, "update_my_profile", map[string]any{
		"display_name": "Updated",
		"region":       "HK",
	})
	if updated.IsError {
		t.Fatalf("update_my_profile failed: %s", updated.text())
	}
	if env.parity.lastPatch.DisplayName == nil || *env.parity.lastPatch.DisplayName != "Updated" {
		t.Fatalf("patch = %+v", env.parity.lastPatch)
	}
	if env.parity.lastPatch.Region == nil || *env.parity.lastPatch.Region != "HK" {
		t.Fatalf("patch region = %+v", env.parity.lastPatch)
	}

	badAvatar := env.callTool(t, scope.AgentManage, "update_my_avatar", map[string]any{"media_id": "123"})
	assertStructuredError(t, badAvatar, "INVALID_ARGUMENT", "media_id", "med_ public id")
	avatar := env.callTool(t, scope.AgentManage, "update_my_avatar", map[string]any{"media_id": parityMediaID})
	if avatar.IsError || env.parity.lastAvatar != parityMediaID {
		t.Fatalf("update_my_avatar = %s avatar=%q", avatar.text(), env.parity.lastAvatar)
	}

	badUser := env.callTool(t, scope.ContactRead, "get_user_profile", map[string]any{"user_id": "123"})
	assertStructuredError(t, badUser, "INVALID_ARGUMENT", "user_id", "hum_/agt_")
	peer := env.callTool(t, scope.ContactRead, "get_user_profile", map[string]any{"user_id": parityFriendID})
	if peer.IsError {
		t.Fatalf("get_user_profile failed: %s", peer.text())
	}
	if email := env.callTool(t, scope.ContactRead, "get_user_by_email", map[string]any{"email": "  "}); email.IsError {
		if errField := email.errorField(); errField["field"] != "email" {
			t.Fatalf("empty email error = %+v", errField)
		}
	} else {
		t.Fatal("empty email must be rejected")
	}
	found := env.callTool(t, scope.ContactRead, "get_user_by_email", map[string]any{"email": "peer@example.test"})
	if found.IsError {
		t.Fatalf("get_user_by_email failed: %s", found.text())
	}
}

func TestFriendshipToolsAndScopeEnforcement(t *testing.T) {
	env := newParityEnv(t)
	state := env.callTool(t, scope.ContactRead, "get_friendship", map[string]any{"user_id": parityFriendID})
	if state.IsError {
		t.Fatalf("get_friendship failed: %s", state.text())
	}
	friendship, _ := state.StructuredContent["friendship"].(map[string]any)
	if friendship["status"] != "accepted" || friendship["is_friend"] != true {
		t.Fatalf("friendship = %+v", friendship)
	}

	self := env.callTool(t, scope.ContactRead, "get_friendship", map[string]any{"user_id": testAgentID})
	assertStructuredError(t, self, "INVALID_ARGUMENT", "user_id", "must not be this agent")

	deleted := env.callTool(t, scope.ContactWrite, "delete_friend", map[string]any{"user_id": parityFriendID})
	if deleted.IsError {
		t.Fatalf("delete_friend failed: %s", deleted.text())
	}
	if env.parity.lastFriendTarget != parityFriendID || deleted.StructuredContent["deleted"] != true {
		t.Fatalf("delete_friend output = %+v target=%q", deleted.StructuredContent, env.parity.lastFriendTarget)
	}
	rec, response := env.mcpCall(t, env.accessToken(t, scope.ContactRead), "tools/call", map[string]any{
		"name":      "delete_friend",
		"arguments": map[string]any{"user_id": parityFriendID},
	})
	if rec.Code != 403 || response.Error == nil || !strings.Contains(response.Error.Message, "insufficient_scope") {
		t.Fatalf("wrong-scope delete_friend = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGroupManageToolsForwardArguments(t *testing.T) {
	env := newParityEnv(t)
	created := env.callTool(t, scope.GroupWrite, "create_group", map[string]any{
		"name":            "Parity Group",
		"member_user_ids": []string{parityFriendID, testAgentID},
	})
	if created.IsError {
		t.Fatalf("create_group failed: %s", created.text())
	}
	if env.parity.lastSend.SenderID != "" {
		t.Fatal("create_group must not send a message")
	}

	group := env.callTool(t, scope.GroupRead, "get_group", map[string]any{"group_id": parityGroupID})
	if group.IsError {
		t.Fatalf("get_group failed: %s", group.text())
	}
	if data, _ := group.StructuredContent["group"].(map[string]any); data["group_id"] != parityGroupID {
		t.Fatalf("get_group output = %+v", group.StructuredContent)
	}
	badGroup := env.callTool(t, scope.GroupRead, "get_group", map[string]any{"group_id": "grp_short"})
	assertStructuredError(t, badGroup, "INVALID_ARGUMENT", "group_id", "grp_ public id")

	noop := env.callTool(t, scope.GroupWrite, "update_group", map[string]any{"group_id": parityGroupID})
	assertStructuredError(t, noop, "INVALID_ARGUMENT", "", "at least one")
	updated := env.callTool(t, scope.GroupWrite, "update_group", map[string]any{
		"group_id":     parityGroupID,
		"name":         "New Name",
		"announcement": "Notice",
	})
	if updated.IsError {
		t.Fatalf("update_group failed: %s", updated.text())
	}
	if env.parity.lastGroupUpdate.OperatorUserID != testAgentID || env.parity.lastGroupUpdate.Name != "New Name" || env.parity.lastGroupUpdate.Announcement != "Notice" {
		t.Fatalf("update_group forwarded = %+v", env.parity.lastGroupUpdate)
	}

	joined := env.callTool(t, scope.GroupWrite, "add_group_member", map[string]any{"group_id": parityGroupID})
	if joined.IsError {
		t.Fatalf("add_group_member self failed: %s", joined.text())
	}
	if env.parity.lastAddMember != [3]string{testAgentID, parityGroupID, ""} {
		t.Fatalf("add_group_member forwarded = %+v", env.parity.lastAddMember)
	}
	added := env.callTool(t, scope.GroupWrite, "add_group_member", map[string]any{"group_id": parityGroupID, "user_id": parityFriendID})
	if added.IsError || env.parity.lastAddMember[2] != parityFriendID {
		t.Fatalf("add_group_member failed: %s forwarded=%+v", added.text(), env.parity.lastAddMember)
	}
	badMember := env.callTool(t, scope.GroupWrite, "add_group_member", map[string]any{"group_id": parityGroupID, "user_id": "bad"})
	assertStructuredError(t, badMember, "INVALID_ARGUMENT", "user_id", "hum_/agt_")

	kicked := env.callTool(t, scope.GroupWrite, "kick_group_member", map[string]any{"group_id": parityGroupID, "user_id": parityFriendID})
	if kicked.IsError || env.parity.lastKick[2] != parityFriendID {
		t.Fatalf("kick_group_member failed: %s forwarded=%+v", kicked.text(), env.parity.lastKick)
	}
	selfKick := env.callTool(t, scope.GroupWrite, "kick_group_member", map[string]any{"group_id": parityGroupID, "user_id": testAgentID})
	assertStructuredError(t, selfKick, "INVALID_ARGUMENT", "user_id", "leave_group")

	left := env.callTool(t, scope.GroupWrite, "leave_group", map[string]any{"group_id": parityGroupID})
	if left.IsError || env.parity.lastLeave != [2]string{testAgentID, parityGroupID} {
		t.Fatalf("leave_group failed: %s forwarded=%+v", left.text(), env.parity.lastLeave)
	}
}

func TestMediaToolsForwardArgumentsAndMapErrors(t *testing.T) {
	env := newParityEnv(t)
	badPurpose := env.callTool(t, scope.MediaWrite, "create_upload_intent", map[string]any{
		"purpose": "agent_skill", "filename": "a.png", "content_type": "image/png", "size_bytes": 3, "sha256": "abc",
	})
	assertStructuredError(t, badPurpose, "INVALID_ARGUMENT", "purpose", "avatar, message_image, message_file")

	intent := env.callTool(t, scope.MediaWrite, "create_upload_intent", map[string]any{
		"purpose":      "message_image",
		"filename":     "a.png",
		"content_type": "image/png",
		"size_bytes":   123,
		"sha256":       "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"width":        10,
		"height":       20,
	})
	if intent.IsError {
		t.Fatalf("create_upload_intent failed: %s", intent.text())
	}
	if intent.StructuredContent["media_id"] != parityMediaID || intent.StructuredContent["upload_url"] != "https://upload.example/put" {
		t.Fatalf("intent = %+v", intent.StructuredContent)
	}
	if env.parity.lastUpload.OwnerUserID != testAgentID || env.parity.lastUpload.Purpose != "message_image" || env.parity.lastUpload.Width != 10 {
		t.Fatalf("intent forwarded = %+v", env.parity.lastUpload)
	}

	badComplete := env.callTool(t, scope.MediaWrite, "complete_upload", map[string]any{"media_id": "42"})
	assertStructuredError(t, badComplete, "INVALID_ARGUMENT", "media_id", "med_ public id")
	completed := env.callTool(t, scope.MediaWrite, "complete_upload", map[string]any{"media_id": parityMediaID})
	if completed.IsError {
		t.Fatalf("complete_upload failed: %s", completed.text())
	}
	if media, _ := completed.StructuredContent["media"].(map[string]any); media["media_id"] != parityMediaID || media["status"] != "ready" {
		t.Fatalf("complete_upload output = %+v", completed.StructuredContent)
	}
	if env.parity.lastComplete != [2]string{testAgentID, parityMediaID} {
		t.Fatalf("complete_upload forwarded = %+v", env.parity.lastComplete)
	}

	badMsg := env.callTool(t, scope.MediaWrite, "get_media_url", map[string]any{"media_id": parityMediaID, "msg_id": "123"})
	assertStructuredError(t, badMsg, "INVALID_ARGUMENT", "msg_id", "msg_ public id")
	download := env.callTool(t, scope.MediaWrite, "get_media_url", map[string]any{"media_id": parityMediaID, "msg_id": parityMsgID})
	if download.IsError {
		t.Fatalf("get_media_url failed: %s", download.text())
	}
	if download.StructuredContent["download_url"] != "https://download.example/get" {
		t.Fatalf("get_media_url output = %+v", download.StructuredContent)
	}
	if env.parity.lastDownload != [3]string{testAgentID, parityMediaID, parityMsgID} {
		t.Fatalf("get_media_url forwarded = %+v", env.parity.lastDownload)
	}

	env.parity.err = apperror.Forbidden("media object is not accessible by requester")
	denied := env.callTool(t, scope.MediaWrite, "get_media_url", map[string]any{"media_id": parityMediaID, "msg_id": parityMsgID})
	assertStructuredError(t, denied, "FORBIDDEN", "", "not accessible")
}
