package asyncwrite

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// wireMessage is the stream entry body. It carries every field the consumer
// needs to rebuild the exact domain message the producer validated: the id is
// generated at produce time (the ACK already returned it) and the content is the
// normalised raw value, so NewContent/NewMessage on the consumer recompute the
// same payload hash and the (sender_id, client_msg_id) idempotency key.
type wireMessage struct {
	MessageID             string   `json:"message_id"`
	PublicID              string   `json:"public_id"`
	ClientMsgID           string   `json:"client_msg_id"`
	SenderID              string   `json:"sender_id"`
	ReceiverID            string   `json:"receiver_id,omitempty"`
	GroupID               string   `json:"group_id,omitempty"`
	ChatType              string   `json:"chat_type"`
	ConversationID        string   `json:"conversation_id"`
	ContentType           string   `json:"content_type"`
	Content               string   `json:"content"`
	MessageOrigin         string   `json:"message_origin,omitempty"`
	AgentAccountID        string   `json:"agent_account_id,omitempty"`
	TriggerServerMsgID    string   `json:"trigger_server_msg_id,omitempty"`
	AgentRunID            string   `json:"agent_run_id,omitempty"`
	AllowRecursiveTrigger bool     `json:"allow_recursive_trigger,omitempty"`
	ParticipantUserIDs    []string `json:"participant_user_ids,omitempty"`
	// SendTimeMillis is the producer's send time, used for the client-visible
	// send_time and (on the consumer side) as the message's receive time seed.
	SendTimeMillis int64 `json:"send_time_millis"`
}

// stream field names (duplicated on the entry for redis-cli observability; the
// payload is the source of truth).
const (
	fieldServerMsgID    = "server_msg_id"
	fieldConversationID = "conversation_id"
	fieldClientMsgID    = "client_msg_id"
	fieldPayload        = "payload"
)

// encodeMessage serialises a prepared domain message for the stream.
func encodeMessage(message *model.Message) ([]byte, error) {
	if message == nil {
		return nil, errors.New("message is required")
	}
	sendTime := message.SendTime().UTC()
	wire := wireMessage{
		MessageID:             strconv.FormatInt(message.ID.Int64(), 10),
		PublicID:              message.PublicID,
		ClientMsgID:           message.ClientMsgID,
		SenderID:              message.SenderID,
		ReceiverID:            message.ReceiverID,
		GroupID:               message.GroupID,
		ChatType:              message.ChatType.String(),
		ConversationID:        message.ConversationID.String(),
		ContentType:           message.Content.Type().String(),
		Content:               message.Content.Raw(),
		MessageOrigin:         message.Origin.String(),
		AgentAccountID:        message.Agent.AgentAccountID,
		TriggerServerMsgID:    message.Agent.TriggerMessageID,
		AgentRunID:            message.Agent.AgentRunID,
		AllowRecursiveTrigger: message.Agent.AllowRecursiveTrigger,
		ParticipantUserIDs:    message.Participants,
		SendTimeMillis:        sendTime.UnixMilli(),
	}
	return json.Marshal(wire)
}

// decodeMessage rebuilds the domain message from one stream entry. The entry is
// re-validated through the same domain constructors the synchronous path uses,
// so a corrupted or hand-crafted stream entry cannot bypass the write-path
// invariants.
func decodeMessage(entry redis.XMessage) (*model.Message, error) {
	raw, ok := stringValue(entry.Values[fieldPayload])
	if !ok || raw == "" {
		return nil, errors.New("stream entry has no payload")
	}
	declaredID := ""
	if declared, ok := stringValue(entry.Values[fieldServerMsgID]); ok {
		declaredID = declared
	}
	return decodeMessagePayload(raw, declaredID)
}

// decodeMessagePayload rebuilds one domain message from its encoded payload.
// declaredID is the entry's denormalised server_msg_id, empty when the caller
// only has the snapshot body (producer dedupe).
func decodeMessagePayload(raw, declaredID string) (*model.Message, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("message payload is empty")
	}
	var wire wireMessage
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, err
	}
	messageID, err := strconv.ParseInt(wire.MessageID, 10, 64)
	if err != nil || messageID <= 0 {
		return nil, errors.New("message payload has an invalid message_id")
	}
	messageIDValue := model.MessageID(messageID)
	if declaredID != "" && declaredID != wire.MessageID {
		return nil, errors.New("message server_msg_id does not match its payload")
	}
	content, err := model.NewContent(wire.ContentType, wire.Content)
	if err != nil {
		return nil, err
	}
	chatType, err := model.ParseChatType(wire.ChatType)
	if err != nil {
		return nil, err
	}
	origin, err := model.ParseMessageOrigin(wire.MessageOrigin)
	if err != nil {
		return nil, err
	}
	agent, err := model.NewAgentMetadata(origin, wire.SenderID, model.AgentMetadata{
		AgentAccountID:        wire.AgentAccountID,
		TriggerMessageID:      wire.TriggerServerMsgID,
		AgentRunID:            wire.AgentRunID,
		AllowRecursiveTrigger: wire.AllowRecursiveTrigger,
	})
	if err != nil {
		return nil, err
	}
	conversation, err := model.NewConversation(chatType, wire.SenderID, wire.ReceiverID, wire.GroupID)
	if err != nil {
		return nil, err
	}
	if conversation.ID.String() != wire.ConversationID {
		return nil, errors.New("stream entry conversation_id does not match its chat shape")
	}
	sendTime := time.UnixMilli(wire.SendTimeMillis).UTC()
	message, err := model.NewMessage(model.NewMessageParams{
		ID:             messageIDValue,
		PublicID:       wire.PublicID,
		ClientMsgID:    wire.ClientMsgID,
		SenderID:       wire.SenderID,
		ReceiverID:     wire.ReceiverID,
		GroupID:        wire.GroupID,
		ChatType:       chatType,
		ConversationID: conversation.ID,
		Content:        content,
		Origin:         origin,
		Agent:          agent,
		ClientSendTime: sendTime,
		Participants:   wire.ParticipantUserIDs,
	})
	if err != nil {
		return nil, err
	}
	message.ServerReceivedAt = sendTime
	return message, nil
}

// stringValue accepts both the string and []byte forms go-redis/miniredis may
// return for stream values.
func stringValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case []byte:
		return string(typed), true
	default:
		return "", false
	}
}
