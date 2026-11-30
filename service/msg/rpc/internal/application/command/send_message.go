// Package command holds the messages context's write use cases.
package command

import (
	"context"
	"strings"
	"time"

	domainerrors "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/event"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/application/port"
)

// SendMessage is the use case input. Its fields are the already-normalised
// wire values; the handler re-validates them through the domain model, so a
// non-gRPC caller gets the same invariants.
type SendMessage struct {
	SenderID              string
	ReceiverID            string
	GroupID               string
	ChatType              string
	ClientMsgID           string
	ContentType           string
	Content               string
	MessageOrigin         string
	AgentAccountID        string
	TriggerServerMsgID    string
	AgentRunID            string
	AllowRecursiveTrigger bool
	// ParticipantUserIDs is the resolved visible member set of a group
	// conversation (the gRPC adapter resolves it through the social context).
	ParticipantUserIDs []string
}

// SendMessageResult is the committed outcome.
type SendMessageResult struct {
	Message      *model.Message
	Deduplicated bool
}

// SendMessageDeps are the handler's outbound ports.
type SendMessageDeps struct {
	Clock     port.Clock
	IDs       port.IDGenerator
	Messages  repository.MessageRepository
	Admission port.Admission
	Projector port.StateProjector
	Delivery  port.DeliveryPublisher
	Events    port.EventPublisher
}

// SendMessageHandler owns the send use case: validate, admit, persist
// idempotently, then project derived state and (for a fresh message) push it.
type SendMessageHandler struct {
	clock     port.Clock
	ids       port.IDGenerator
	messages  repository.MessageRepository
	admission port.Admission
	projector port.StateProjector
	delivery  port.DeliveryPublisher
	events    port.EventPublisher
}

// NewSendMessageHandler builds the handler. Ports may be nil in tests; the
// handler fails loudly instead of panicking when one is required.
func NewSendMessageHandler(deps SendMessageDeps) *SendMessageHandler {
	return &SendMessageHandler{
		clock:     deps.Clock,
		ids:       deps.IDs,
		messages:  deps.Messages,
		admission: deps.Admission,
		projector: deps.Projector,
		delivery:  deps.Delivery,
		events:    deps.Events,
	}
}

// Handle executes the send use case.
//
// Ordering is part of the contract:
//  1. normalise/validate (nothing is written for an invalid request);
//  2. admission — a saturated pipeline rejects before touching storage, so
//     client retries cannot pile up writes;
//  3. persist — the store allocates the seq and resolves idempotency;
//  4. project the derived state (always, so a replayed idempotent send heals a
//     previously failed state write), then push only a fresh message.
func (h *SendMessageHandler) Handle(ctx context.Context, cmd SendMessage) (SendMessageResult, error) {
	senderID, err := model.NormalizeRequiredID(cmd.SenderID, "sender_id")
	if err != nil {
		return SendMessageResult{}, err
	}
	chatType, err := model.ParseChatType(cmd.ChatType)
	if err != nil {
		return SendMessageResult{}, err
	}
	clientMsgID, err := model.NormalizeRequiredID(cmd.ClientMsgID, "client_msg_id")
	if err != nil {
		return SendMessageResult{}, err
	}
	content, err := model.NewContent(cmd.ContentType, cmd.Content)
	if err != nil {
		return SendMessageResult{}, err
	}
	origin, err := model.ParseMessageOrigin(cmd.MessageOrigin)
	if err != nil {
		return SendMessageResult{}, err
	}
	agent, err := model.NewAgentMetadata(origin, senderID, model.AgentMetadata{
		AgentAccountID:        cmd.AgentAccountID,
		TriggerMessageID:      cmd.TriggerServerMsgID,
		AgentRunID:            cmd.AgentRunID,
		AllowRecursiveTrigger: cmd.AllowRecursiveTrigger,
	})
	if err != nil {
		return SendMessageResult{}, err
	}
	conversation, err := model.NewConversation(chatType, senderID, cmd.ReceiverID, cmd.GroupID)
	if err != nil {
		return SendMessageResult{}, err
	}
	participants, err := resolveParticipants(chatType, senderID, conversation, cmd.ParticipantUserIDs)
	if err != nil {
		return SendMessageResult{}, err
	}

	if h.admission == nil {
		return SendMessageResult{}, domainerrors.Internal("messages pipeline is not configured")
	}
	if err := h.admission.Admit(); err != nil {
		return SendMessageResult{}, err
	}
	if h.messages == nil {
		return SendMessageResult{}, domainerrors.Internal("message repository is not configured")
	}
	if h.ids == nil {
		return SendMessageResult{}, domainerrors.Internal("message id generator is not configured")
	}

	messageID, err := h.ids.NextMessageID(ctx, chatType)
	if err != nil {
		return SendMessageResult{}, err
	}
	sendTime := time.Now().UTC()
	if h.clock != nil {
		sendTime = h.clock.Now().UTC()
	}
	message, err := model.NewMessage(model.NewMessageParams{
		ID:             messageID,
		ClientMsgID:    clientMsgID,
		SenderID:       senderID,
		ReceiverID:     conversation.SingleUserB,
		GroupID:        conversation.GroupID,
		ChatType:       chatType,
		ConversationID: conversation.ID,
		Content:        content,
		Origin:         origin,
		Agent:          agent,
		ClientSendTime: sendTime,
		Participants:   participants,
	})
	if err != nil {
		return SendMessageResult{}, err
	}

	result, err := h.messages.Append(ctx, message, conversation)
	if err != nil {
		return SendMessageResult{}, err
	}
	if result.Message == nil {
		return SendMessageResult{}, domainerrors.Internal("message persistence returned no row")
	}
	stored := result.Message
	stored.Participants = participants

	// Derived state is idempotent: replaying it on a deduplicated send self-heals
	// a conversation whose post-commit state write failed.
	if h.projector != nil {
		h.projector.Project(ctx, stored)
	}
	if !result.Deduplicated && h.delivery != nil {
		h.delivery.PublishMessage(ctx, stored)
	}
	if !result.Deduplicated && h.events != nil {
		// Phase 1: the wired publisher is a no-op (no outbox yet).
		_ = h.events.Publish(ctx, event.MessageSent{
			MessageID:      stored.ID.Int64(),
			ConversationID: stored.ConversationID.String(),
			ChatType:       stored.ChatType.String(),
			SenderID:       stored.SenderID,
			ReceiverID:     stored.ReceiverID,
			GroupID:        stored.GroupID,
			Seq:            stored.Seq.Int64(),
			SendTime:       stored.SendTime(),
		})
	}
	return SendMessageResult{Message: stored, Deduplicated: result.Deduplicated}, nil
}

// resolveParticipants derives the fan-out member set of a conversation. A group
// sender must be an active member: the social context's list is the
// authorisation, so an empty/foreign list is a forbidden send.
func resolveParticipants(chatType model.ChatType, senderID string, conversation model.Conversation, provided []string) ([]string, error) {
	switch chatType {
	case model.ChatTypeSingle:
		return []string{senderID, conversation.SingleUserB}, nil
	case model.ChatTypeGroup:
		participants := make([]string, 0, len(provided))
		senderIsMember := false
		for _, raw := range provided {
			userID := strings.TrimSpace(raw)
			if userID == "" {
				continue
			}
			participants = append(participants, userID)
			if userID == senderID {
				senderIsMember = true
			}
		}
		if !senderIsMember {
			return nil, domainerrors.Forbidden("sender is not a group member")
		}
		return participants, nil
	default:
		return nil, domainerrors.InvalidArgument("chat_type must be single or group")
	}
}
