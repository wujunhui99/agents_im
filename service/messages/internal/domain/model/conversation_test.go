package model_test

import (
	"testing"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

func TestConversationIDSingleIsOrderIndependent(t *testing.T) {
	first, err := model.NewSingleConversationID("usr_bob", "usr_alice")
	if err != nil {
		t.Fatalf("NewSingleConversationID: %v", err)
	}
	second, err := model.NewSingleConversationID("usr_alice", "usr_bob")
	if err != nil {
		t.Fatalf("NewSingleConversationID: %v", err)
	}
	if first != second {
		t.Fatalf("conversation ids differ: %q vs %q", first, second)
	}
	if got := first.String(); got != "single:usr_alice:usr_bob" {
		t.Fatalf("conversation id = %q", got)
	}
	userA, userB, ok := first.SingleParticipants()
	if !ok || userA != "usr_alice" || userB != "usr_bob" {
		t.Fatalf("participants = %q/%q ok=%v", userA, userB, ok)
	}
	if _, ok := first.GroupID(); ok {
		t.Fatal("single conversation must not report a group id")
	}
}

func TestConversationIDGroupAndOpaque(t *testing.T) {
	group, err := model.NewGroupConversationID("grp_1")
	if err != nil {
		t.Fatalf("NewGroupConversationID: %v", err)
	}
	if got := group.String(); got != "group:grp_1" {
		t.Fatalf("group conversation id = %q", got)
	}
	if groupID, ok := group.GroupID(); !ok || groupID != "grp_1" {
		t.Fatalf("group id = %q ok=%v", groupID, ok)
	}
	if _, _, ok := group.SingleParticipants(); ok {
		t.Fatal("group conversation must not report single participants")
	}

	opaque, err := model.ParseConversationID("tenant:abc")
	if err != nil {
		t.Fatalf("ParseConversationID: %v", err)
	}
	if _, _, ok := opaque.SingleParticipants(); ok {
		t.Fatal("opaque id must not parse as a single conversation")
	}
	if _, ok := opaque.GroupID(); ok {
		t.Fatal("opaque id must not parse as a group conversation")
	}

	if _, err := model.ParseConversationID("  "); err == nil {
		t.Fatal("empty conversation id must be rejected")
	}
	if _, err := model.ParseConversationID("bad\x00id"); err == nil {
		t.Fatal("NUL conversation id must be rejected")
	}
}

func TestNewConversationShapeRules(t *testing.T) {
	single, err := model.NewConversation(model.ChatTypeSingle, "usr_alice", "usr_bob", "")
	if err != nil {
		t.Fatalf("single conversation: %v", err)
	}
	if single.ChatType != model.ChatTypeSingle || single.ID.String() != "single:usr_alice:usr_bob" {
		t.Fatalf("single conversation = %+v", single)
	}

	group, err := model.NewConversation(model.ChatTypeGroup, "usr_alice", "", "grp_1")
	if err != nil {
		t.Fatalf("group conversation: %v", err)
	}
	if group.GroupID != "grp_1" || group.ID.String() != "group:grp_1" {
		t.Fatalf("group conversation = %+v", group)
	}

	cases := []struct {
		name     string
		chatType model.ChatType
		sender   string
		receiver string
		group    string
		want     string
	}{
		{name: "unknown chat type", chatType: "channel", sender: "a", receiver: "b", want: "chat_type must be single or group"},
		{name: "single to self", chatType: model.ChatTypeSingle, sender: "a", receiver: "a", want: "sender_id and receiver_id must be different"},
		{name: "single with group", chatType: model.ChatTypeSingle, sender: "a", receiver: "b", group: "g", want: "group_id must be empty for single chat"},
		{name: "single receiver separator", chatType: model.ChatTypeSingle, sender: "a", receiver: "b:c", want: "receiver_id cannot contain ':'"},
		{name: "group with receiver", chatType: model.ChatTypeGroup, sender: "a", receiver: "b", group: "g", want: "receiver_id must be empty for group chat"},
		{name: "group without id", chatType: model.ChatTypeGroup, sender: "a", group: " ", want: "group_id is required"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := model.NewConversation(testCase.chatType, testCase.sender, testCase.receiver, testCase.group)
			if err == nil || err.Error() != testCase.want {
				t.Fatalf("err = %v, want %q", err, testCase.want)
			}
		})
	}
}

// TestReadProgressAdvance covers the mark-read invariants: a watermark may not
// pass the written max seq and may not rewind behind the visibility boundary.
func TestReadProgressAdvance(t *testing.T) {
	progress := model.ReadProgress{
		HasReadSeq:      model.Seq(3),
		MaxSeq:          model.Seq(10),
		VisibleStartSeq: model.Seq(2),
	}

	target, updated, err := progress.Advance(7)
	if err != nil {
		t.Fatalf("Advance(7): %v", err)
	}
	if target != model.Seq(7) || !updated {
		t.Fatalf("target/updated = %d/%v, want 7/true", target, updated)
	}

	// Already covered: not an update.
	if target, updated, err = progress.Advance(3); err != nil || updated || target != 3 {
		t.Fatalf("Advance(3) = %d/%v/%v, want 3/false/nil", target, updated, err)
	}

	// Behind the visibility boundary: clamped forward.
	if target, _, err = progress.Advance(1); err != nil || target != 2 {
		t.Fatalf("Advance(1) = %d/%v, want 2", target, err)
	}

	// Past the written max seq.
	if _, _, err = progress.Advance(11); err == nil || err.Error() != "has_read_seq cannot exceed max_seq" {
		t.Fatalf("Advance(11) err = %v", err)
	}

	// Negative watermark.
	if _, _, err = progress.Advance(-1); err == nil || domainerrors.CodeOf(err) != domainerrors.CodeInvalidArgument {
		t.Fatalf("Advance(-1) err = %v", err)
	}
}

func TestUnreadCount(t *testing.T) {
	cases := []struct {
		max, read, visible, want int64
	}{
		{max: 10, read: 3, visible: 0, want: 7},
		{max: 10, read: 10, visible: 0, want: 0},
		{max: 10, read: 2, visible: 5, want: 5},
		{max: 0, read: 0, visible: 0, want: 0},
	}
	for _, testCase := range cases {
		got := model.UnreadCount(model.Seq(testCase.max), model.Seq(testCase.read), model.Seq(testCase.visible))
		if got != testCase.want {
			t.Fatalf("UnreadCount(%d,%d,%d) = %d, want %d", testCase.max, testCase.read, testCase.visible, got, testCase.want)
		}
	}
}
