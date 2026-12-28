package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerMailTools adds the agent mailbox surface. The mailbox is owned by
// service/mailbox; these handlers only validate the MCP argument shape and map
// the authenticated agent id onto that service's narrow internal API.
func (s *Server) registerMailTools() {
	addTool(s, toolSpec{
		Name: "claim_mailbox",
		Description: "Claim the mailbox for this agent with a custom prefix. The address is " +
			"<prefix>@agtim.xyz. Exactly one mailbox is allowed per agent; repeating the same " +
			"prefix is idempotent, while a different prefix returns ALREADY_EXISTS. Prefixes are " +
			"global and case-insensitive; 3-32 lowercase letters, digits, dots, underscores or " +
			"hyphens, starting/ending with a letter or digit, no consecutive dots, and no reserved names.",
		Scope:       scope.MailWrite,
		InputSchema: claimMailboxSchema(),
		Idempotent:  true,
	}, s.claimMailbox)

	addTool(s, toolSpec{
		Name:        "get_mailbox",
		Description: "Return the mailbox address currently claimed by this agent. Returns NOT_FOUND until claim_mailbox succeeds.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
	}, s.getMailbox)

	addTool(s, toolSpec{
		Name: "list_inbox",
		Description: "List messages received by this agent's mailbox, newest first. Only message " +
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
		Description: "Read one message from this agent's mailbox and mark it as read. Both text_body " +
			"and html_body are returned when present. message_id must come from list_inbox. " +
			"Messages belonging to another mailbox are indistinguishable from missing messages.",
		Scope:       scope.MailRead,
		InputSchema: readEmailSchema(),
		Idempotent:  true,
	}, s.readEmail)
}

type claimMailboxInput struct {
	Prefix string `json:"prefix"`
}

type mailboxOutput struct {
	Mailbox backend.Mailbox `json:"mailbox"`
}

type listInboxInput struct {
	Limit      *int32 `json:"limit"`
	Cursor     string `json:"cursor"`
	UnreadOnly bool   `json:"unread_only"`
}

type readEmailInput struct {
	MessageID string `json:"message_id"`
}

type readEmailOutput struct {
	Message backend.MailMessage `json:"message"`
}

func (s *Server) claimMailbox(ctx context.Context, in claimMailboxInput, session auth.Session) (mailboxOutput, error) {
	if s.mail == nil {
		return mailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	prefix := strings.TrimSpace(in.Prefix)
	if prefix == "" {
		return mailboxOutput{}, apperror.InvalidArgumentField("prefix is required", "prefix")
	}
	mailbox, err := s.mail.ClaimMailbox(ctx, session.AgentID, prefix)
	if err != nil {
		return mailboxOutput{}, err
	}
	if mailbox == nil {
		return mailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return mailboxOutput{Mailbox: *mailbox}, nil
}

func (s *Server) getMailbox(ctx context.Context, _ struct{}, session auth.Session) (mailboxOutput, error) {
	if s.mail == nil {
		return mailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	mailbox, err := s.mail.GetMailbox(ctx, session.AgentID)
	if err != nil {
		return mailboxOutput{}, err
	}
	if mailbox == nil {
		return mailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return mailboxOutput{Mailbox: *mailbox}, nil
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
	page, err := s.mail.ListInbox(ctx, session.AgentID, limit, strings.TrimSpace(in.Cursor), in.UnreadOnly)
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
	message, err := s.mail.ReadEmail(ctx, session.AgentID, messageID)
	if err != nil {
		return readEmailOutput{}, err
	}
	if message == nil {
		return readEmailOutput{}, apperror.Internal("mailbox service returned an empty message")
	}
	return readEmailOutput{Message: *message}, nil
}
