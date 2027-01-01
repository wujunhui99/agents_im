package service

import (
	"time"

	"github.com/google/uuid"
)

// Mailbox is a claimed address owned by a human account (or a legacy ownerless
// Agent). OwnerAccountID is the internal public.accounts.account_id and stays
// internal to the service. IsPrimary is persisted; Status is derived at read
// time from the owner's service capacity and retention order and is never
// stored.
type Mailbox struct {
	ID             uuid.UUID
	OwnerAccountID string
	Address        string
	Prefix         string
	Domain         string
	IsPrimary      bool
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

// MailOwner is the resolved mailbox owner behind a token/tool subject.
// AccountID is the internal public.accounts.account_id (or a legacy public id
// when an orphan row has no account). IsHuman distinguishes a human-owned
// mailbox pool from a legacy ownerless Agent pool.
type MailOwner struct {
	AccountID string
	IsHuman   bool
}

// Mailbox statuses. They are derived, not persisted.
const (
	MailboxStatusActive   = "active"
	MailboxStatusReadOnly = "read_only"
)

// QuotaSubject is the persisted free-capacity row for one mailbox owner. It is
// created lazily on the first claim or grant; GET endpoints never create it.
type QuotaSubject struct {
	OwnerAccountID string
	BaseQuantity   int
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// QuotaGrant is one paid capacity grant. Capacity only counts while the grant
// is not revoked and starts_at <= now < expires_at. There is no renewal.
type QuotaGrant struct {
	GrantID        uuid.UUID
	OwnerAccountID string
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
	// OwnerPlanQuantity is the owner's effective paid plan seats (active row
	// inside [starts_at, expires_at)); OwnerPlanAllocated is how many of those
	// seats are allocated to this Agent's overflow mailboxes. Both are 0 when
	// the owner has no effective plan; per-Agent grants/free rules then behave
	// exactly as before.
	OwnerPlanQuantity  int
	OwnerPlanAllocated int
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
	// OwnerAccountID is the human owner (hum_ public id). AgentID is kept for
	// legacy mailpay orders and is resolved to its human owner when one
	// exists. At least one of the two is required.
	OwnerAccountID string `json:"owner_account_id"`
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

// Owner plan entitlement statuses and bounds (migration 056).
const (
	OwnerPlanStatusActive  = "active"
	OwnerPlanStatusRevoked = "revoked"
	OwnerPlanMaxSeats      = 100000
)

// OwnerPlanEntitlement is the persisted mailbox-seat entitlement for one human
// owner, keyed by the internal public.accounts.account_id. Effective seats
// count only while Status is active and StartsAt <= now < ExpiresAt.
type OwnerPlanEntitlement struct {
	OwnerAccountID string
	SubscriptionID string
	MailboxSeats   int
	Status         string
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
	UpdatedAt      time.Time
}

// OwnerPlanRequest is the raw JSON body for POST /internal/owner-plan.
// MailboxSeats is a pointer so an omitted field is rejected while an explicit
// 0 seat entitlement is accepted.
type OwnerPlanRequest struct {
	OwnerAccountID string `json:"owner_account_id"`
	SubscriptionID string `json:"subscription_id"`
	MailboxSeats   *int   `json:"mailbox_seats"`
	Status         string `json:"status"`
	StartsAt       string `json:"starts_at"`
	ExpiresAt      string `json:"expires_at"`
	IdempotencyKey string `json:"idempotency_key"`
}

// OwnerPlanEntitlementView is the API projection of an owner entitlement.
// OwnerAccountID is the public hum_... id, never the internal account id.
type OwnerPlanEntitlementView struct {
	OwnerAccountID string
	SubscriptionID string
	MailboxSeats   int
	Status         string
	StartsAt       time.Time
	ExpiresAt      time.Time
	IdempotencyKey string
	UpdatedAt      time.Time
}

// OwnerPlanResult is returned by POST /internal/owner-plan.
type OwnerPlanResult struct {
	Entitlement OwnerPlanEntitlementView
}

// OwnerPlanQuota is the owner-level usage projection returned by
// GET /internal/owner-plan/quota. PlanStatus is one of none, active, revoked,
// pending (row active but starts_at is in the future) or expired.
type OwnerPlanQuota struct {
	OwnerAccountID    string
	PlanSeats         int
	PlanStatus        string
	PlanExpiresAt     time.Time
	BaseQuantity      int
	PurchasedQuantity int
	UsedQuantity      int
	ServiceCapacity   int
	AvailableQuantity int
	OverQuota         int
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
