package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

// ChatType is the conversation kind of a message.
type ChatType string

const (
	ChatTypeSingle ChatType = "single"
	ChatTypeGroup  ChatType = "group"
)

const (
	conversationTypeSingle int64 = 1
	conversationTypeGroup  int64 = 2
)

// ParseChatType normalises the wire chat type.
func ParseChatType(raw string) (ChatType, error) {
	switch ChatType(strings.ToLower(strings.TrimSpace(raw))) {
	case ChatTypeSingle:
		return ChatTypeSingle, nil
	case ChatTypeGroup:
		return ChatTypeGroup, nil
	default:
		return "", domainerrors.InvalidArgument("chat_type must be single or group")
	}
}

func (t ChatType) String() string { return string(t) }

// Value maps the chat type to its persisted smallint code.
func (t ChatType) Value() (int64, error) {
	switch t {
	case ChatTypeSingle:
		return conversationTypeSingle, nil
	case ChatTypeGroup:
		return conversationTypeGroup, nil
	default:
		return 0, domainerrors.InvalidArgument("chat_type must be single or group")
	}
}

// ChatTypeFromValue maps a persisted conversation type back to the wire kind.
// Unknown values keep their decimal form, matching the legacy projection.
func ChatTypeFromValue(value int64) ChatType {
	switch value {
	case conversationTypeSingle:
		return ChatTypeSingle
	case conversationTypeGroup:
		return ChatTypeGroup
	default:
		return ChatType(strconv.FormatInt(value, 10))
	}
}

// MessageOrigin is who produced the message.
type MessageOrigin string

const (
	MessageOriginHuman  MessageOrigin = "human"
	MessageOriginAI     MessageOrigin = "ai"
	MessageOriginSystem MessageOrigin = "system"
)

const (
	messageOriginHumanValue  int64 = 1
	messageOriginAIValue     int64 = 2
	messageOriginSystemValue int64 = 3
)

// ParseMessageOrigin normalises the wire origin (empty = human).
func ParseMessageOrigin(raw string) (MessageOrigin, error) {
	switch MessageOrigin(strings.ToLower(strings.TrimSpace(raw))) {
	case "", MessageOriginHuman:
		return MessageOriginHuman, nil
	case MessageOriginAI:
		return MessageOriginAI, nil
	case MessageOriginSystem:
		return MessageOriginSystem, nil
	default:
		return "", domainerrors.InvalidArgument("message_origin must be human, ai, or system")
	}
}

func (o MessageOrigin) String() string { return string(o) }

// Value maps the origin to its persisted smallint code.
func (o MessageOrigin) Value() (int64, error) {
	switch o {
	case "", MessageOriginHuman:
		return messageOriginHumanValue, nil
	case MessageOriginAI:
		return messageOriginAIValue, nil
	case MessageOriginSystem:
		return messageOriginSystemValue, nil
	default:
		return 0, domainerrors.InvalidArgument("message_origin must be human, ai, or system")
	}
}

// MessageOriginFromValue maps a persisted origin back to the wire value.
func MessageOriginFromValue(value int64) MessageOrigin {
	switch value {
	case messageOriginHumanValue:
		return MessageOriginHuman
	case messageOriginAIValue:
		return MessageOriginAI
	case messageOriginSystemValue:
		return MessageOriginSystem
	default:
		return MessageOrigin("unknown:" + strconv.FormatInt(value, 10))
	}
}

// AgentMetadata is the agent-loop metadata an AI message may carry. Its
// invariants (only AI messages carry it, the agent account equals the sender)
// used to live in the gRPC adapter; they are domain rules now.
type AgentMetadata struct {
	AgentAccountID        string
	TriggerMessageID      string
	AgentRunID            string
	AllowRecursiveTrigger bool
}

// NewAgentMetadata validates and normalises agent metadata for an origin.
func NewAgentMetadata(origin MessageOrigin, senderID string, metadata AgentMetadata) (AgentMetadata, error) {
	metadata = AgentMetadata{
		AgentAccountID:        strings.TrimSpace(metadata.AgentAccountID),
		TriggerMessageID:      strings.TrimSpace(metadata.TriggerMessageID),
		AgentRunID:            strings.TrimSpace(metadata.AgentRunID),
		AllowRecursiveTrigger: metadata.AllowRecursiveTrigger,
	}
	if origin != MessageOriginAI {
		if metadata.AgentAccountID != "" || metadata.TriggerMessageID != "" ||
			metadata.AgentRunID != "" || metadata.AllowRecursiveTrigger {
			return AgentMetadata{}, domainerrors.InvalidArgument("agent metadata is only allowed for ai messages")
		}
		return AgentMetadata{}, nil
	}
	if metadata.AgentAccountID == "" {
		metadata.AgentAccountID = senderID
	}
	if metadata.AgentAccountID != senderID {
		return AgentMetadata{}, domainerrors.InvalidArgument("agent_account_id must match sender_id for ai messages")
	}
	return metadata, nil
}

// Message is the messages context's aggregate root: one persisted message with
// its conversation-local seq and its content value object.
type Message struct {
	ID MessageID
	// PublicID is the external server_msg_id (msg_<22 base62>). It is minted at
	// write time and persisted next to the internal bigint id.
	PublicID         string
	ClientMsgID      string
	SenderID         string
	ReceiverID       string
	GroupID          string
	ChatType         ChatType
	ConversationID   ConversationID
	Content          Content
	Origin           MessageOrigin
	Agent            AgentMetadata
	PayloadHash      string
	Seq              Seq
	ClientSendTime   time.Time
	ServerReceivedAt time.Time
	// Participants is the resolved visible member set of the conversation. It
	// is used for fan-out and is never persisted (the stored fan-out derives
	// from the conversation, not from a per-message column).
	Participants []string

	// ConversationPublicID is the wire form of ConversationID: the same
	// group:/single: shape, but with public components (grp_/hum_). Storage and
	// conversation_threads keep the internal form.
	ConversationPublicID string

	// Public projections of the cross-domain ids, filled on the read/delivery
	// path by the public-id directory. They are never persisted on the message
	// row (the owning tables hold the public_id columns).
	SenderPublicID   string
	ReceiverPublicID string
	GroupPublicID    string
	AgentPublicID    string
	TriggerPublicID  string
}

// NewMessageParams is the constructor input for a brand new (unsequenced)
// message.
type NewMessageParams struct {
	ID             MessageID
	PublicID       string
	ClientMsgID    string
	SenderID       string
	ReceiverID     string
	GroupID        string
	ChatType       ChatType
	ConversationID ConversationID
	Content        Content
	Origin         MessageOrigin
	Agent          AgentMetadata
	ClientSendTime time.Time
	Participants   []string
}

// NewMessage validates and builds a new message. It is the single place that
// enforces the write-path invariants: required ids, single/group shape, content
// shape and a valid (or unassigned) seq.
func NewMessage(params NewMessageParams) (*Message, error) {
	message := &Message{
		ID:             params.ID,
		PublicID:       params.PublicID,
		ClientMsgID:    params.ClientMsgID,
		SenderID:       params.SenderID,
		ReceiverID:     params.ReceiverID,
		GroupID:        params.GroupID,
		ChatType:       params.ChatType,
		ConversationID: params.ConversationID,
		Content:        params.Content,
		Origin:         params.Origin,
		Agent:          params.Agent,
		ClientSendTime: params.ClientSendTime,
		Participants:   append([]string(nil), params.Participants...),
	}
	if err := message.Validate(); err != nil {
		return nil, err
	}
	message.PayloadHash = message.ComputePayloadHash()
	return message, nil
}

// Validate enforces the message invariants.
func (m *Message) Validate() error {
	if m == nil {
		return domainerrors.InvalidArgument("message is required")
	}
	if m.ID <= 0 {
		return domainerrors.InvalidArgument("message_id is required")
	}
	if strings.TrimSpace(m.ClientMsgID) == "" {
		return domainerrors.InvalidArgument("client_msg_id is required")
	}
	if strings.TrimSpace(m.SenderID) == "" {
		return domainerrors.InvalidArgument("sender_id is required")
	}
	if m.ConversationID.IsZero() {
		return domainerrors.InvalidArgument("conversation_id is required")
	}
	if m.Seq < 0 {
		return domainerrors.InvalidArgument("seq must be greater than or equal to 0")
	}
	if m.Content.IsZero() || strings.TrimSpace(m.Content.Raw()) == "" {
		return domainerrors.InvalidArgument("content is required")
	}
	switch m.ChatType {
	case ChatTypeSingle:
		if strings.TrimSpace(m.ReceiverID) == "" {
			return domainerrors.InvalidArgument("receiver_id is required")
		}
		if m.SenderID == m.ReceiverID {
			return domainerrors.InvalidArgument("sender_id and receiver_id must be different")
		}
		if strings.TrimSpace(m.GroupID) != "" {
			return domainerrors.InvalidArgument("group_id must be empty for single chat")
		}
	case ChatTypeGroup:
		if strings.TrimSpace(m.GroupID) == "" {
			return domainerrors.InvalidArgument("group_id is required")
		}
		if strings.TrimSpace(m.ReceiverID) != "" {
			return domainerrors.InvalidArgument("receiver_id must be empty for group chat")
		}
	default:
		return domainerrors.InvalidArgument("chat_type must be single or group")
	}
	return nil
}

// AssignSeq records the seq the store allocated for this message. A message can
// be sequenced exactly once.
func (m *Message) AssignSeq(seq Seq) error {
	if !seq.Assigned() {
		return domainerrors.InvalidArgument("seq must be a positive integer")
	}
	if m.Seq != 0 {
		return domainerrors.InvalidArgument("message seq is already assigned")
	}
	m.Seq = seq
	return nil
}

// SendTime is the message's display timestamp: the client-supplied send time
// when present, otherwise the server receive time.
func (m *Message) SendTime() time.Time {
	if m == nil {
		return time.Time{}
	}
	if !m.ClientSendTime.IsZero() {
		return m.ClientSendTime
	}
	return m.ServerReceivedAt
}

// SendTimeMillis projects SendTime as Unix milliseconds.
func (m *Message) SendTimeMillis() int64 {
	if m == nil {
		return 0
	}
	return m.SendTime().UTC().UnixMilli()
}

// VisibleUserIDs is the conversation's visible member set for fan-out: the
// resolved participants plus the sender (and the peer of a single chat),
// trimmed, deduplicated and sorted.
func (m *Message) VisibleUserIDs() []string {
	if m == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(m.Participants)+2)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" {
			seen[id] = struct{}{}
		}
	}
	for _, id := range m.Participants {
		add(id)
	}
	add(m.SenderID)
	if m.ChatType == ChatTypeSingle {
		add(m.ReceiverID)
	}
	users := make([]string, 0, len(seen))
	for id := range seen {
		users = append(users, id)
	}
	sort.Strings(users)
	return users
}

// IsParticipant reports whether userID can see this message.
func (m *Message) IsParticipant(userID string) bool {
	if m == nil {
		return false
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	for _, id := range m.VisibleUserIDs() {
		if id == userID {
			return true
		}
	}
	return false
}

// RequireParticipant is the read/recall authorisation invariant for a
// user-scoped message operation.
func (m *Message) RequireParticipant(userID string) error {
	if !m.IsParticipant(userID) {
		return domainerrors.Forbidden("caller is not a conversation participant")
	}
	return nil
}

// ComputePayloadHash is the idempotency fingerprint of a send request. The JSON
// shape (field names, order and omitempty) is part of the storage contract:
// existing rows carry hashes produced by the pre-DDD implementation, so a
// replayed send must hash identically.
func (m *Message) ComputePayloadHash() string {
	payload := struct {
		SenderID              string `json:"sender_id"`
		ClientMsgID           string `json:"client_msg_id"`
		ConversationID        string `json:"conversation_id"`
		ChatType              string `json:"chat_type"`
		ReceiverID            string `json:"receiver_id"`
		GroupID               string `json:"group_id"`
		ContentType           string `json:"content_type"`
		Content               string `json:"content"`
		MessageOrigin         string `json:"message_origin"`
		AgentAccountID        string `json:"agent_account_id,omitempty"`
		TriggerServerMsgID    string `json:"trigger_server_msg_id,omitempty"`
		AgentRunID            string `json:"agent_run_id,omitempty"`
		AllowRecursiveTrigger bool   `json:"allow_recursive_trigger,omitempty"`
	}{
		SenderID:              m.SenderID,
		ClientMsgID:           m.ClientMsgID,
		ConversationID:        m.ConversationID.String(),
		ChatType:              m.ChatType.String(),
		ReceiverID:            m.ReceiverID,
		GroupID:               m.GroupID,
		ContentType:           m.Content.Type().String(),
		Content:               m.Content.Raw(),
		MessageOrigin:         m.Origin.String(),
		AgentAccountID:        m.Agent.AgentAccountID,
		TriggerServerMsgID:    m.Agent.TriggerMessageID,
		AgentRunID:            m.Agent.AgentRunID,
		AllowRecursiveTrigger: m.Agent.AllowRecursiveTrigger,
	}
	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
