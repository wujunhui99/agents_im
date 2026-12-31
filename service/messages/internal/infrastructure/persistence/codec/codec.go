// Package codec defines the backend-neutral wire form of the messages
// context's stored entities.
//
// The Postgres adapter maps rows directly through the goctl models; the Redis
// adapter stores JSON documents and the in-memory adapter keeps structs. Both
// need the same projection: the content value object is stored in its canonical
// encoded form (text wrapped as {"text":...}), the agent metadata is flattened
// and every timestamp is a Unix millisecond integer so a document round-trips
// byte-for-byte through Redis and the mixed in-process/Redis read paths agree.
package codec

import (
	"encoding/json"
	"errors"
	"time"

	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

var errNilMessage = errors.New("message is required")

// Message is the persisted form of one message. PayloadHash is kept so an
// idempotent replay can be resolved without recomputing it from the content.
type Message struct {
	ID                    int64  `json:"id"`
	PublicID              string `json:"public_id,omitempty"`
	ClientMsgID           string `json:"client_msg_id"`
	SenderID              string `json:"sender_id"`
	ReceiverID            string `json:"receiver_id,omitempty"`
	GroupID               string `json:"group_id,omitempty"`
	ChatType              string `json:"chat_type"`
	ConversationID        string `json:"conversation_id"`
	ContentType           string `json:"content_type"`
	Content               string `json:"content"`
	Origin                string `json:"origin"`
	AgentAccountID        string `json:"agent_account_id,omitempty"`
	TriggerMessageID      string `json:"trigger_message_id,omitempty"`
	AgentRunID            string `json:"agent_run_id,omitempty"`
	AllowRecursiveTrigger bool   `json:"allow_recursive_trigger,omitempty"`
	PayloadHash           string `json:"payload_hash"`
	Seq                   int64  `json:"seq"`
	ClientSendTime        int64  `json:"client_send_time,omitempty"`
	ServerReceivedAt      int64  `json:"server_received_at,omitempty"`
}

// EncodeMessage projects a domain message onto its stored form. The message is
// not mutated: the seq the caller may have set is carried as-is.
func EncodeMessage(message *domainmodel.Message) (Message, error) {
	if message == nil {
		return Message{}, errNilMessage
	}
	encodedContent, err := message.Content.Encode()
	if err != nil {
		return Message{}, err
	}
	doc := Message{
		ID:                    message.ID.Int64(),
		PublicID:              message.PublicID,
		ClientMsgID:           message.ClientMsgID,
		SenderID:              message.SenderID,
		ReceiverID:            message.ReceiverID,
		GroupID:               message.GroupID,
		ChatType:              message.ChatType.String(),
		ConversationID:        message.ConversationID.String(),
		ContentType:           message.Content.Type().String(),
		Content:               encodedContent,
		Origin:                message.Origin.String(),
		AgentAccountID:        message.Agent.AgentAccountID,
		TriggerMessageID:      message.Agent.TriggerMessageID,
		AgentRunID:            message.Agent.AgentRunID,
		AllowRecursiveTrigger: message.Agent.AllowRecursiveTrigger,
		PayloadHash:           message.PayloadHash,
		Seq:                   message.Seq.Int64(),
	}
	if !message.ClientSendTime.IsZero() {
		doc.ClientSendTime = message.ClientSendTime.UTC().UnixMilli()
	}
	if !message.ServerReceivedAt.IsZero() {
		doc.ServerReceivedAt = message.ServerReceivedAt.UTC().UnixMilli()
	}
	return doc, nil
}

// DecodeMessage rebuilds a domain message from its stored form. It never
// re-validates stored content (storage is the source of truth for old rows).
func DecodeMessage(doc Message) *domainmodel.Message {
	conversationID, err := domainmodel.ParseConversationID(doc.ConversationID)
	if err != nil {
		conversationID = domainmodel.ConversationID{}
	}
	message := &domainmodel.Message{
		ID:          domainmodel.MessageID(doc.ID),
		PublicID:    doc.PublicID,
		ClientMsgID: doc.ClientMsgID,
		SenderID:    doc.SenderID,
		ReceiverID:  doc.ReceiverID,
		GroupID:     doc.GroupID,
		ChatType:    domainmodel.ChatType(doc.ChatType),
		Content:     domainmodel.StoredContent(domainmodel.ContentType(doc.ContentType), doc.Content),
		Origin:      domainmodel.MessageOrigin(doc.Origin),
		Agent: domainmodel.AgentMetadata{
			AgentAccountID:        doc.AgentAccountID,
			TriggerMessageID:      doc.TriggerMessageID,
			AgentRunID:            doc.AgentRunID,
			AllowRecursiveTrigger: doc.AllowRecursiveTrigger,
		},
		PayloadHash:      doc.PayloadHash,
		Seq:              domainmodel.Seq(doc.Seq),
		ConversationID:   conversationID,
		ServerReceivedAt: unixMilli(doc.ServerReceivedAt),
	}
	if doc.ClientSendTime != 0 {
		message.ClientSendTime = unixMilli(doc.ClientSendTime)
	}
	return message
}

// MarshalMessage is EncodeMessage + JSON.
func MarshalMessage(message *domainmodel.Message) ([]byte, error) {
	doc, err := EncodeMessage(message)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// UnmarshalMessage is JSON + DecodeMessage.
func UnmarshalMessage(payload []byte) (*domainmodel.Message, error) {
	var doc Message
	if err := json.Unmarshal(payload, &doc); err != nil {
		return nil, err
	}
	return DecodeMessage(doc), nil
}

// Conversation is the persisted conversation row (threads + seq watermarks).
type Conversation struct {
	ID            string `json:"id"`
	ChatType      string `json:"chat_type"`
	SingleUserA   string `json:"single_user_a,omitempty"`
	SingleUserB   string `json:"single_user_b,omitempty"`
	GroupID       string `json:"group_id,omitempty"`
	MaxSeq        int64  `json:"max_seq"`
	LastMessageID int64  `json:"last_message_id,omitempty"`
	LastMessageAt int64  `json:"last_message_at,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// State is the persisted per-user conversation state row.
type State struct {
	LastReadSeq     int64 `json:"last_read_seq"`
	VisibleStartSeq int64 `json:"visible_start_seq"`
	UpdatedAt       int64 `json:"updated_at"`
}

// UnixMilli projects a time as Unix milliseconds (0 for the zero time).
func UnixMilli(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UTC().UnixMilli()
}

func unixMilli(millis int64) time.Time {
	if millis == 0 {
		return time.Time{}
	}
	return time.UnixMilli(millis).UTC()
}
