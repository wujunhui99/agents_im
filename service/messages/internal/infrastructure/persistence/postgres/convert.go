// Package postgres implements the messages context's persistence ports on top
// of the existing goctl models. SQL (statements, transaction shape, batching) is
// unchanged: this package only maps storage rows to domain entities and
// classifies storage errors.
package postgres

import (
	"database/sql"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// toRow projects a domain message onto the messages table's row shape. Every
// column except seq is owned by the domain message; the batcher fills seq.
func toRow(message *domainmodel.Message) (*msgmodel.Messages, error) {
	if message == nil {
		return nil, domainerrors.InvalidArgument("message is required")
	}
	conversationType, err := message.ChatType.Value()
	if err != nil {
		return nil, err
	}
	contentType, err := message.Content.Type().Value()
	if err != nil {
		return nil, err
	}
	contentJSON, err := message.Content.Encode()
	if err != nil {
		return nil, err
	}
	messageOrigin, err := message.Origin.Value()
	if err != nil {
		return nil, err
	}
	clientSendTime := sql.NullTime{}
	if !message.ClientSendTime.IsZero() {
		clientSendTime = sql.NullTime{Time: message.ClientSendTime, Valid: true}
	}
	publicID := strings.TrimSpace(message.PublicID)
	if publicID == "" {
		// Defensive: a persisted message must always carry its external id. The
		// write path mints it before persistence; this keeps a legacy/unit-test
		// caller from writing an empty string that would collide on the unique
		// index (and hides an internal id behind the API).
		minted, err := publicid.New(publicid.KindMsg)
		if err != nil {
			return nil, domainerrors.InternalWithCause(err)
		}
		publicID = minted
	}
	return &msgmodel.Messages{
		MessageId:             message.ID.Int64(),
		PublicId:              publicID,
		ClientMsgId:           message.ClientMsgID,
		SenderAccountId:       message.SenderID,
		ConversationId:        message.ConversationID.String(),
		Seq:                   message.Seq.Int64(),
		ConversationType:      conversationType,
		ReceiverAccountId:     message.ReceiverID,
		GroupId:               message.GroupID,
		ContentType:           contentType,
		Content:               contentJSON,
		MessageOrigin:         messageOrigin,
		AgentAccountId:        message.Agent.AgentAccountID,
		TriggerMessageId:      message.Agent.TriggerMessageID,
		AgentRunId:            message.Agent.AgentRunID,
		AllowRecursiveTrigger: message.Agent.AllowRecursiveTrigger,
		PayloadHash:           message.PayloadHash,
		ClientSendTime:        clientSendTime,
	}, nil
}

// fromRow rebuilds a domain message from a stored row.
func fromRow(row *msgmodel.Messages) *domainmodel.Message {
	if row == nil {
		return nil
	}
	message := &domainmodel.Message{
		ID:          domainmodel.MessageID(row.MessageId),
		PublicID:    row.PublicId,
		ClientMsgID: row.ClientMsgId,
		SenderID:    row.SenderAccountId,
		ReceiverID:  row.ReceiverAccountId,
		GroupID:     row.GroupId,
		ChatType:    domainmodel.ChatTypeFromValue(row.ConversationType),
		Content:     domainmodel.StoredContent(domainmodel.ContentTypeFromValue(row.ContentType), row.Content),
		Origin:      domainmodel.MessageOriginFromValue(row.MessageOrigin),
		Agent: domainmodel.AgentMetadata{
			AgentAccountID:        row.AgentAccountId,
			TriggerMessageID:      row.TriggerMessageId,
			AgentRunID:            row.AgentRunId,
			AllowRecursiveTrigger: row.AllowRecursiveTrigger,
		},
		PayloadHash:      row.PayloadHash,
		Seq:              domainmodel.Seq(row.Seq),
		ServerReceivedAt: row.ServerReceivedAt,
	}
	if conversationID, err := domainmodel.ParseConversationID(row.ConversationId); err == nil {
		message.ConversationID = conversationID
	}
	if row.ClientSendTime.Valid {
		message.ClientSendTime = row.ClientSendTime.Time
	}
	return message
}

// toUpsertParams projects a conversation's immutable attributes for the
// conversation row's upsert.
func toUpsertParams(conversation domainmodel.Conversation) msgmodel.UpsertConversationParams {
	return msgmodel.UpsertConversationParams{
		ChatType:    conversation.ChatType.String(),
		SingleUserA: conversation.SingleUserA,
		SingleUserB: conversation.SingleUserB,
		GroupID:     conversation.GroupID,
	}
}

// conversationStateFromRow maps the seq-state join projection to the domain
// read model.
func conversationStateFromRow(state msgmodel.ConversationSeqState) (domainmodel.ConversationState, error) {
	conversationID, err := domainmodel.ParseConversationID(state.ConversationID)
	if err != nil {
		return domainmodel.ConversationState{}, domainerrors.InternalWithCause(err)
	}
	return domainmodel.ConversationState{
		ConversationID: conversationID,
		MaxSeq:         domainmodel.Seq(state.MaxSeq),
		HasReadSeq:     domainmodel.Seq(state.HasReadSeq),
		UnreadCount:    state.UnreadCount,
		MaxSeqTime:     state.MaxSeqTime,
		LastMessage:    fromRow(state.LastMessage),
	}, nil
}

// parseLastMessageID parses the conversation preview's decimal message id.
func parseLastMessageID(raw string) (domainmodel.MessageID, error) {
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, domainerrors.InternalWithCause(err)
	}
	return domainmodel.MessageID(value), nil
}
