package queue

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	"github.com/wujunhui99/agents_im/pkg/observability"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

// DeliveryPublisher implements port.DeliveryPublisher: it turns a committed
// message into the gateway's `message_received` event and enqueues it.
// Delivery is best-effort by contract — a failed enqueue never turns a durable
// ACK into an error; clients recover by pulling.
type DeliveryPublisher struct {
	pipe *pipeline.Pipeline
}

// NewDeliveryPublisher builds the adapter.
func NewDeliveryPublisher(pipe *pipeline.Pipeline) *DeliveryPublisher {
	return &DeliveryPublisher{pipe: pipe}
}

// PublishMessage enqueues one delivery event.
func (p *DeliveryPublisher) PublishMessage(ctx context.Context, message *domainmodel.Message) {
	if p == nil || message == nil {
		return
	}
	payload, err := encodeDeliveryEvent(ctx, message)
	if err != nil {
		observability.RecordPipelineDropped()
		logx.WithContext(ctx).Errorf(
			"message persisted but delivery event could not be encoded server_msg_id=%d conversation_id=%q: %v",
			message.ID.Int64(), message.ConversationID.String(), err)
		return
	}
	if p.pipe == nil {
		observability.RecordPipelineDropped()
		logx.WithContext(ctx).Errorf(
			"message persisted but delivery event dropped server_msg_id=%d conversation_id=%q recipients=%d: %v",
			message.ID.Int64(), message.ConversationID.String(), len(message.VisibleUserIDs()),
			errors.New("messages pipeline is not configured"))
		return
	}
	recipients := message.VisibleUserIDs()
	err = p.pipe.Enqueue(ctx, pipeline.Event{
		ConversationID: message.ConversationID.String(),
		RecipientIDs:   recipients,
		Payload:        payload,
		EventType:      delivery.EventMessageReceived,
		TraceID:        observability.TraceContextFromContext(ctx).TraceID,
		ServerMsgID:    strconv.FormatInt(message.ID.Int64(), 10),
	})
	if err == nil {
		return
	}
	logx.WithContext(ctx).Errorf(
		"message persisted but delivery event dropped server_msg_id=%d conversation_id=%q recipients=%d: %v",
		message.ID.Int64(), message.ConversationID.String(), len(recipients), err)
}

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}

// encodeDeliveryEvent builds the gateway downlink event (same shape the pre-DDD
// push path produced): content stays the stored canonical JSON and clients
// normalise by server_msg_id/seq.
func encodeDeliveryEvent(ctx context.Context, message *domainmodel.Message) ([]byte, error) {
	if message == nil {
		return nil, errors.New("stored message is required")
	}
	trace := observability.TraceContextFromContext(ctx)
	event := delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
		ServerMsgID:           publicOrInternal(message.PublicID, message.ID.String()),
		ClientMsgID:           message.ClientMsgID,
		ConversationID:        publicOrInternal(message.ConversationPublicID, message.ConversationID.String()),
		Seq:                   message.Seq.Int64(),
		SenderID:              publicOrInternal(message.SenderPublicID, message.SenderID),
		ReceiverID:            publicOrInternal(message.ReceiverPublicID, message.ReceiverID),
		GroupID:               publicOrInternal(message.GroupPublicID, message.GroupID),
		ChatType:              message.ChatType.String(),
		ContentType:           message.Content.Type().String(),
		Content:               message.Content.Raw(),
		MessageOrigin:         message.Origin.String(),
		AgentAccountID:        publicOrInternal(message.AgentPublicID, message.Agent.AgentAccountID),
		TriggerServerMsgID:    publicOrInternal(message.TriggerPublicID, message.Agent.TriggerMessageID),
		AgentRunID:            message.Agent.AgentRunID,
		AllowRecursiveTrigger: message.Agent.AllowRecursiveTrigger,
		SendTime:              message.SendTimeMillis(),
		CreatedAt:             message.ServerReceivedAt.UTC().UnixMilli(),
		TraceID:               trace.TraceID,
		RequestID:             trace.RequestID,
		TraceParent:           trace.TraceParent,
		TraceState:            trace.TraceState,
	})
	return json.Marshal(event)
}
