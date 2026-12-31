// Package repository defines the messages context's persistence ports. The
// interfaces speak domain types only; the Postgres implementations live in
// internal/infrastructure/persistence/postgres and the application tests use
// in-memory fakes.
package repository

import (
	"context"

	"github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// IdempotencyKey is the messages table's idempotency key:
// unique (sender_account_id, client_msg_id).
type IdempotencyKey struct {
	SenderID    string
	ClientMsgID string
}

// AppendResult is the committed outcome of one send.
type AppendResult struct {
	Message *model.Message
	// Deduplicated means the idempotency key already existed with the same
	// payload hash: Message is the originally committed message, not a new one.
	Deduplicated bool
}

// MessageRepository owns message rows and the write path's seq/idempotency
// semantics.
type MessageRepository interface {
	// Append persists one message in a conversation. The store allocates the
	// message's seq (contiguous per conversation) and resolves the idempotency
	// key: a replay of the same payload returns the original row with
	// Deduplicated=true, a replay with a different payload returns
	// ErrIdempotentConflict.
	Append(ctx context.Context, message *model.Message, conversation model.Conversation) (AppendResult, error)
	// AppendBatch persists an ordered group of messages that all belong to ONE
	// conversation, committing them together (one seq range + one multi-row
	// insert when the group fits the store's batch cap). Results are returned in
	// input order; idempotency semantics are the same as Append, so replaying a
	// stream batch never writes twice. The messages' Seq fields are ignored.
	AppendBatch(ctx context.Context, messages []*model.Message, conversation model.Conversation) ([]AppendResult, error)
	// FindBySenderClient reads a committed message by its idempotency key.
	FindBySenderClient(ctx context.Context, senderID, clientMsgID string) (*model.Message, error)
	// ListRange pages a conversation's messages by seq.
	ListRange(ctx context.Context, conversationID model.ConversationID, fromSeq, toSeq, maxSeq model.Seq, limit int, order model.Order) (model.MessagePage, error)
	// Count returns the total message count (admin read-only projection).
	Count(ctx context.Context) (int64, error)
}

// RecentConversation is the admin recent-conversation projection.
type RecentConversation struct {
	ConversationID model.ConversationID
	MaxSeq         model.Seq
	LastMessageID  model.MessageID
}

// ConversationRepository owns conversation rows (the seq watermarks and the
// conversation-level projections).
type ConversationRepository interface {
	// Count returns the total conversation count (admin read-only projection).
	Count(ctx context.Context) (int64, error)
	// ListRecent returns the most recently active conversations.
	ListRecent(ctx context.Context, limit int) ([]RecentConversation, error)
}

// StateRepository owns the per-user conversation state rows (read pointer and
// visibility boundary).
type StateRepository interface {
	// ListConversationIDs returns the user's conversations ordered by recency.
	ListConversationIDs(ctx context.Context, userID string) ([]model.ConversationID, error)
	// RepairDirect materialises the user's state row for a single conversation
	// (visible_start_seq repair for single chats).
	RepairDirect(ctx context.Context, userID string, conversationID model.ConversationID) error
	// RepairAllDirect materialises the user's state rows for every single chat.
	RepairAllDirect(ctx context.Context, userID string) error
	// LockReadState reads the state under a row lock (mark-read transaction).
	LockReadState(ctx context.Context, userID string, conversationID model.ConversationID) (model.ReadProgress, error)
	// AdvanceLastReadSeq moves the read pointer forward (never backwards).
	AdvanceLastReadSeq(ctx context.Context, userID string, conversationID model.ConversationID, seq model.Seq) error
	// QueryState returns the user-scoped seq view of one conversation.
	QueryState(ctx context.Context, userID string, conversationID model.ConversationID) (model.ConversationState, error)
	// QueryStates returns the user-scoped seq view of many conversations in one
	// storage round trip (no per-conversation query). Missing conversations are
	// absent from the result instead of failing the whole batch.
	QueryStates(ctx context.Context, userID string, conversationIDs []model.ConversationID) ([]model.ConversationState, error)
	// Bounds returns the user-scoped seq window of one conversation.
	Bounds(ctx context.Context, userID string, conversationID model.ConversationID) (model.VisibleBounds, error)
}
