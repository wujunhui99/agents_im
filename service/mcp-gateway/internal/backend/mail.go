package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// CodeQuotaExceeded reports that the agent has no mailbox capacity left. The
// mailbox service returns QUOTA_EXCEEDED (409) and this gateway forwards it as
// a distinct code so callers can tell it apart from an address conflict.
const CodeQuotaExceeded apperror.Code = "QUOTA_EXCEEDED"

// Mailbox is the public projection of one mailbox owned by an agent.
type Mailbox struct {
	ID        string `json:"id"`
	Address   string `json:"address"`
	Prefix    string `json:"prefix"`
	Domain    string `json:"domain"`
	IsPrimary bool   `json:"is_primary"`
	// OrgID is the optional owning organization public id (org_...). Empty
	// means the mailbox is owner-only.
	OrgID     string `json:"org_id,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

// MailGrant is one time-bounded extra mailbox capacity grant.
type MailGrant struct {
	GrantID   string `json:"grant_id"`
	Quantity  int    `json:"quantity"`
	StartsAt  string `json:"starts_at"`
	ExpiresAt string `json:"expires_at"`
	Status    string `json:"status"`
}

// MailQuota is the agent's mailbox capacity view returned by the mailbox
// service. base_quantity is the free allowance (currently 3, earned as one
// free mailbox on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz; agtim.io
// and duplicate same-suffix mailboxes need purchased capacity), and grants
// are time-bounded additions on top of it.
type MailQuota struct {
	BaseQuantity      int         `json:"base_quantity"`
	PurchasedQuantity int         `json:"purchased_quantity"`
	UsedQuantity      int         `json:"used_quantity"`
	AvailableQuantity int         `json:"available_quantity"`
	ClaimCapacity     int         `json:"claim_capacity"`
	ServiceCapacity   int         `json:"service_capacity"`
	OverQuota         int         `json:"over_quota"`
	Grants            []MailGrant `json:"grants"`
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

// MailInboxPage is one newest-first page of a mailbox's inbox.
type MailInboxPage struct {
	Messages   []MailSummary `json:"messages"`
	NextCursor string        `json:"next_cursor"`
}

// ClaimMailboxInput is the normalized claim_mailbox request. Domain may be
// empty: the mailbox service then chooses its default domain.
type ClaimMailboxInput struct {
	Prefix string
	Domain string
}

// ClaimMailboxResult is the response of claiming a mailbox: the created
// mailbox (with its actual address) plus the agent's updated quota.
type ClaimMailboxResult struct {
	Mailbox Mailbox   `json:"mailbox"`
	Quota   MailQuota `json:"quota"`
}

// MailDomains is the list of claimable mailbox suffix domains and the default
// domain used when a claim omits domain.
type MailDomains struct {
	Domains       []string `json:"domains"`
	DefaultDomain string   `json:"default_domain"`
}

// MailboxList is every mailbox owned by an agent plus its quota.
type MailboxList struct {
	Mailboxes []Mailbox `json:"mailboxes"`
	Quota     MailQuota `json:"quota"`
}

// MailBackend is the narrow port used by the mail MCP tools and the Agent mail
// REST API. Mailbox state belongs to the mailbox service, not to the MCP
// adapter. A mailboxID of "" means the subject's primary mailbox; every lookup
// is scoped by the subject id (agt_ Agent id or hum_ human public id; the
// mailbox service resolves it to the human owner) so another owner's mailbox is
// indistinguishable from a missing one.
type MailBackend interface {
	ClaimMailbox(ctx context.Context, agentID string, in ClaimMailboxInput) (*ClaimMailboxResult, error)
	ListDomains(ctx context.Context, agentID string) (*MailDomains, error)
	GetMailbox(ctx context.Context, agentID, mailboxID string) (*Mailbox, error)
	ListMailboxes(ctx context.Context, agentID string) (*MailboxList, error)
	GetQuota(ctx context.Context, agentID string) (*MailQuota, error)
	ListInbox(ctx context.Context, agentID, mailboxID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error)
	ReadEmail(ctx context.Context, agentID, mailboxID, messageID string) (*MailMessage, error)
	// Organization sharing (issue #716). Assign/remove act on the authenticated
	// agent's own mailbox; the organization read methods are called only after
	// the organization domain has verified the caller's active membership.
	AssignMailboxOrganization(ctx context.Context, agentID, mailboxID, orgID string) (*Mailbox, error)
	RemoveMailboxOrganization(ctx context.Context, agentID, mailboxID string) (*Mailbox, error)
	ListOrganizationMailboxes(ctx context.Context, orgID string) ([]Mailbox, error)
	ListOrganizationInbox(ctx context.Context, orgID, mailboxID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error)
	ReadOrganizationEmail(ctx context.Context, orgID, mailboxID, messageID string) (*MailMessage, error)
}
