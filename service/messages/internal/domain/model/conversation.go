package model

import (
	"strings"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

// Conversation is the messages context's conversation aggregate: the
// deterministic id, the chat shape and the seq watermarks the write path keeps.
type Conversation struct {
	ID          ConversationID
	ChatType    ChatType
	SingleUserA string
	SingleUserB string
	GroupID     string
	MaxSeq      Seq
	ReservedSeq Seq
}

// NewConversation validates the chat shape and derives the conversation id. The
// validation order and messages mirror the pre-DDD normalisation exactly.
func NewConversation(chatType ChatType, senderID, receiverID, groupID string) (Conversation, error) {
	switch chatType {
	case ChatTypeSingle:
		peerID, err := NormalizeConversationComponent(receiverID, "receiver_id")
		if err != nil {
			return Conversation{}, err
		}
		if senderID == peerID {
			return Conversation{}, domainerrors.InvalidArgument("sender_id and receiver_id must be different")
		}
		if strings.TrimSpace(groupID) != "" {
			return Conversation{}, domainerrors.InvalidArgument("group_id must be empty for single chat")
		}
		conversationID, err := NewSingleConversationID(senderID, peerID)
		if err != nil {
			return Conversation{}, err
		}
		return Conversation{
			ID:          conversationID,
			ChatType:    ChatTypeSingle,
			SingleUserA: senderID,
			SingleUserB: peerID,
		}, nil
	case ChatTypeGroup:
		normalizedGroupID, err := NormalizeConversationComponent(groupID, "group_id")
		if err != nil {
			return Conversation{}, err
		}
		if strings.TrimSpace(receiverID) != "" {
			return Conversation{}, domainerrors.InvalidArgument("receiver_id must be empty for group chat")
		}
		conversationID, err := NewGroupConversationID(normalizedGroupID)
		if err != nil {
			return Conversation{}, err
		}
		return Conversation{
			ID:       conversationID,
			ChatType: ChatTypeGroup,
			GroupID:  normalizedGroupID,
		}, nil
	default:
		return Conversation{}, domainerrors.InvalidArgument("chat_type must be single or group")
	}
}

// ReadProgress is one user's seq watermarks in a conversation, as read under the
// row lock of the mark-read transaction.
type ReadProgress struct {
	HasReadSeq      Seq
	MaxSeq          Seq
	VisibleStartSeq Seq
}

// Advance applies a requested read watermark to the progress:
//
//   - the request may not exceed the conversation's written max seq;
//   - it may not move behind the user's visibility boundary (a member added
//     later starts at visible_start_seq);
//   - reported "updated" is false when the stored watermark already covers it,
//     so callers do not write a no-op row bump.
func (p ReadProgress) Advance(requested int64) (Seq, bool, error) {
	if requested < 0 {
		return 0, false, domainerrors.InvalidArgument("has_read_seq must be greater than or equal to 0")
	}
	if requested > p.MaxSeq.Int64() {
		return 0, false, domainerrors.InvalidArgument("has_read_seq cannot exceed max_seq")
	}
	target := Seq(requested)
	if target < p.VisibleStartSeq {
		target = p.VisibleStartSeq
	}
	return target, target > p.HasReadSeq, nil
}

// VisibleBounds is the user-scoped seq window of a conversation.
type VisibleBounds struct {
	MaxSeq          Seq
	VisibleStartSeq Seq
}

// ConversationState is the seq synchronisation view of one conversation for one
// user (max / read / unread / last message).
type ConversationState struct {
	ConversationID ConversationID
	// PublicConversationID is the client-facing group:/single: id with public
	// components; empty when no public projection has been applied.
	PublicConversationID string
	MaxSeq               Seq
	HasReadSeq           Seq
	UnreadCount          int64
	MaxSeqTime           int64
	LastMessage          *Message
}

// Clone deep-copies the mutable part of the state.
func (s ConversationState) Clone() ConversationState {
	if s.LastMessage != nil {
		last := *s.LastMessage
		last.Participants = append([]string(nil), s.LastMessage.Participants...)
		s.LastMessage = &last
	}
	return s
}

// MessagePage is one page of a pull, with the same is-end / next-seq contract as
// the storage implementation.
type MessagePage struct {
	Messages []*Message
	IsEnd    bool
	NextSeq  Seq
}

// UnreadCount is the raw seq distance between the written max seq and the read
// watermark, floored at the visibility boundary and never negative.
//
// Deprecated: the authoritative unread count is peer-authored only (it excludes
// the viewer's own messages) and is computed by the state query in
// internal/model; this helper cannot see message authorship and is kept only for
// seq-distance fixtures.
func UnreadCount(maxSeq, hasReadSeq, visibleStartSeq Seq) int64 {
	hasRead := hasReadSeq
	if hasRead < visibleStartSeq {
		hasRead = visibleStartSeq
	}
	if maxSeq <= hasRead {
		return 0
	}
	return maxSeq.Int64() - hasRead.Int64()
}
