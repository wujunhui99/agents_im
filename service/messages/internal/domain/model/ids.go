package model

import (
	"strconv"
	"strings"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

const (
	maxRequiredIDRunes     = 128
	maxConversationIDRunes = 256
)

// MessageID is a message's server id (snowflake bigint, wire-encoded as a
// decimal string). A zero or negative id is never a persisted message.
type MessageID int64

// NewMessageID validates a server message id.
func NewMessageID(value int64) (MessageID, error) {
	if value <= 0 {
		return 0, domainerrors.InvalidArgument("server_msg_id must be a positive integer")
	}
	return MessageID(value), nil
}

func (id MessageID) Int64() int64 { return int64(id) }

func (id MessageID) String() string { return strconv.FormatInt(int64(id), 10) }

// NormalizeRequiredID trims and validates an opaque id field (account id,
// client message id). The rules reproduce the pre-DDD gRPC adapter exactly:
// non-empty, at most 128 runes, no NUL.
func NormalizeRequiredID(value, field string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", domainerrors.InvalidArgument(field + " is required")
	}
	if len([]rune(value)) > maxRequiredIDRunes {
		return "", domainerrors.InvalidArgument(field + " must be 128 characters or fewer")
	}
	if strings.Contains(value, "\x00") {
		return "", domainerrors.InvalidArgument(field + " cannot contain NUL")
	}
	return value, nil
}

// NormalizeConversationComponent validates one component of a conversation id
// (a single-chat participant or a group id): a required id that may not contain
// the ':' separator.
func NormalizeConversationComponent(value, field string) (string, error) {
	value, err := NormalizeRequiredID(value, field)
	if err != nil {
		return "", err
	}
	if strings.Contains(value, ":") {
		return "", domainerrors.InvalidArgument(field + " cannot contain ':'")
	}
	return value, nil
}

// ConversationID is a conversation's opaque identifier. It carries the
// "single:<a>:<b>" / "group:<id>" conventions as behaviour, not as parsing that
// every caller repeats.
type ConversationID struct {
	raw string
}

// ParseConversationID validates an existing conversation id. It is lenient
// about the prefix on purpose: read paths only need "a well-formed id", and an
// id with an unknown prefix is handled as an opaque conversation (no
// participant-based access rule applies).
func ParseConversationID(value string) (ConversationID, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return ConversationID{}, domainerrors.InvalidArgument("conversation_id is required")
	}
	if len([]rune(value)) > maxConversationIDRunes {
		return ConversationID{}, domainerrors.InvalidArgument("conversation_id must be 256 characters or fewer")
	}
	if strings.Contains(value, "\x00") {
		return ConversationID{}, domainerrors.InvalidArgument("conversation_id cannot contain NUL")
	}
	return ConversationID{raw: value}, nil
}

// NewSingleConversationID builds the deterministic single-chat conversation id.
func NewSingleConversationID(userA, userB string) (ConversationID, error) {
	lower, higher := orderedSingleUsers(userA, userB)
	return ParseConversationID("single:" + lower + ":" + higher)
}

// NewGroupConversationID builds the deterministic group conversation id.
func NewGroupConversationID(groupID string) (ConversationID, error) {
	return ParseConversationID("group:" + groupID)
}

func (c ConversationID) String() string { return c.raw }

func (c ConversationID) IsZero() bool { return c.raw == "" }

// SingleParticipants returns both participants of a single-chat conversation.
func (c ConversationID) SingleParticipants() (string, string, bool) {
	const prefix = "single:"
	if !strings.HasPrefix(c.raw, prefix) {
		return "", "", false
	}
	parts := strings.Split(c.raw, ":")
	if len(parts) != 3 {
		return "", "", false
	}
	userA := strings.TrimSpace(parts[1])
	userB := strings.TrimSpace(parts[2])
	if userA == "" || userB == "" {
		return "", "", false
	}
	return userA, userB, true
}

// GroupID returns the group id of a group conversation.
func (c ConversationID) GroupID() (string, bool) {
	const prefix = "group:"
	if !strings.HasPrefix(c.raw, prefix) {
		return "", false
	}
	groupID := strings.TrimSpace(strings.TrimPrefix(c.raw, prefix))
	return groupID, groupID != ""
}

func orderedSingleUsers(userA, userB string) (string, string) {
	if userA <= userB {
		return userA, userB
	}
	return userB, userA
}
