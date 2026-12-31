// Package event defines the messages context's domain events.
//
// Phase 1 only defines the types: nothing publishes them and no outbox table is
// involved (the transactional outbox is a Phase 2 concern, see
// docs/design-docs/ddd-context-map.md). The application layer already accepts an
// EventPublisher port so wiring a real publisher later is a composition-root
// change, not a use-case change.
package event

import "time"

// Event is a domain event of the messages context.
type Event interface {
	// Name is the stable event name used by downstream consumers.
	Name() string
	// OccurredAt is when the fact happened.
	OccurredAt() time.Time
}

const (
	// MessageSentName is emitted after a message row is committed (both a fresh
	// send and an idempotent replay may emit it; consumers dedupe on message id).
	MessageSentName = "messages.message.sent"
	// MessageReadName is emitted after a user's read pointer advances.
	MessageReadName = "messages.message.read"
)

// MessageSent is the fact that a message was durably accepted.
type MessageSent struct {
	MessageID      int64
	ConversationID string
	ChatType       string
	SenderID       string
	ReceiverID     string
	GroupID        string
	Seq            int64
	SendTime       time.Time
}

func (e MessageSent) Name() string { return MessageSentName }

func (e MessageSent) OccurredAt() time.Time { return e.SendTime }

// MessageRead is the fact that a user's read watermark advanced.
type MessageRead struct {
	UserID         string
	ConversationID string
	HasReadSeq     int64
	MaxSeq         int64
	Updated        bool
	ReadAt         time.Time
}

func (e MessageRead) Name() string { return MessageReadName }

func (e MessageRead) OccurredAt() time.Time { return e.ReadAt }
