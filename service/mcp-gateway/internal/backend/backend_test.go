package backend

import (
	"testing"

	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
)

const (
	agentID = "agt_AAAAAAAAAAAAAAAAAAAAAA"
	humanID = "hum_BBBBBBBBBBBBBBBBBBBBBB"
	groupID = "grp_CCCCCCCCCCCCCCCCCCCCCC"
	msgID   = "msg_DDDDDDDDDDDDDDDDDDDDDD"
)

func TestPublicIDValidation(t *testing.T) {
	if !IsAccountPublicID(agentID) || !IsAccountPublicID(humanID) || IsAccountPublicID("1001") {
		t.Fatal("account public id validation")
	}
	if !IsGroupPublicID(groupID) || IsGroupPublicID("group:1") {
		t.Fatal("group public id validation")
	}
	if !IsMessagePublicID(msgID) || IsMessagePublicID("123") {
		t.Fatal("message public id validation")
	}
}

func TestValidConversationID(t *testing.T) {
	for _, value := range []string{
		"group:" + groupID,
		"single:" + agentID + ":" + humanID,
		"single:" + humanID + ":" + agentID,
	} {
		if !ValidConversationID(value) {
			t.Fatalf("%q must be valid", value)
		}
	}
	for _, value := range []string{
		"", "single:1001:1002", "group:123", "single:" + agentID,
		"group:" + groupID + ":x", "conv_x",
	} {
		if ValidConversationID(value) {
			t.Fatalf("%q must be rejected", value)
		}
	}
}

func TestMessageFromPBDropsInternalOnlyProjection(t *testing.T) {
	internal := &msgpb.Message{
		ServerMsgId: "123", SenderId: "1001", ConversationId: "single:1001:1002",
	}
	if _, ok := messageFromPB(internal); ok {
		t.Fatal("message without public projection must be dropped")
	}

	public := &msgpb.Message{
		ServerMsgId: msgID, PublicServerMsgId: msgID,
		SenderId: "1001", PublicSenderId: agentID,
		ReceiverId: "1002", PublicReceiverId: humanID,
		ConversationId: "single:" + agentID + ":" + humanID,
		Seq:            3, ChatType: "single", ContentType: "text", Content: "hi",
	}
	message, ok := messageFromPB(public)
	if !ok {
		t.Fatal("public message must project")
	}
	if message.SenderID != agentID || message.ReceiverID != humanID || message.GroupID != "" {
		t.Fatalf("projected message = %+v", message)
	}
}

func TestMessageFromPBKeepsGroupIDs(t *testing.T) {
	public := &msgpb.Message{
		PublicServerMsgId: msgID, PublicSenderId: agentID,
		PublicGroupId: groupID, ConversationId: "group:" + groupID,
		Seq: 1, ChatType: "group",
		MediaUrl: "https://download.example/x", MediaUrlExpiresAt: 99,
	}
	message, ok := messageFromPB(public)
	if !ok || message.GroupID != groupID {
		t.Fatalf("group message = %+v ok=%v", message, ok)
	}
	if message.MediaURL != "https://download.example/x" || message.MediaURLExpiresAt != 99 {
		t.Fatalf("media url projection = %+v", message)
	}
}
