package service

import (
	"time"

	"github.com/google/uuid"
)

// Mailbox is a claimed address. ID and AgentID stay internal to the service.
type Mailbox struct {
	ID        uuid.UUID
	AgentID   string
	Address   string
	Prefix    string
	Domain    string
	CreatedAt time.Time
}

// Attachment is metadata only. Binary attachment bytes are never persisted
// separately; the original MIME message remains the source of truth.
type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

// Message is a fully read message in one mailbox.
type Message struct {
	ID          uuid.UUID
	FromAddress string
	FromName    string
	To          []string
	Cc          []string
	Subject     string
	TextBody    string
	HTMLBody    string
	Attachments []Attachment
	ReceivedAt  time.Time
	ReadAt      *time.Time
}

// InboxMessage is the list projection of a message.
type InboxMessage struct {
	ID             uuid.UUID
	Seq            int64
	FromAddress    string
	FromName       string
	To             []string
	Subject        string
	Snippet        string
	ReceivedAt     time.Time
	ReadAt         *time.Time
	HasAttachments bool
}

// InboundMessage is one parsed inbound message ready to be inserted into one
// or more mailboxes. Raw is the original RFC 822 bytes.
type InboundMessage struct {
	MessageIDHeader string
	FromAddress     string
	FromName        string
	To              []string
	Cc              []string
	Subject         string
	TextBody        string
	HTMLBody        string
	Snippet         string
	Headers         map[string][]string
	Attachments     []Attachment
	Raw             []byte
}

// InboxQuery carries the raw query values so validation stays in the service.
type InboxQuery struct {
	Limit      string
	Cursor     string
	UnreadOnly string
}

// InboxPage is one newest-first page and an opaque cursor for the older page.
type InboxPage struct {
	Messages   []InboxMessage
	NextCursor string
}

// InboundResult reports how many mailboxes received the message and how many
// unique recipient addresses were deliberately ignored.
type InboundResult struct {
	Delivered int
	Ignored   int
}
