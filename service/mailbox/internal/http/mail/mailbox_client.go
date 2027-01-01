package mail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MailboxClient calls the mailbox service's cluster-internal HTTP API. Every
// owner-scoped request carries the internal bearer token and the server-verified
// human owner public id (X-Mail-Owner-ID).
type MailboxClient struct {
	upstream *upstreamClient
}

func NewMailboxClient(baseURL, token string) *MailboxClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultMailboxURL
	}
	return &MailboxClient{
		upstream: newUpstreamClient(
			baseURL,
			token,
			"mailbox service is not configured",
			"mailbox service is unavailable",
		),
	}
}

// MailboxesData is the mailbox summary payload passed through to the browser.
type MailboxesData struct {
	Mailboxes json.RawMessage `json:"mailboxes"`
	Quota     json.RawMessage `json:"quota"`
}

// ClaimMailboxRequest is the only client-controlled claim body.
type ClaimMailboxRequest struct {
	Prefix string `json:"prefix"`
	Domain string `json:"domain,omitempty"`
}

// ClaimMailboxData is the claim result passed through to the browser.
type ClaimMailboxData struct {
	Mailbox json.RawMessage `json:"mailbox"`
	Quota   json.RawMessage `json:"quota"`
}

// MailDomainsData lists the claimable mailbox domains and the default domain.
type MailDomainsData struct {
	Domains       []string `json:"domains"`
	DefaultDomain string   `json:"default_domain"`
}

// InboxData is one page of message summaries.
type InboxData struct {
	Messages   json.RawMessage `json:"messages"`
	NextCursor string          `json:"next_cursor"`
}

// MessageData is one full message.
type MessageData struct {
	Message json.RawMessage `json:"message"`
}

// OrganizationMailboxesData lists the mailboxes assigned to one organization.
type OrganizationMailboxesData struct {
	Mailboxes json.RawMessage `json:"mailboxes"`
}

// MailboxData is the single-mailbox payload returned by assignment changes.
type MailboxData struct {
	Mailbox json.RawMessage `json:"mailbox"`
}

func (c *MailboxClient) ListMailboxes(ctx context.Context, ownerID string) (*MailboxesData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailboxesData
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/mailboxes", nil, ownerID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Mailboxes) == 0 {
		out.Mailboxes = json.RawMessage("[]")
	}
	return &out, nil
}

func (c *MailboxClient) ClaimMailbox(ctx context.Context, ownerID string, req ClaimMailboxRequest) (*ClaimMailboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out ClaimMailboxData
	if err := c.upstream.do(ctx, http.MethodPost, "/internal/mailboxes/claim", nil, ownerID, req, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *MailboxClient) ListDomains(ctx context.Context, ownerID string) (*MailDomainsData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailDomainsData
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/domains", nil, ownerID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if out.Domains == nil {
		out.Domains = []string{}
	}
	return &out, nil
}

func (c *MailboxClient) Inbox(
	ctx context.Context,
	ownerID string,
	mailboxID string,
	limit int,
	cursor string,
	unreadOnly bool,
) (*InboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	query := url.Values{}
	query.Set("mailbox_id", mailboxID)
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	query.Set("unread_only", strconv.FormatBool(unreadOnly))

	var out InboxData
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/inbox", query, ownerID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Messages) == 0 {
		out.Messages = json.RawMessage("[]")
	}
	return &out, nil
}

func (c *MailboxClient) GetMessage(
	ctx context.Context,
	ownerID string,
	mailboxID string,
	messageID string,
) (*MessageData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	query := url.Values{}
	query.Set("mailbox_id", mailboxID)

	var out MessageData
	path := "/internal/messages/" + messageID
	if err := c.upstream.do(ctx, http.MethodGet, path, query, ownerID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListOrganizationMailboxes proxies GET /internal/organizations/{org_id}/mailboxes.
// The BFF has already verified the caller's active organization membership; the
// mailbox service is called with the internal token only (no X-Mail-Owner-ID).
func (c *MailboxClient) ListOrganizationMailboxes(ctx context.Context, orgID string) (*OrganizationMailboxesData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out OrganizationMailboxesData
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes"
	if err := c.upstream.do(ctx, http.MethodGet, path, nil, "", nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Mailboxes) == 0 {
		out.Mailboxes = json.RawMessage("[]")
	}
	return &out, nil
}

// ListOrganizationInbox proxies one read-only organization mailbox inbox page.
func (c *MailboxClient) ListOrganizationInbox(
	ctx context.Context,
	orgID string,
	mailboxID string,
	limit int,
	cursor string,
	unreadOnly bool,
) (*InboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	query.Set("unread_only", strconv.FormatBool(unreadOnly))
	var out InboxData
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes/" + url.PathEscape(mailboxID) + "/messages"
	if err := c.upstream.do(ctx, http.MethodGet, path, query, "", nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Messages) == 0 {
		out.Messages = json.RawMessage("[]")
	}
	return &out, nil
}

// GetOrganizationMessage proxies a non-mutating organization message read.
func (c *MailboxClient) GetOrganizationMessage(
	ctx context.Context,
	orgID string,
	mailboxID string,
	messageID string,
) (*MessageData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MessageData
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes/" + url.PathEscape(mailboxID) + "/messages/" + url.PathEscape(messageID)
	if err := c.upstream.do(ctx, http.MethodGet, path, nil, "", nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

// AssignMailboxOrganization assigns one owned mailbox to the verified
// organization. The owning human comes from the session-derived owner id.
func (c *MailboxClient) AssignMailboxOrganization(ctx context.Context, ownerID, mailboxID, orgID string) (*MailboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailboxData
	path := "/internal/mailboxes/" + url.PathEscape(mailboxID) + "/organization"
	body := map[string]string{"org_id": orgID}
	if err := c.upstream.do(ctx, http.MethodPut, path, nil, ownerID, body, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveMailboxOrganization clears the owning organization for one mailbox.
func (c *MailboxClient) RemoveMailboxOrganization(ctx context.Context, ownerID, mailboxID string) (*MailboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailboxData
	path := "/internal/mailboxes/" + url.PathEscape(mailboxID) + "/organization"
	if err := c.upstream.do(ctx, http.MethodDelete, path, nil, ownerID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}
