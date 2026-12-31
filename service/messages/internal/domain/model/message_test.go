package model_test

import (
	"errors"
	"testing"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

func mustContent(t *testing.T, contentType, raw string) model.Content {
	t.Helper()
	content, err := model.NewContent(contentType, raw)
	if err != nil {
		t.Fatalf("NewContent(%q): %v", contentType, err)
	}
	return content
}

func mustConversation(t *testing.T, chatType model.ChatType, sender, receiver, group string) model.Conversation {
	t.Helper()
	conversation, err := model.NewConversation(chatType, sender, receiver, group)
	if err != nil {
		t.Fatalf("NewConversation: %v", err)
	}
	return conversation
}

func newSingleMessage(t *testing.T) *model.Message {
	t.Helper()
	conversation := mustConversation(t, model.ChatTypeSingle, "usr_alice", "usr_bob", "")
	message, err := model.NewMessage(model.NewMessageParams{
		ID:             model.MessageID(1001),
		ClientMsgID:    "cmid-1",
		SenderID:       "usr_alice",
		ReceiverID:     "usr_bob",
		ChatType:       model.ChatTypeSingle,
		ConversationID: conversation.ID,
		Content:        mustContent(t, "text", "hello"),
		Origin:         model.MessageOriginHuman,
		ClientSendTime: time.UnixMilli(1700000000000).UTC(),
		Participants:   []string{"usr_alice", "usr_bob"},
	})
	if err != nil {
		t.Fatalf("NewMessage: %v", err)
	}
	return message
}

// TestContentRejectsEmpty is the "空内容" invariant: every content kind requires
// a non-blank body, and text keeps its rune limit.
func TestContentRejectsEmpty(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		content     string
	}{
		{name: "text empty", contentType: "text", content: ""},
		{name: "text blank", contentType: "text", content: "   "},
		{name: "image empty", contentType: "image", content: ""},
		{name: "file blank", contentType: "file", content: "  "},
		{name: "at empty", contentType: "at", content: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := model.NewContent(testCase.contentType, testCase.content)
			if err == nil {
				t.Fatal("expected empty content to be rejected")
			}
			if code := domainerrors.CodeOf(err); code != domainerrors.CodeInvalidArgument {
				t.Fatalf("code = %v, want invalid_argument", code)
			}
		})
	}
}

func TestContentRejectsUnknownType(t *testing.T) {
	_, err := model.NewContent("video", "{}")
	if err == nil || err.Error() != "content_type must be text, image, file, or at" {
		t.Fatalf("err = %v, want the content-type contract message", err)
	}
}

func TestNewMessageRejectsEmptyContent(t *testing.T) {
	conversation := mustConversation(t, model.ChatTypeSingle, "usr_alice", "usr_bob", "")
	_, err := model.NewMessage(model.NewMessageParams{
		ID:             model.MessageID(1),
		ClientMsgID:    "cmid-1",
		SenderID:       "usr_alice",
		ReceiverID:     "usr_bob",
		ChatType:       model.ChatTypeSingle,
		ConversationID: conversation.ID,
		// Content deliberately zero-valued.
		Origin: model.MessageOriginHuman,
	})
	if err == nil {
		t.Fatal("expected a message without content to be rejected")
	}
	if code := domainerrors.CodeOf(err); code != domainerrors.CodeInvalidArgument {
		t.Fatalf("code = %v, want invalid_argument", code)
	}
}

// TestMessageSeqInvariants covers the "非法 seq" invariant: a sequence is
// assigned exactly once and must be positive.
func TestMessageSeqInvariants(t *testing.T) {
	message := newSingleMessage(t)
	if message.Seq != 0 {
		t.Fatalf("new message seq = %d, want 0 (unassigned)", message.Seq)
	}
	if err := message.AssignSeq(0); err == nil {
		t.Fatal("AssignSeq(0) must be rejected")
	}
	if err := message.AssignSeq(model.Seq(-3)); err == nil {
		t.Fatal("AssignSeq(negative) must be rejected")
	}
	if err := message.AssignSeq(model.Seq(7)); err != nil {
		t.Fatalf("AssignSeq(7): %v", err)
	}
	if err := message.AssignSeq(model.Seq(8)); err == nil {
		t.Fatal("re-assigning a seq must be rejected")
	}

	if _, err := model.NewSeq(0); err == nil {
		t.Fatal("NewSeq(0) must be rejected")
	}
	if _, err := model.NewSeq(-1); err == nil {
		t.Fatal("NewSeq(negative) must be rejected")
	}
}

// TestMessageRejectsNonParticipant covers the "越权" invariant used by
// user-scoped message operations.
func TestMessageRejectsNonParticipant(t *testing.T) {
	message := newSingleMessage(t)
	if err := message.RequireParticipant("usr_alice"); err != nil {
		t.Fatalf("sender must be a participant: %v", err)
	}
	if err := message.RequireParticipant("usr_bob"); err != nil {
		t.Fatalf("receiver must be a participant: %v", err)
	}
	err := message.RequireParticipant("usr_mallory")
	if err == nil {
		t.Fatal("non-participant must be rejected")
	}
	if !errors.Is(err, domainerrors.ErrForbidden) {
		t.Fatalf("err = %v, want forbidden", err)
	}
}

func TestMessageRejectsSingleChatShapeViolations(t *testing.T) {
	conversation := mustConversation(t, model.ChatTypeSingle, "usr_alice", "usr_bob", "")
	base := model.NewMessageParams{
		ID:             model.MessageID(1),
		ClientMsgID:    "cmid-1",
		SenderID:       "usr_alice",
		ReceiverID:     "usr_bob",
		ChatType:       model.ChatTypeSingle,
		ConversationID: conversation.ID,
		Content:        mustContent(t, "text", "hello"),
		Origin:         model.MessageOriginHuman,
	}

	self := base
	self.ReceiverID = "usr_alice"
	if _, err := model.NewMessage(self); err == nil || err.Error() != "sender_id and receiver_id must be different" {
		t.Fatalf("self send err = %v", err)
	}

	withGroup := base
	withGroup.GroupID = "grp_1"
	if _, err := model.NewMessage(withGroup); err == nil || err.Error() != "group_id must be empty for single chat" {
		t.Fatalf("single+group err = %v", err)
	}

	noReceiver := base
	noReceiver.ReceiverID = "  "
	if _, err := model.NewMessage(noReceiver); err == nil || err.Error() != "receiver_id is required" {
		t.Fatalf("missing receiver err = %v", err)
	}
}

func TestMessageVisibleUserIDsAreSortedAndDeduplicated(t *testing.T) {
	message := newSingleMessage(t)
	message.Participants = []string{"usr_bob", " usr_alice ", "usr_bob", ""}
	got := message.VisibleUserIDs()
	want := []string{"usr_alice", "usr_bob"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("visible users = %v, want %v", got, want)
	}
}

// TestMessagePayloadHashIsStable pins the idempotency fingerprint format: a
// stored row's hash must stay comparable across refactors (rows already carry
// hashes produced by the pre-DDD implementation).
func TestMessagePayloadHashIsStable(t *testing.T) {
	message := newSingleMessage(t)
	first := message.ComputePayloadHash()
	second := message.ComputePayloadHash()
	if first != second {
		t.Fatalf("payload hash is not deterministic: %q vs %q", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("payload hash len = %d, want 64 hex chars", len(first))
	}

	changed := newSingleMessage(t)
	changed.Content = mustContent(t, "text", "hello!")
	if changed.ComputePayloadHash() == first {
		t.Fatal("different content must produce a different payload hash")
	}
}

func TestMessageSendTimeFallsBackToServerReceiveTime(t *testing.T) {
	message := newSingleMessage(t)
	message.ServerReceivedAt = time.UnixMilli(1700000000123).UTC()
	message.ClientSendTime = time.Time{}
	if got := message.SendTimeMillis(); got != 1700000000123 {
		t.Fatalf("send time = %d, want server receive time", got)
	}
	message.ClientSendTime = time.UnixMilli(1700000000456).UTC()
	if got := message.SendTimeMillis(); got != 1700000000456 {
		t.Fatalf("send time = %d, want client send time", got)
	}
}

func TestAgentMetadataRules(t *testing.T) {
	if _, err := model.NewAgentMetadata(model.MessageOriginHuman, "usr_alice", model.AgentMetadata{AgentRunID: "run-1"}); err == nil {
		t.Fatal("human message must reject agent metadata")
	}
	metadata, err := model.NewAgentMetadata(model.MessageOriginAI, "agent_1", model.AgentMetadata{})
	if err != nil {
		t.Fatalf("ai metadata: %v", err)
	}
	if metadata.AgentAccountID != "agent_1" {
		t.Fatalf("agent account = %q, want sender default", metadata.AgentAccountID)
	}
	if _, err := model.NewAgentMetadata(model.MessageOriginAI, "agent_1", model.AgentMetadata{AgentAccountID: "agent_2"}); err == nil {
		t.Fatal("agent account must match sender")
	}
}
