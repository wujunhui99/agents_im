package agent

import "time"

// AgentProfile is the internal Agent row the runtime serves.
type AgentProfile struct {
	AccountID     string
	PublicID      string
	DisplayName   string
	Description   string
	SystemPrompt  string
	ModelProvider string
	ModelName     string
	Status        string
}

// InboundMessage is one stored chat message in the bounded context window.
type InboundMessage struct {
	// InternalID is the internal messages.message_id (decimal string).
	InternalID string
	// PublicID is the client-facing msg_... id (empty for legacy rows).
	PublicID string
	Seq      int64
	SenderID string
	// SenderPublicID is the hum_.../agt_... public id (empty if unknown).
	SenderPublicID string
	// SenderAccountType is the accounts.account_type DB value.
	SenderAccountType int64
	ContentType       int64
	Text              string
	Origin            int64
	CreatedAt         time.Time
}

// IsFromAgent reports whether the message sender is an Agent account.
func (m InboundMessage) IsFromAgent() bool { return m.SenderAccountType == 2 }

// PublicOrInternalID returns the client-facing id when present.
func (m InboundMessage) PublicOrInternalID() string {
	if m.PublicID != "" {
		return m.PublicID
	}
	return m.InternalID
}

// PendingConversation is one conversation with messages newer than the cursor.
type PendingConversation struct {
	ConversationID string
	LastSeenSeq    int64
	MaxSeq         int64
}

// RunStatus values persisted in agent_runs.status.
const (
	RunStatusPending   = "pending"
	RunStatusRunning   = "running"
	RunStatusSucceeded = "succeeded"
	RunStatusFailed    = "failed"
	RunStatusRefunded  = "refunded"
)

// Run is one agent_runs row.
type Run struct {
	RunID            string
	AgentAccountID   string
	ConversationID   string
	TriggerMessageID string
	IdempotencyKey   string
	Status           string
	Provider         string
	Model            string
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	CreditReserved   int64
	CreditCharged    int64
	ReplyMessageID   string
	Error            string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
