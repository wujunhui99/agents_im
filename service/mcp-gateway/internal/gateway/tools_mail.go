package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerMailTools adds the agent mailbox surface. Mailboxes belong to
// service/mailbox; these handlers only validate the MCP argument shape and map
// the authenticated agent id (never a request-supplied agent) onto that
// service's narrow internal API. Omitted mailbox_id selects the primary
// mailbox, preserving the single-mailbox calls from before multi-mailbox.
func (s *Server) registerMailTools() {
	addTool(s, toolSpec{
		Name: "claim_mailbox",
		Description: "Claim a new mailbox for this agent with a custom prefix. Each agent starts " +
			"with capacity for 2 mailboxes and may be granted more; use list_mailboxes or " +
			"get_mailbox_quota to inspect capacity. The address is <prefix>@<domain>; when domain " +
			"is omitted the mailbox service chooses its default domain. Use list_mailbox_domains to " +
			"discover the allowed domain suffixes. Returns the created mailbox " +
			"with its actual address and the updated quota. Prefixes are global and case-insensitive; " +
			"3-32 lowercase letters, digits, dots, underscores or hyphens, starting/ending with a letter " +
			"or digit, no consecutive dots, and no reserved names. Repeating the same claim returns the " +
			"existing mailbox, a taken prefix returns ALREADY_EXISTS, and exhausted capacity returns " +
			"QUOTA_EXCEEDED.",
		Scope:       scope.MailWrite,
		InputSchema: claimMailboxSchema(),
		Idempotent:  true,
	}, s.claimMailbox)

	addTool(s, toolSpec{
		Name: "list_mailbox_domains",
		Description: "List the mailbox domain suffixes available for new claims, together with the " +
			"default domain used when claim_mailbox omits domain. Pass one of these domains as the " +
			"domain argument to claim_mailbox to choose the suffix.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.listMailboxDomains)

	addTool(s, toolSpec{
		Name: "get_mailbox",
		Description: "Return one mailbox owned by this agent. Omit mailbox_id to read the primary " +
			"mailbox; pass an id from list_mailboxes to select another. Returns NOT_FOUND when the " +
			"agent has no mailbox or the mailbox_id is not one of its mailboxes.",
		Scope:       scope.MailRead,
		InputSchema: getMailboxSchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.getMailbox)

	addTool(s, toolSpec{
		Name:        "list_mailboxes",
		Description: "List every mailbox owned by this agent together with the current mailbox quota (base/purchased/used/available quantities, claim and service capacity, over_quota and active grants).",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.listMailboxes)

	addTool(s, toolSpec{
		Name:        "get_mailbox_quota",
		Description: "Return this agent's mailbox quota: base/purchased/used/available mailbox quantities, claim and service capacity, over_quota and active capacity grants.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.getMailboxQuota)

	addTool(s, toolSpec{
		Name: "list_inbox",
		Description: "List messages received by one of this agent's mailboxes, newest first. Omit " +
			"mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Only message " +
			"metadata and a short text snippet are returned; use read_email for the full body. " +
			"Pass the returned next_cursor as cursor for the next page. unread_only filters to " +
			"messages not yet opened with read_email.",
		Scope:       scope.MailRead,
		InputSchema: listInboxSchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.listInbox)

	addTool(s, toolSpec{
		Name: "read_email",
		Description: "Read one message from one of this agent's mailboxes and mark it as read. Omit " +
			"mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Both text_body " +
			"and html_body are returned when present. message_id must come from list_inbox. " +
			"Messages belonging to another mailbox are indistinguishable from missing messages.",
		Scope:       scope.MailRead,
		InputSchema: readEmailSchema(),
		Idempotent:  true,
	}, s.readEmail)
}

type claimMailboxInput struct {
	Prefix string `json:"prefix"`
	Domain string `json:"domain"`
}

type getMailboxInput struct {
	MailboxID string `json:"mailbox_id"`
}

type mailboxOutput struct {
	Mailbox backend.Mailbox `json:"mailbox"`
}

type claimMailboxOutput struct {
	Mailbox backend.Mailbox   `json:"mailbox"`
	Quota   backend.MailQuota `json:"quota"`
}

type listMailboxesOutput struct {
	Mailboxes []backend.Mailbox `json:"mailboxes"`
	Quota     backend.MailQuota `json:"quota"`
}

type mailboxQuotaOutput struct {
	Quota backend.MailQuota `json:"quota"`
}

type listInboxInput struct {
	MailboxID  string `json:"mailbox_id"`
	Limit      *int32 `json:"limit"`
	Cursor     string `json:"cursor"`
	UnreadOnly bool   `json:"unread_only"`
}

type readEmailInput struct {
	MessageID string `json:"message_id"`
	MailboxID string `json:"mailbox_id"`
}

type readEmailOutput struct {
	Message backend.MailMessage `json:"message"`
}

func normalizeMailQuota(quota backend.MailQuota) backend.MailQuota {
	if quota.Grants == nil {
		quota.Grants = []backend.MailGrant{}
	}
	return quota
}

func (s *Server) claimMailbox(ctx context.Context, in claimMailboxInput, session auth.Session) (claimMailboxOutput, error) {
	if s.mail == nil {
		return claimMailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	prefix := strings.TrimSpace(in.Prefix)
	if prefix == "" {
		return claimMailboxOutput{}, apperror.InvalidArgumentField("prefix is required", "prefix")
	}
	claimed, err := s.mail.ClaimMailbox(ctx, session.AgentID, backend.ClaimMailboxInput{
		Prefix: prefix,
		Domain: strings.TrimSpace(in.Domain),
	})
	if err != nil {
		return claimMailboxOutput{}, err
	}
	if claimed == nil {
		return claimMailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return claimMailboxOutput{
		Mailbox: claimed.Mailbox,
		Quota:   normalizeMailQuota(claimed.Quota),
	}, nil
}

func (s *Server) listMailboxDomains(ctx context.Context, _ emptyInput, session auth.Session) (backend.MailDomains, error) {
	if s.mail == nil {
		return backend.MailDomains{}, apperror.Internal("mailbox backend is not configured")
	}
	domains, err := s.mail.ListDomains(ctx, session.AgentID)
	if err != nil {
		return backend.MailDomains{}, err
	}
	if domains == nil {
		return backend.MailDomains{}, apperror.Internal("mailbox service returned an empty domain list")
	}
	if domains.Domains == nil {
		domains.Domains = []string{}
	}
	return *domains, nil
}

func (s *Server) getMailbox(ctx context.Context, in getMailboxInput, session auth.Session) (mailboxOutput, error) {
	if s.mail == nil {
		return mailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	mailbox, err := s.mail.GetMailbox(ctx, session.AgentID, strings.TrimSpace(in.MailboxID))
	if err != nil {
		return mailboxOutput{}, err
	}
	if mailbox == nil {
		return mailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return mailboxOutput{Mailbox: *mailbox}, nil
}

func (s *Server) listMailboxes(ctx context.Context, _ emptyInput, session auth.Session) (listMailboxesOutput, error) {
	if s.mail == nil {
		return listMailboxesOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	list, err := s.mail.ListMailboxes(ctx, session.AgentID)
	if err != nil {
		return listMailboxesOutput{}, err
	}
	if list == nil {
		return listMailboxesOutput{}, apperror.Internal("mailbox service returned an empty mailbox list")
	}
	mailboxes := list.Mailboxes
	if mailboxes == nil {
		mailboxes = []backend.Mailbox{}
	}
	return listMailboxesOutput{
		Mailboxes: mailboxes,
		Quota:     normalizeMailQuota(list.Quota),
	}, nil
}

func (s *Server) getMailboxQuota(ctx context.Context, _ emptyInput, session auth.Session) (mailboxQuotaOutput, error) {
	if s.mail == nil {
		return mailboxQuotaOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	quota, err := s.mail.GetQuota(ctx, session.AgentID)
	if err != nil {
		return mailboxQuotaOutput{}, err
	}
	if quota == nil {
		return mailboxQuotaOutput{}, apperror.Internal("mailbox service returned an empty quota")
	}
	return mailboxQuotaOutput{Quota: normalizeMailQuota(*quota)}, nil
}

func (s *Server) listInbox(ctx context.Context, in listInboxInput, session auth.Session) (backend.MailInboxPage, error) {
	if s.mail == nil {
		return backend.MailInboxPage{}, apperror.Internal("mailbox backend is not configured")
	}
	limit := 20
	if in.Limit != nil {
		limit = int(*in.Limit)
	}
	if limit < 1 || limit > 50 {
		return backend.MailInboxPage{}, apperror.InvalidArgumentField("limit must be between 1 and 50", "limit")
	}
	page, err := s.mail.ListInbox(ctx, session.AgentID, strings.TrimSpace(in.MailboxID), limit, strings.TrimSpace(in.Cursor), in.UnreadOnly)
	if err != nil {
		return backend.MailInboxPage{}, err
	}
	if page == nil {
		return backend.MailInboxPage{}, apperror.Internal("mailbox service returned an empty inbox page")
	}
	return *page, nil
}

func (s *Server) readEmail(ctx context.Context, in readEmailInput, session auth.Session) (readEmailOutput, error) {
	if s.mail == nil {
		return readEmailOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	messageID := strings.TrimSpace(in.MessageID)
	if messageID == "" {
		return readEmailOutput{}, apperror.InvalidArgumentField("message_id is required", "message_id")
	}
	message, err := s.mail.ReadEmail(ctx, session.AgentID, strings.TrimSpace(in.MailboxID), messageID)
	if err != nil {
		return readEmailOutput{}, err
	}
	if message == nil {
		return readEmailOutput{}, apperror.Internal("mailbox service returned an empty message")
	}
	return readEmailOutput{Message: *message}, nil
}
