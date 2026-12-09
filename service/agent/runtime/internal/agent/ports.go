package agent

import (
	"context"
	"time"
)

// Store is the persistence port used by the orchestrator.
type Store interface {
	Agent(ctx context.Context, accountID string) (AgentProfile, error)
	PendingConversations(ctx context.Context, agentID string, limit int) ([]PendingConversation, error)
	MessagesAfter(ctx context.Context, conversationID string, fromSeq, toSeq int64) ([]InboundMessage, error)
	RecentMessages(ctx context.Context, conversationID string, uptoSeq int64, limit int) ([]InboundMessage, error)
	AdvanceState(ctx context.Context, agentID, conversationID string, seq int64) error

	CreateRun(ctx context.Context, run Run) (bool, error)
	GetRunByIdempotencyKey(ctx context.Context, key string) (Run, error)
	MarkRunRunning(ctx context.Context, runID, provider, model string, reserved int64) error
	MarkRunSucceeded(ctx context.Context, runID, provider string, promptTokens, completionTokens, cachedTokens int, charged int64, replyMessageID string) error
	MarkRunFailed(ctx context.Context, runID, errorText string) error
	StaleRuns(ctx context.Context, olderThan time.Time) ([]Run, error)
	HasReplyForRun(ctx context.Context, runID string) (bool, error)
	RunTriggerSender(ctx context.Context, triggerMessageID string) (string, error)
	CreditOwner(ctx context.Context, senderAccountID string) (ownerType, ownerID string, err error)
	Ping(ctx context.Context) error
}

// CreditClient is the credit-service port. Nil disables billing (tests/local).
type CreditClient interface {
	Reserve(ctx context.Context, ownerType, ownerID, runID, amount string) error
	ChargeExtra(ctx context.Context, ownerType, ownerID, runID, amount string) error
	Refund(ctx context.Context, ownerType, ownerID, runID, amount, reason string) error
}

// Reply is one assistant message to send through the IM pipeline.
type Reply struct {
	AgentID         string
	ReceiverID      string
	Text            string
	TriggerPublicID string
	RunID           string
}

// ReplySender sends an assistant reply through message-rpc.
type ReplySender interface {
	SendReply(ctx context.Context, reply Reply) (messageID string, err error)
}
