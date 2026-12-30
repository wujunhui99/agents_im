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
// request carries the internal bearer token and the server-verified Agent ID.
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

func (c *MailboxClient) ListMailboxes(ctx context.Context, agentID string) (*MailboxesData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailboxesData
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/mailboxes", nil, agentID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Mailboxes) == 0 {
		out.Mailboxes = json.RawMessage("[]")
	}
	return &out, nil
}

func (c *MailboxClient) ClaimMailbox(ctx context.Context, agentID string, req ClaimMailboxRequest) (*ClaimMailboxData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out ClaimMailboxData
	if err := c.upstream.do(ctx, http.MethodPost, "/internal/mailboxes/claim", nil, agentID, req, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *MailboxClient) ListDomains(ctx context.Context, agentID string) (*MailDomainsData, error) {
	if c == nil {
		return nil, newUpstreamUnavailable("mailbox service is not configured")
	}
	var out MailDomainsData
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/domains", nil, agentID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if out.Domains == nil {
		out.Domains = []string{}
	}
	return &out, nil
}

func (c *MailboxClient) Inbox(
	ctx context.Context,
	agentID string,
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
	if err := c.upstream.do(ctx, http.MethodGet, "/internal/inbox", query, agentID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	if len(out.Messages) == 0 {
		out.Messages = json.RawMessage("[]")
	}
	return &out, nil
}

func (c *MailboxClient) GetMessage(
	ctx context.Context,
	agentID string,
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
	if err := c.upstream.do(ctx, http.MethodGet, path, query, agentID, nil, &out, mailboxRequestTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}
