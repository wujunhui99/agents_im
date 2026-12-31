package service

import (
	"time"

	"github.com/google/uuid"
)

// Mailbox is a claimed address. ID and AgentID stay internal to the service.
// IsPrimary is persisted; Status is derived at read time ("active" or
// "read_only") from the Agent's service capacity and retention order and is
// never stored.
type Mailbox struct {
	ID        uuid.UUID
	AgentID   string
	Address   string
	Prefix    string
	Domain    string
	IsPrimary bool
	// IsFree records whether this mailbox was allocated against free capacity
	// (the user-level free pool for owned Agents, or the legacy per-Agent free
	// rule for ownerless Agents). It never decides status/capacity, which stay
	// derived from quota_subjects + active grants.
	IsFree bool
	// OrgID is the optional owning organization public id (org_...). Empty
	// means owner-only; a mailbox belongs to at most one organization.
	OrgID     string
	Status    string
	CreatedAt time.Time
}

// Mailbox statuses. They are derived, not persisted.
const (
	MailboxStatusActive   = "active"
	MailboxStatusReadOnly = "read_only"
)

// QuotaSubject is the persisted free-capacity row for an Agent. It is created
// lazily on the first claim or grant; GET endpoints never create it.
type QuotaSubject struct {
	AgentID      string
	BaseQuantity int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// QuotaGrant is one paid capacity grant. Capacity only counts while the grant
// is not revoked and starts_at <= now < expires_at. There is no renewal.
type QuotaGrant struct {
	GrantID        uuid.UUID
	AgentID        string
	Quantity       int
	Source         string
	OrderID        string
	OrderLineID    string
	BuyerAccountID string
	StartsAt       time.Time
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	Reason         string
	IdempotencyKey string
	Status         string
	CreatedAt      time.Time
}

// Grant statuses reported in API responses.
const (
	GrantStatusActive  = "active"
	GrantStatusExpired = "expired"
	GrantStatusRevoked = "revoked"
)

// QuotaGrantView is the quota projection of one grant.
type QuotaGrantView struct {
	GrantID   uuid.UUID
	Quantity  int
	StartsAt  time.Time
	ExpiresAt time.Time
	Status    string
}

// Quota is the derived capacity for an Agent. UsedQuantity counts every
// mailbox (including read-only ones); purchased_quantity counts only active,
// non-revoked grants; available_quantity = max(0, claim_capacity - used).
type Quota struct {
	BaseQuantity      int
	PurchasedQuantity int
	UsedQuantity      int
	AvailableQuantity int
	ClaimCapacity     int
	ServiceCapacity   int
	OverQuota         int
	Grants            []QuotaGrantView
}

// ClaimResult is returned by claim and the primary-mailbox lookup.
type ClaimResult struct {
	Mailbox Mailbox
	Quota   Quota
}

// MailboxList is the ordered mailbox list plus the current quota.
type MailboxList struct {
	Mailboxes []Mailbox
	Quota     Quota
}

// GrantRequest is the raw JSON body for POST /internal/grants. Validation lives
// in the service; times are RFC 3339 strings.
type GrantRequest struct {
	AgentID        string `json:"agent_id"`
	Quantity       int    `json:"quantity"`
	Source         string `json:"source"`
	OrderID        string `json:"order_id"`
	OrderLineID    string `json:"order_line_id"`
	BuyerAccountID string `json:"buyer_account_id"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

// GrantResult is returned by grant creation; Status is the grant status at
// creation/read time.
type GrantResult struct {
	Grant QuotaGrant
	Quota Quota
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
// MailboxID optionally selects one of the Agent's mailboxes; empty means the
// primary mailbox.
type InboxQuery struct {
	Limit      string
	Cursor     string
	UnreadOnly string
	MailboxID  string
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
