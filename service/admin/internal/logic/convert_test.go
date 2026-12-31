package logic

import (
	"testing"

	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// TestAdminUserPBProjectsPublicID 钉住 issue #704 的对齐点：admin 聚合里的账号
// 引用一律取 public id，旧数据（无 public id）回落到内部 id。
func TestAdminUserPBProjectsPublicID(t *testing.T) {
	user := adminUserPB(&userpb.UserEntity{
		UserId:              "1001",
		PublicUserId:        "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Email:               "alice@test.local",
		PublicAvatarMediaId: "med_BBBBBBBBBBBBBBBBBBBBBB",
		AvatarMediaId:       "9001",
	})
	if user.GetUserId() != "hum_AAAAAAAAAAAAAAAAAAAAAA" || user.GetAccountId() != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("user id = %q, account id = %q", user.GetUserId(), user.GetAccountId())
	}
	if user.GetEmail() != "alice@test.local" {
		t.Fatalf("email = %q", user.GetEmail())
	}
	if user.GetAvatarMediaId() != "med_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("avatar media id = %q", user.GetAvatarMediaId())
	}

	legacy := adminUserPB(&userpb.UserEntity{UserId: "1001", Email: "legacy@test.local"})
	if legacy.GetUserId() != "1001" {
		t.Fatalf("legacy user id = %q, want internal fallback", legacy.GetUserId())
	}
}

// TestAdminMessagePBProjectsPublicRefs 钉住消息对齐：server_msg_id=msg_...、
// 发送/接收/群/触发消息都取 public id，内容仍做敏感词脱敏。
func TestAdminMessagePBProjectsPublicRefs(t *testing.T) {
	message := adminMessagePB(&msgpb.Message{
		ServerMsgId:       "7001",
		PublicServerMsgId: "msg_AAAAAAAAAAAAAAAAAAAAAA",
		ConversationId:    "single:hum_AAAAAAAAAAAAAAAAAAAAAA:hum_BBBBBBBBBBBBBBBBBBBBBB",
		SenderId:          "1001",
		PublicSenderId:    "hum_AAAAAAAAAAAAAAAAAAAAAA",
		ReceiverId:        "2002",
		PublicReceiverId:  "hum_BBBBBBBBBBBBBBBBBBBBBB",
		Content:           "password=hunter2 hello",
	})
	if message.GetServerMsgId() != "msg_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("server msg id = %q", message.GetServerMsgId())
	}
	if message.GetSenderId() != "hum_AAAAAAAAAAAAAAAAAAAAAA" || message.GetReceiverId() != "hum_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("sender/receiver = %q/%q", message.GetSenderId(), message.GetReceiverId())
	}
	if message.GetContent() != "[REDACTED] hello" {
		t.Fatalf("sanitized content = %q", message.GetContent())
	}
}

func TestPublicOrInternalPrefersPublic(t *testing.T) {
	if got := publicOrInternal("hum_A", "1001"); got != "hum_A" {
		t.Fatalf("publicOrInternal = %q", got)
	}
	if got := publicOrInternal("  ", "1001"); got != "1001" {
		t.Fatalf("publicOrInternal fallback = %q", got)
	}
}
