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
		Name:  "claim_mailbox",
		Title: "Claim mailbox",
		Description: "Claim a new mailbox for this agent with a custom prefix. Free mailboxes come " +
			"from the human owner's free pool: at most 3 free mailboxes total across the owner's " +
			"owned Agents, at most one free mailbox per owned Agent, and at most one free mailbox on " +
			"each of agtsi.xyz, agenticim.xyz and agtrsi.xyz; agtim.io and any mailbox beyond that " +
			"pool require purchased capacity. Ownerless/standalone Agents keep the legacy per-Agent " +
			"free allowance. Use list_mailboxes or get_mailbox_quota to inspect quota. " +
			"The address is <prefix>@<domain>; when domain " +
			"is omitted the mailbox service chooses its default domain. Use list_mailbox_domains to " +
			"discover the allowed domain suffixes. Returns the created mailbox " +
			"with its actual address and the updated quota. Prefixes are global and case-insensitive; " +
			"3-32 lowercase letters, digits, dots, underscores or hyphens, starting/ending with a letter " +
			"or digit, no consecutive dots, and no reserved names. Repeating the same claim returns the " +
			"existing mailbox, a taken prefix returns ALREADY_EXISTS, and a claim that needs capacity " +
			"returns QUOTA_EXCEEDED (field=domain when the suffix cannot use the free pool, field=prefix " +
			"when the agent/owner free pool or overall capacity is exhausted).",
		Scope:       scope.MailWrite,
		InputSchema: claimMailboxSchema(),
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.claimMailbox)

	addTool(s, toolSpec{
		Name:  "list_mailbox_domains",
		Title: "List mailbox domains",
		Description: "List the mailbox domain suffixes available for new claims, together with the " +
			"default domain used when claim_mailbox omits domain. Pass one of these domains as the " +
			"domain argument to claim_mailbox to choose the suffix.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listMailboxDomains)

	addTool(s, toolSpec{
		Name:  "get_mailbox",
		Title: "Get mailbox",
		Description: "Return one mailbox owned by this agent. Omit mailbox_id to read the primary " +
			"mailbox; pass an id from list_mailboxes to select another. Returns NOT_FOUND when the " +
			"agent has no mailbox or the mailbox_id is not one of its mailboxes.",
		Scope:       scope.MailRead,
		InputSchema: getMailboxSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMailbox)

	addTool(s, toolSpec{
		Name:        "list_mailboxes",
		Title:       "List mailboxes",
		Description: "List every mailbox owned by this agent together with the current mailbox quota (base/purchased/used/available quantities, claim and service capacity, over_quota and active grants).",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listMailboxes)

	addTool(s, toolSpec{
		Name:        "get_mailbox_quota",
		Title:       "Get mailbox quota",
		Description: "Return this agent's mailbox quota: base/purchased/used/available mailbox quantities, claim and service capacity, over_quota and active capacity grants. New owned Agents start with base_quantity 1 (one free mailbox per owned Agent) inside the owner's 3-free-mailbox pool; ownerless Agents and grandfathered old Agents keep their stored base_quantity.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMailboxQuota)

	addTool(s, toolSpec{
		Name:  "list_inbox",
		Title: "List inbox messages",
		Description: "List messages received by one of this agent's mailboxes, newest first. Omit " +
			"mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Only message " +
			"metadata and a short text snippet are returned; use read_email for the full body. " +
			"Pass the returned next_cursor as cursor for the next page. unread_only filters to " +
			"messages not yet opened with read_email.",
		Scope:       scope.MailRead,
		InputSchema: listInboxSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listInbox)

	addTool(s, toolSpec{
		Name:  "read_email",
		Title: "Read email",
		Description: "Read one message from one of this agent's mailboxes and mark it as read. Omit " +
			"mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Both text_body " +
			"and html_body are returned when present. message_id must come from list_inbox. " +
			"Messages belonging to another mailbox are indistinguishable from missing messages.",
		Scope:       scope.MailRead,
		InputSchema: readEmailSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.readEmail)

	addTool(s, toolSpec{
		Name:  "create_organization",
		Title: "Create organization",
		Description: "Create a new organization owned by this agent. The agent becomes the owner " +
			"and first member. Provide a name and optional description or max_members; the returned " +
			"organization includes its org_id and invite_code so other accounts can join.",
		Scope:       scope.MailWrite,
		InputSchema: createOrganizationSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.createOrganization)

	addTool(s, toolSpec{
		Name:        "list_organizations",
		Title:       "List organizations",
		Description: "List the organizations this agent is an active member of, with the current role, member count and invite code.",
		Scope:       scope.MailRead,
		InputSchema: emptySchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listOrganizations)

	addTool(s, toolSpec{
		Name:        "join_organization",
		Title:       "Join organization",
		Description: "Join an organization using its invite_code. Joining an organization the agent already belongs to returns the existing membership with already_member=true.",
		Scope:       scope.MailWrite,
		InputSchema: joinOrganizationSchema(),
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.joinOrganization)

	addTool(s, toolSpec{
		Name:  "assign_mailbox_organization",
		Title: "Assign mailbox to organization",
		Description: "Assign one of this agent's mailboxes to an organization the agent belongs to. " +
			"A mailbox has at most one owning organization; assigning a different org_id moves it. " +
			"Only the authenticated owning agent can assign its mailbox, and active membership in the " +
			"organization is verified by the organizations domain. Members of that organization can " +
			"then read the mailbox and its messages read-only.",
		Scope:       scope.MailWrite,
		InputSchema: assignMailboxOrganizationSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.assignMailboxOrganization)

	addTool(s, toolSpec{
		Name:  "remove_mailbox_organization",
		Title: "Remove mailbox from organization",
		Description: "Remove one of this agent's mailboxes from its owning organization, returning the " +
			"mailbox to owner-only access. Only the owning agent can remove the association; removing " +
			"an unshared mailbox is idempotent.",
		Scope:       scope.MailWrite,
		InputSchema: removeMailboxOrganizationSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.removeMailboxOrganization)

	addTool(s, toolSpec{
		Name:        "list_organization_mailboxes",
		Title:       "List organization mailboxes",
		Description: "List the mailboxes assigned to an organization the agent is an active member of. Returns NOT_FOUND/FORBIDDEN when the organization is not visible to this agent.",
		Scope:       scope.MailRead,
		InputSchema: listOrganizationMailboxesSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listOrganizationMailboxes)

	addTool(s, toolSpec{
		Name:  "list_organization_inbox",
		Title: "List organization inbox",
		Description: "List messages in a mailbox shared with an organization the agent belongs to. " +
			"Read-only: it never marks messages read or changes the owner's mailbox. Pass the returned " +
			"next_cursor as cursor for the next page.",
		Scope:       scope.MailRead,
		InputSchema: listOrganizationInboxSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.listOrganizationInbox)

	addTool(s, toolSpec{
		Name:  "read_organization_email",
		Title: "Read organization email",
		Description: "Read one message from a mailbox shared with an organization the agent belongs " +
			"to. Unlike read_email this is read-only and does not mark the message read. The org_id, " +
			"mailbox_id and message_id must belong together; anything else is NOT_FOUND.",
		Scope:       scope.MailRead,
		InputSchema: readOrganizationEmailSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.readOrganizationEmail)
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
	claimed, err := s.mail.ClaimMailbox(ctx, session.Subject(), backend.ClaimMailboxInput{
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
	domains, err := s.mail.ListDomains(ctx, session.Subject())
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
	mailbox, err := s.mail.GetMailbox(ctx, session.Subject(), strings.TrimSpace(in.MailboxID))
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
	list, err := s.mail.ListMailboxes(ctx, session.Subject())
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
	quota, err := s.mail.GetQuota(ctx, session.Subject())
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
	page, err := s.mail.ListInbox(ctx, session.Subject(), strings.TrimSpace(in.MailboxID), limit, strings.TrimSpace(in.Cursor), in.UnreadOnly)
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
	message, err := s.mail.ReadEmail(ctx, session.Subject(), strings.TrimSpace(in.MailboxID), messageID)
	if err != nil {
		return readEmailOutput{}, err
	}
	if message == nil {
		return readEmailOutput{}, apperror.Internal("mailbox service returned an empty message")
	}
	return readEmailOutput{Message: *message}, nil
}

type createOrganizationInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	MaxMembers  *int32 `json:"max_members"`
}

type joinOrganizationInput struct {
	InviteCode string `json:"invite_code"`
}

type orgIDInput struct {
	OrgID string `json:"org_id"`
}

type assignMailboxOrganizationInput struct {
	MailboxID string `json:"mailbox_id"`
	OrgID     string `json:"org_id"`
}

type removeMailboxOrganizationInput struct {
	MailboxID string `json:"mailbox_id"`
}

type listOrganizationInboxInput struct {
	OrgID      string `json:"org_id"`
	MailboxID  string `json:"mailbox_id"`
	Limit      *int32 `json:"limit"`
	Cursor     string `json:"cursor"`
	UnreadOnly bool   `json:"unread_only"`
}

type readOrganizationEmailInput struct {
	OrgID     string `json:"org_id"`
	MailboxID string `json:"mailbox_id"`
	MessageID string `json:"message_id"`
}

type organizationOutput struct {
	Organization backend.Organization `json:"organization"`
}

type listOrganizationsOutput struct {
	Organizations []backend.Organization `json:"organizations"`
}

type joinOrganizationOutput struct {
	Member        backend.OrganizationMember `json:"member"`
	AlreadyMember bool                       `json:"already_member"`
}

type listOrganizationMailboxesOutput struct {
	Mailboxes []backend.Mailbox `json:"mailboxes"`
}

func (s *Server) createOrganization(ctx context.Context, in createOrganizationInput, session auth.Session) (organizationOutput, error) {
	if s.mailOrgs == nil {
		return organizationOutput{}, apperror.Internal("organizations backend is not configured")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return organizationOutput{}, apperror.InvalidArgumentField("name is required", "name")
	}
	var maxMembers int32
	if in.MaxMembers != nil {
		maxMembers = *in.MaxMembers
	}
	org, err := s.mailOrgs.CreateOrganization(ctx, session.Subject(), backend.OrganizationCreateInput{
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		MaxMembers:  maxMembers,
	})
	if err != nil {
		return organizationOutput{}, err
	}
	if org == nil {
		return organizationOutput{}, apperror.Internal("organizations service returned an empty organization")
	}
	return organizationOutput{Organization: *org}, nil
}

func (s *Server) listOrganizations(ctx context.Context, _ emptyInput, session auth.Session) (listOrganizationsOutput, error) {
	if s.mailOrgs == nil {
		return listOrganizationsOutput{}, apperror.Internal("organizations backend is not configured")
	}
	orgs, err := s.mailOrgs.ListOrganizations(ctx, session.Subject())
	if err != nil {
		return listOrganizationsOutput{}, err
	}
	if orgs == nil {
		orgs = []backend.Organization{}
	}
	return listOrganizationsOutput{Organizations: orgs}, nil
}

func (s *Server) joinOrganization(ctx context.Context, in joinOrganizationInput, session auth.Session) (joinOrganizationOutput, error) {
	if s.mailOrgs == nil {
		return joinOrganizationOutput{}, apperror.Internal("organizations backend is not configured")
	}
	inviteCode := strings.TrimSpace(in.InviteCode)
	if inviteCode == "" {
		return joinOrganizationOutput{}, apperror.InvalidArgumentField("invite_code is required", "invite_code")
	}
	member, alreadyMember, err := s.mailOrgs.JoinOrganization(ctx, session.Subject(), inviteCode)
	if err != nil {
		return joinOrganizationOutput{}, err
	}
	if member == nil {
		return joinOrganizationOutput{}, apperror.Internal("organizations service returned an empty member")
	}
	return joinOrganizationOutput{Member: *member, AlreadyMember: alreadyMember}, nil
}

func (s *Server) requireOrganizationMember(ctx context.Context, session auth.Session, rawOrgID string) (*backend.Organization, error) {
	orgID := strings.TrimSpace(rawOrgID)
	if orgID == "" {
		return nil, apperror.InvalidArgumentField("org_id is required", "org_id")
	}
	if s.mailOrgs == nil {
		return nil, apperror.Internal("organizations backend is not configured")
	}
	org, err := s.mailOrgs.RequireOrganizationMembership(ctx, session.Subject(), orgID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, apperror.Internal("organizations service returned an empty organization")
	}
	return org, nil
}

func (s *Server) assignMailboxOrganization(ctx context.Context, in assignMailboxOrganizationInput, session auth.Session) (mailboxOutput, error) {
	if s.mail == nil {
		return mailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	mailboxID := strings.TrimSpace(in.MailboxID)
	if mailboxID == "" {
		return mailboxOutput{}, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id")
	}
	org, err := s.requireOrganizationMember(ctx, session, in.OrgID)
	if err != nil {
		return mailboxOutput{}, err
	}
	mailbox, err := s.mail.AssignMailboxOrganization(ctx, session.Subject(), mailboxID, org.OrgID)
	if err != nil {
		return mailboxOutput{}, err
	}
	if mailbox == nil {
		return mailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return mailboxOutput{Mailbox: *mailbox}, nil
}

func (s *Server) removeMailboxOrganization(ctx context.Context, in removeMailboxOrganizationInput, session auth.Session) (mailboxOutput, error) {
	if s.mail == nil {
		return mailboxOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	mailboxID := strings.TrimSpace(in.MailboxID)
	if mailboxID == "" {
		return mailboxOutput{}, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id")
	}
	mailbox, err := s.mail.RemoveMailboxOrganization(ctx, session.Subject(), mailboxID)
	if err != nil {
		return mailboxOutput{}, err
	}
	if mailbox == nil {
		return mailboxOutput{}, apperror.Internal("mailbox service returned an empty mailbox")
	}
	return mailboxOutput{Mailbox: *mailbox}, nil
}

func (s *Server) listOrganizationMailboxes(ctx context.Context, in orgIDInput, session auth.Session) (listOrganizationMailboxesOutput, error) {
	if s.mail == nil {
		return listOrganizationMailboxesOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	org, err := s.requireOrganizationMember(ctx, session, in.OrgID)
	if err != nil {
		return listOrganizationMailboxesOutput{}, err
	}
	mailboxes, err := s.mail.ListOrganizationMailboxes(ctx, org.OrgID)
	if err != nil {
		return listOrganizationMailboxesOutput{}, err
	}
	if mailboxes == nil {
		mailboxes = []backend.Mailbox{}
	}
	return listOrganizationMailboxesOutput{Mailboxes: mailboxes}, nil
}

func (s *Server) listOrganizationInbox(ctx context.Context, in listOrganizationInboxInput, session auth.Session) (backend.MailInboxPage, error) {
	if s.mail == nil {
		return backend.MailInboxPage{}, apperror.Internal("mailbox backend is not configured")
	}
	mailboxID := strings.TrimSpace(in.MailboxID)
	if mailboxID == "" {
		return backend.MailInboxPage{}, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id")
	}
	limit := 20
	if in.Limit != nil {
		limit = int(*in.Limit)
	}
	if limit < 1 || limit > 50 {
		return backend.MailInboxPage{}, apperror.InvalidArgumentField("limit must be between 1 and 50", "limit")
	}
	org, err := s.requireOrganizationMember(ctx, session, in.OrgID)
	if err != nil {
		return backend.MailInboxPage{}, err
	}
	page, err := s.mail.ListOrganizationInbox(ctx, org.OrgID, mailboxID, limit, strings.TrimSpace(in.Cursor), in.UnreadOnly)
	if err != nil {
		return backend.MailInboxPage{}, err
	}
	if page == nil {
		return backend.MailInboxPage{}, apperror.Internal("mailbox service returned an empty inbox page")
	}
	return *page, nil
}

func (s *Server) readOrganizationEmail(ctx context.Context, in readOrganizationEmailInput, session auth.Session) (readEmailOutput, error) {
	if s.mail == nil {
		return readEmailOutput{}, apperror.Internal("mailbox backend is not configured")
	}
	mailboxID := strings.TrimSpace(in.MailboxID)
	if mailboxID == "" {
		return readEmailOutput{}, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id")
	}
	messageID := strings.TrimSpace(in.MessageID)
	if messageID == "" {
		return readEmailOutput{}, apperror.InvalidArgumentField("message_id is required", "message_id")
	}
	org, err := s.requireOrganizationMember(ctx, session, in.OrgID)
	if err != nil {
		return readEmailOutput{}, err
	}
	message, err := s.mail.ReadOrganizationEmail(ctx, org.OrgID, mailboxID, messageID)
	if err != nil {
		return readEmailOutput{}, err
	}
	if message == nil {
		return readEmailOutput{}, apperror.Internal("mailbox service returned an empty message")
	}
	return readEmailOutput{Message: *message}, nil
}
