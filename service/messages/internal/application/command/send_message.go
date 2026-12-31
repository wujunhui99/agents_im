// Package command holds the messages context's write use cases.
package command

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/event"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/domain/repository"

	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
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
	// Enqueued means the optional async path accepted the message (durably, in
	// the Redis Stream) without persisting it yet: its seq is 0 and the consumer
	// assigns the real seq later. Enqueued is never set on the synchronous path.
	Enqueued bool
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
	// PublicIDs fills the cross-domain public ids before delivery/response. Nil
	// keeps the write path unchanged (tests).
	PublicIDs port.PublicIDEnricher
	// Async is the optional seq-less write path (issue #704, behind
	// MESSAGES_ASYNC_WRITE). A nil Async keeps the synchronous write path
	// byte-for-byte unchanged.
	Async port.AsyncWriter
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
	publicIDs port.PublicIDEnricher
	async     port.AsyncWriter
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
		publicIDs: deps.PublicIDs,
		async:     deps.Async,
	}
}

// preparedSend is a validated, normalised send that has not been given an id or
// a timestamp yet. Keeping validation separate from id allocation preserves the
// synchronous path's ordering exactly: admission still runs before the snowflake
// generator is touched, so a saturated or invalid request consumes no id.
type preparedSend struct {
	senderID     string
	chatType     model.ChatType
	clientMsgID  string
	content      model.Content
	origin       model.MessageOrigin
	agent        model.AgentMetadata
	conversation model.Conversation
	participants []string
	receiverID   string
	groupID      string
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
//
// With the optional async write path enabled the flow becomes: validate →
// allocate the server message id → XADD to the sharded Redis Stream → ACK with
// seq 0. Persistence, state projection and delivery then happen in the stream
// consumer (see PersistBatch), which reuses the exact same persistence and
// post-commit code.
func (h *SendMessageHandler) Handle(ctx context.Context, cmd SendMessage) (SendMessageResult, error) {
	prepared, err := prepareSend(cmd)
	if err != nil {
		return SendMessageResult{}, err
	}

	if h.async != nil {
		if h.messages == nil {
			return SendMessageResult{}, domainerrors.Internal("message repository is not configured")
		}
		message, err := h.newMessage(ctx, prepared)
		if err != nil {
			return SendMessageResult{}, err
		}
		enqueued, err := h.async.Enqueue(ctx, message)
		if err != nil {
			return SendMessageResult{}, err
		}
		if enqueued.Deduplicated {
			// A retry must answer with the ORIGINAL ACK, not the retry instant
			// (MCP e2e B2): the producer stores the first enqueue's payload next
			// to the idempotency key and replays it here.
			if enqueued.Snapshot != nil {
				message = enqueued.Snapshot
			}
			if enqueued.ServerMsgID > 0 {
				// Reuse the original ids so a retried send's ACK matches the row
				// that the consumer will persist (the producer generated a
				// throwaway id).
				message.ID = enqueued.ServerMsgID
			}
			if enqueued.PublicID != "" {
				message.PublicID = enqueued.PublicID
			}
		}
		return SendMessageResult{Message: message, Deduplicated: enqueued.Deduplicated, Enqueued: true}, nil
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

	message, err := h.newMessage(ctx, prepared)
	if err != nil {
		return SendMessageResult{}, err
	}
	return h.Persist(ctx, message)
}

// Persist commits one prepared message, then projects its derived state and
// pushes it. It is the synchronous path's storage step and the async consumer's
// per-group batch primitive (PersistBatch wraps it).
func (h *SendMessageHandler) Persist(ctx context.Context, message *model.Message) (SendMessageResult, error) {
	if h.messages == nil {
		return SendMessageResult{}, domainerrors.Internal("message repository is not configured")
	}
	conversation, err := conversationOf(message)
	if err != nil {
		return SendMessageResult{}, err
	}
	result, err := h.messages.Append(ctx, message, conversation)
	if err != nil {
		return SendMessageResult{}, err
	}
	return h.afterCommit(ctx, message, result)
}

// PersistBatch commits one conversation's ordered messages (the async consumer
// groups a stream batch by conversation) in one store transaction, then projects
// state and pushes each fresh row. The returned results follow the input order
// and carry the real seqs assigned by the store.
func (h *SendMessageHandler) PersistBatch(ctx context.Context, messages []*model.Message) ([]SendMessageResult, error) {
	if len(messages) == 0 {
		return nil, nil
	}
	if h.messages == nil {
		return nil, domainerrors.Internal("message repository is not configured")
	}
	conversation, err := conversationOf(messages[0])
	if err != nil {
		return nil, err
	}
	for _, message := range messages[1:] {
		if message.ConversationID != messages[0].ConversationID {
			return nil, domainerrors.Internal("message persist batch spans multiple conversations")
		}
	}
	appended, err := h.messages.AppendBatch(ctx, messages, conversation)
	if err != nil {
		return nil, err
	}
	if len(appended) != len(messages) {
		return nil, domainerrors.Internal("message persist batch returned a mismatched row count")
	}
	results := make([]SendMessageResult, len(appended))
	for i := range appended {
		result, err := h.afterCommit(ctx, messages[i], appended[i])
		if err != nil {
			return nil, err
		}
		results[i] = result
	}
	return results, nil
}

// afterCommit applies the post-persistence effects shared by the synchronous and
// async paths. The derived state is idempotent: replaying it on a deduplicated
// send self-heals a conversation whose post-commit state write failed.
func (h *SendMessageHandler) afterCommit(ctx context.Context, message *model.Message, result repository.AppendResult) (SendMessageResult, error) {
	if result.Message == nil {
		return SendMessageResult{}, domainerrors.Internal("message persistence returned no row")
	}
	stored := result.Message
	stored.Participants = message.Participants
	if h.publicIDs != nil {
		h.publicIDs.Enrich(ctx, stored)
	}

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

// newMessage allocates the server message id and send time and builds the domain
// message. The server receive time is seeded with the send time: on the async
// path it is what the seq-less ACK reports as created_at (the store overwrites it
// with the database default on the synchronous path).
func (h *SendMessageHandler) newMessage(ctx context.Context, prepared preparedSend) (*model.Message, error) {
	if h.ids == nil {
		return nil, domainerrors.Internal("message id generator is not configured")
	}
	messageID, err := h.ids.NextMessageID(ctx, prepared.chatType)
	if err != nil {
		return nil, err
	}
	publicID, err := publicid.New(publicid.KindMsg)
	if err != nil {
		return nil, domainerrors.InternalWithCause(err)
	}
	sendTime := time.Now().UTC()
	if h.clock != nil {
		sendTime = h.clock.Now().UTC()
	}
	message, err := model.NewMessage(model.NewMessageParams{
		ID:             messageID,
		PublicID:       publicID,
		ClientMsgID:    prepared.clientMsgID,
		SenderID:       prepared.senderID,
		ReceiverID:     prepared.receiverID,
		GroupID:        prepared.groupID,
		ChatType:       prepared.chatType,
		ConversationID: prepared.conversation.ID,
		Content:        prepared.content,
		Origin:         prepared.origin,
		Agent:          prepared.agent,
		ClientSendTime: sendTime,
		Participants:   prepared.participants,
	})
	if err != nil {
		return nil, err
	}
	message.ServerReceivedAt = sendTime
	return message, nil
}

// conversationOf rebuilds the conversation a stored message belongs to (the
// async consumer only has the stored domain message, not the original command).
func conversationOf(message *model.Message) (model.Conversation, error) {
	if message == nil {
		return model.Conversation{}, domainerrors.InvalidArgument("message is required")
	}
	conversation, err := model.NewConversation(message.ChatType, message.SenderID, message.ReceiverID, message.GroupID)
	if err != nil {
		return model.Conversation{}, err
	}
	if conversation.ID != message.ConversationID {
		return model.Conversation{}, domainerrors.Internal("message conversation_id does not match its chat shape")
	}
	return conversation, nil
}

// prepareSend normalises and validates the command through the domain model. It
// writes nothing and allocates no id.
func prepareSend(cmd SendMessage) (preparedSend, error) {
	senderID, err := model.NormalizeRequiredID(cmd.SenderID, "sender_id")
	if err != nil {
		return preparedSend{}, err
	}
	chatType, err := model.ParseChatType(cmd.ChatType)
	if err != nil {
		return preparedSend{}, err
	}
	clientMsgID, err := model.NormalizeRequiredID(cmd.ClientMsgID, "client_msg_id")
	if err != nil {
		return preparedSend{}, err
	}
	content, err := model.NewContent(cmd.ContentType, cmd.Content)
	if err != nil {
		return preparedSend{}, err
	}
	origin, err := model.ParseMessageOrigin(cmd.MessageOrigin)
	if err != nil {
		return preparedSend{}, err
	}
	agent, err := model.NewAgentMetadata(origin, senderID, model.AgentMetadata{
		AgentAccountID:        cmd.AgentAccountID,
		TriggerMessageID:      cmd.TriggerServerMsgID,
		AgentRunID:            cmd.AgentRunID,
		AllowRecursiveTrigger: cmd.AllowRecursiveTrigger,
	})
	if err != nil {
		return preparedSend{}, err
	}
	conversation, err := model.NewConversation(chatType, senderID, cmd.ReceiverID, cmd.GroupID)
	if err != nil {
		return preparedSend{}, err
	}
	participants, err := resolveParticipants(chatType, senderID, conversation, cmd.ParticipantUserIDs)
	if err != nil {
		return preparedSend{}, err
	}
	return preparedSend{
		senderID:     senderID,
		chatType:     chatType,
		clientMsgID:  clientMsgID,
		content:      content,
		origin:       origin,
		agent:        agent,
		conversation: conversation,
		participants: participants,
		receiverID:   conversation.SingleUserB,
		groupID:      conversation.GroupID,
	}, nil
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
