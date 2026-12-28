package backend

import "context"

// Mailbox is the public projection of the mailbox owned by an agent.
type Mailbox struct {
	Address   string `json:"address"`
	Prefix    string `json:"prefix"`
	Domain    string `json:"domain"`
	CreatedAt string `json:"created_at"`
}

// MailSummary is one inbox row. Message bodies stay out of list responses.
type MailSummary struct {
	ID             string   `json:"id"`
	From           string   `json:"from"`
	FromName       string   `json:"from_name,omitempty"`
	To             []string `json:"to"`
	Subject        string   `json:"subject"`
	Snippet        string   `json:"snippet"`
	ReceivedAt     string   `json:"received_at"`
	IsRead         bool     `json:"is_read"`
	HasAttachments bool     `json:"has_attachments"`
}

// MailAttachment is metadata only; attachment bytes are not exposed yet.
type MailAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

// MailMessage is the full message projection returned by read_email.
type MailMessage struct {
	ID          string           `json:"id"`
	From        string           `json:"from"`
	FromName    string           `json:"from_name,omitempty"`
	To          []string         `json:"to"`
	CC          []string         `json:"cc"`
	Subject     string           `json:"subject"`
	TextBody    string           `json:"text_body"`
	HTMLBody    string           `json:"html_body"`
	ReceivedAt  string           `json:"received_at"`
	IsRead      bool             `json:"is_read"`
	Attachments []MailAttachment `json:"attachments"`
}

// MailInboxPage is one newest-first page of an agent's inbox.
type MailInboxPage struct {
	Messages   []MailSummary `json:"messages"`
	NextCursor string        `json:"next_cursor"`
}

// MailBackend is the narrow port used by the mail MCP tools. Mailbox state
// belongs to the mailbox service, not to the MCP adapter.
type MailBackend interface {
	ClaimMailbox(ctx context.Context, agentID, prefix string) (*Mailbox, error)
	GetMailbox(ctx context.Context, agentID string) (*Mailbox, error)
	ListInbox(ctx context.Context, agentID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error)
	ReadEmail(ctx context.Context, agentID, messageID string) (*MailMessage, error)
}
