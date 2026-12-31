package gateway_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

func defaultMailQuota() backend.MailQuota {
	return backend.MailQuota{
		BaseQuantity:      2,
		PurchasedQuantity: 0,
		UsedQuantity:      1,
		AvailableQuantity: 1,
		ClaimCapacity:     2,
		ServiceCapacity:   2,
		OverQuota:         0,
		Grants:            []backend.MailGrant{},
	}
}

func defaultPrimaryMailbox() backend.Mailbox {
	return backend.Mailbox{
		ID:        "mbx_primary",
		Address:   "clink-test@agtim.io",
		Prefix:    "clink-test",
		Domain:    "agtim.io",
		IsPrimary: true,
		Status:    "active",
		CreatedAt: "2026-12-28T19:00:00Z",
	}
}

type fakeMailBackend struct {
	mu sync.Mutex

	mailbox      *backend.Mailbox
	mailboxes    []backend.Mailbox
	quota        *backend.MailQuota
	page         *backend.MailInboxPage
	message      *backend.MailMessage
	claimResult  *backend.ClaimMailboxResult
	domains      *backend.MailDomains
	orgMailboxes []backend.Mailbox
	orgPage      *backend.MailInboxPage
	orgMessage   *backend.MailMessage

	claimErr         error
	domainsErr       error
	getErr           error
	listMailboxesErr error
	quotaErr         error
	listErr          error
	readErr          error

	lastAgentID   string
	lastPrefix    string
	lastDomain    string
	lastMailboxID string
	lastLimit     int
	lastCursor    string
	lastUnread    bool
	lastMessageID string
	lastOrgID     string
}

func (f *fakeMailBackend) quotaLocked() backend.MailQuota {
	if f.quota != nil {
		quota := *f.quota
		if quota.Grants == nil {
			quota.Grants = []backend.MailGrant{}
		}
		return quota
	}
	return defaultMailQuota()
}

func (f *fakeMailBackend) ClaimMailbox(_ context.Context, agentID string, in backend.ClaimMailboxInput) (*backend.ClaimMailboxResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastPrefix, f.lastDomain = agentID, in.Prefix, in.Domain
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	if f.claimResult != nil {
		result := *f.claimResult
		return &result, nil
	}
	mailbox := defaultPrimaryMailbox()
	if f.mailbox != nil {
		mailbox = *f.mailbox
	} else {
		domain := "agtim.io"
		if in.Domain != "" {
			domain = in.Domain
		}
		mailbox.Prefix = in.Prefix
		mailbox.Domain = domain
		mailbox.Address = in.Prefix + "@" + domain
	}
	return &backend.ClaimMailboxResult{Mailbox: mailbox, Quota: f.quotaLocked()}, nil
}

func (f *fakeMailBackend) ListDomains(_ context.Context, agentID string) (*backend.MailDomains, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID = agentID
	if f.domainsErr != nil {
		return nil, f.domainsErr
	}
	if f.domains != nil {
		result := *f.domains
		return &result, nil
	}
	return &backend.MailDomains{
		Domains:       []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz"},
		DefaultDomain: "agtim.io",
	}, nil
}

func (f *fakeMailBackend) GetMailbox(_ context.Context, agentID, mailboxID string) (*backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMailboxID = agentID, mailboxID
	if f.getErr != nil {
		return nil, f.getErr
	}
	if mailboxID != "" {
		for i := range f.mailboxes {
			if f.mailboxes[i].ID == mailboxID {
				mailbox := f.mailboxes[i]
				return &mailbox, nil
			}
		}
		return nil, apperror.NotFound("mailbox not found").WithField("mailbox_id")
	}
	if f.mailbox != nil {
		mailbox := *f.mailbox
		return &mailbox, nil
	}
	mailbox := defaultPrimaryMailbox()
	return &mailbox, nil
}

func (f *fakeMailBackend) ListMailboxes(_ context.Context, agentID string) (*backend.MailboxList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID = agentID
	if f.listMailboxesErr != nil {
		return nil, f.listMailboxesErr
	}
	mailboxes := append([]backend.Mailbox(nil), f.mailboxes...)
	if mailboxes == nil {
		mailbox := defaultPrimaryMailbox()
		if f.mailbox != nil {
			mailbox = *f.mailbox
		}
		mailboxes = []backend.Mailbox{mailbox}
	}
	return &backend.MailboxList{Mailboxes: mailboxes, Quota: f.quotaLocked()}, nil
}

func (f *fakeMailBackend) GetQuota(_ context.Context, agentID string) (*backend.MailQuota, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID = agentID
	if f.quotaErr != nil {
		return nil, f.quotaErr
	}
	quota := f.quotaLocked()
	return &quota, nil
}

func (f *fakeMailBackend) ListInbox(_ context.Context, agentID, mailboxID string, limit int, cursor string, unreadOnly bool) (*backend.MailInboxPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMailboxID = agentID, mailboxID
	f.lastLimit, f.lastCursor, f.lastUnread = limit, cursor, unreadOnly
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.page != nil {
		page := *f.page
		return &page, nil
	}
	return &backend.MailInboxPage{Messages: []backend.MailSummary{}, NextCursor: ""}, nil
}

func (f *fakeMailBackend) ReadEmail(_ context.Context, agentID, mailboxID, messageID string) (*backend.MailMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMailboxID, f.lastMessageID = agentID, mailboxID, messageID
	if f.readErr != nil {
		return nil, f.readErr
	}
	if f.message != nil {
		message := *f.message
		return &message, nil
	}
	return &backend.MailMessage{ID: messageID, Subject: "Clink OTP", IsRead: true, To: []string{}, CC: []string{}, Attachments: []backend.MailAttachment{}}, nil
}

func (f *fakeMailBackend) AssignMailboxOrganization(_ context.Context, agentID, mailboxID, orgID string) (*backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMailboxID, f.lastOrgID = agentID, mailboxID, orgID
	if f.getErr != nil {
		return nil, f.getErr
	}
	mailbox := defaultPrimaryMailbox()
	if f.mailbox != nil {
		mailbox = *f.mailbox
	}
	mailbox.OrgID = orgID
	return &mailbox, nil
}

func (f *fakeMailBackend) RemoveMailboxOrganization(_ context.Context, agentID, mailboxID string) (*backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMailboxID = agentID, mailboxID
	if f.getErr != nil {
		return nil, f.getErr
	}
	mailbox := defaultPrimaryMailbox()
	if f.mailbox != nil {
		mailbox = *f.mailbox
	}
	mailbox.OrgID = ""
	return &mailbox, nil
}

func (f *fakeMailBackend) ListOrganizationMailboxes(_ context.Context, orgID string) ([]backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastOrgID = orgID
	if f.listMailboxesErr != nil {
		return nil, f.listMailboxesErr
	}
	if f.orgMailboxes == nil {
		return []backend.Mailbox{}, nil
	}
	return append([]backend.Mailbox(nil), f.orgMailboxes...), nil
}

func (f *fakeMailBackend) ListOrganizationInbox(_ context.Context, orgID, mailboxID string, limit int, cursor string, unreadOnly bool) (*backend.MailInboxPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastOrgID, f.lastMailboxID = orgID, mailboxID
	f.lastLimit, f.lastCursor, f.lastUnread = limit, cursor, unreadOnly
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.orgPage != nil {
		page := *f.orgPage
		return &page, nil
	}
	return &backend.MailInboxPage{Messages: []backend.MailSummary{}, NextCursor: ""}, nil
}

func (f *fakeMailBackend) ReadOrganizationEmail(_ context.Context, orgID, mailboxID, messageID string) (*backend.MailMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastOrgID, f.lastMailboxID, f.lastMessageID = orgID, mailboxID, messageID
	if f.readErr != nil {
		return nil, f.readErr
	}
	if f.orgMessage != nil {
		message := *f.orgMessage
		return &message, nil
	}
	return &backend.MailMessage{ID: messageID, From: "noreply@clink.ai", To: []string{}, CC: []string{}, Attachments: []backend.MailAttachment{}}, nil
}

func TestMailToolContract(t *testing.T) {
	env := newTestEnv(t)
	tools := env.listTools(t, "mcp:mail.read mcp:mail.write")

	claim := findTool(t, tools, "claim_mailbox")
	if claim.Meta["agents_im/scope"] != "mcp:mail.write" {
		t.Fatalf("claim scope = %v", claim.Meta["agents_im/scope"])
	}
	if claim.Annotations.ReadOnlyHint || !claim.Annotations.IdempotentHint {
		t.Fatalf("claim annotations = %+v", claim.Annotations)
	}
	claimRequired := requiredFields(t, claim)
	if !claimRequired["prefix"] {
		t.Fatal("claim_mailbox.prefix must be required")
	}
	if claimRequired["domain"] {
		t.Fatal("claim_mailbox.domain must be optional")
	}
	if property(t, claim, "domain")["type"] != "string" {
		t.Fatalf("claim_mailbox.domain = %v", property(t, claim, "domain"))
	}
	if strings.Contains(claim.Description, "@agtim.xyz") || strings.Contains(strings.ToLower(claim.Description), "exactly one mailbox") {
		t.Fatalf("claim_mailbox description must not hardcode the old single-mailbox domain: %q", claim.Description)
	}
	if !strings.Contains(claim.Description, "list_mailbox_domains") {
		t.Fatalf("claim_mailbox description must point at list_mailbox_domains: %q", claim.Description)
	}

	domainsTool := findTool(t, tools, "list_mailbox_domains")
	if domainsTool.Meta["agents_im/scope"] != "mcp:mail.read" || !domainsTool.Annotations.ReadOnlyHint ||
		!domainsTool.Annotations.IdempotentHint {
		t.Fatalf("list_mailbox_domains = %+v", domainsTool)
	}
	if len(requiredFields(t, domainsTool)) != 0 {
		t.Fatalf("list_mailbox_domains required = %v", requiredFields(t, domainsTool))
	}
	if props, _ := domainsTool.InputSchema["properties"].(map[string]any); len(props) != 0 {
		t.Fatalf("list_mailbox_domains must take no arguments, got %v", props)
	}

	get := findTool(t, tools, "get_mailbox")
	if get.Meta["agents_im/scope"] != "mcp:mail.read" || !get.Annotations.ReadOnlyHint {
		t.Fatalf("get_mailbox = %+v", get)
	}
	if len(requiredFields(t, get)) != 0 {
		t.Fatalf("get_mailbox required = %v", requiredFields(t, get))
	}
	if property(t, get, "mailbox_id")["type"] != "string" {
		t.Fatalf("get_mailbox.mailbox_id = %v", property(t, get, "mailbox_id"))
	}

	for _, name := range []string{"list_mailboxes", "get_mailbox_quota"} {
		tool := findTool(t, tools, name)
		if tool.Meta["agents_im/scope"] != "mcp:mail.read" {
			t.Fatalf("%s scope = %v", name, tool.Meta["agents_im/scope"])
		}
		if !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Fatalf("%s annotations = %+v", name, tool.Annotations)
		}
		if len(requiredFields(t, tool)) != 0 {
			t.Fatalf("%s required = %v", name, requiredFields(t, tool))
		}
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		if len(properties) != 0 {
			t.Fatalf("%s must take no arguments, got %v", name, properties)
		}
	}

	list := findTool(t, tools, "list_inbox")
	if list.Meta["agents_im/scope"] != "mcp:mail.read" || !list.Annotations.ReadOnlyHint {
		t.Fatalf("list_inbox = %+v", list)
	}
	limit := property(t, list, "limit")
	if limit["type"] != "integer" || limit["default"] != float64(20) {
		t.Fatalf("list_inbox.limit = %v", limit)
	}
	unread := property(t, list, "unread_only")
	if unread["type"] != "boolean" {
		t.Fatalf("list_inbox.unread_only = %v", unread)
	}
	if property(t, list, "mailbox_id")["type"] != "string" || requiredFields(t, list)["mailbox_id"] {
		t.Fatalf("list_inbox.mailbox_id must be an optional string")
	}

	read := findTool(t, tools, "read_email")
	if read.Meta["agents_im/scope"] != "mcp:mail.read" || read.Annotations.ReadOnlyHint || !read.Annotations.IdempotentHint {
		t.Fatalf("read_email = %+v", read)
	}
	if read.Annotations.DestructiveHint == nil || !*read.Annotations.DestructiveHint {
		t.Fatalf("read_email destructiveHint = %v, want true (it marks the message read)", read.Annotations.DestructiveHint)
	}
	if !requiredFields(t, read)["message_id"] {
		t.Fatal("read_email.message_id must be required")
	}
	if property(t, read, "mailbox_id")["type"] != "string" || requiredFields(t, read)["mailbox_id"] {
		t.Fatalf("read_email.mailbox_id must be an optional string")
	}

	// Agent identity is always the OAuth session subject; no mail tool may take
	// an agent_id argument.
	for _, tool := range tools.Tools {
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		if _, ok := properties["agent_id"]; ok {
			t.Fatalf("tool %s must not accept agent_id", tool.Name)
		}
	}
}

func TestMailToolsUseAuthenticatedAgent(t *testing.T) {
	env := newTestEnv(t)
	primary := defaultPrimaryMailbox()
	secondary := backend.Mailbox{
		ID: "mbx_secondary", Address: "clink-ops@agtim.io", Prefix: "clink-ops", Domain: "agtim.io",
		IsPrimary: false, Status: "active", CreatedAt: "2026-12-29T10:00:00Z",
	}
	env.mail.mailbox = &primary
	env.mail.mailboxes = []backend.Mailbox{primary, secondary}
	env.mail.quota = &backend.MailQuota{
		BaseQuantity: 2, PurchasedQuantity: 20, UsedQuantity: 2, AvailableQuantity: 20,
		ClaimCapacity: 2, ServiceCapacity: 22, OverQuota: 0,
		Grants: []backend.MailGrant{{GrantID: "grant_1", Quantity: 20, StartsAt: "2026-12-29T00:00:00Z", ExpiresAt: "2027-01-29T00:00:00Z", Status: "active"}},
	}
	env.mail.page = &backend.MailInboxPage{
		Messages:   []backend.MailSummary{{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.io"}, Subject: "Clink OTP", Snippet: "code", ReceivedAt: "2026-12-28T19:01:00Z"}},
		NextCursor: "c2VxOjE=",
	}
	env.mail.message = &backend.MailMessage{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.io"}, Subject: "Clink OTP", TextBody: "code 123456", IsRead: true, CC: []string{}, Attachments: []backend.MailAttachment{}}

	result := env.callTool(t, "mcp:mail.read mcp:mail.write", "claim_mailbox", map[string]any{"prefix": "clink-test"})
	if result.IsError {
		t.Fatalf("claim_mailbox failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastPrefix != "clink-test" || env.mail.lastDomain != "" {
		t.Fatalf("claim backend call = agent:%q prefix:%q domain:%q", env.mail.lastAgentID, env.mail.lastPrefix, env.mail.lastDomain)
	}
	mailbox, _ := result.StructuredContent["mailbox"].(map[string]any)
	if mailbox["address"] != "clink-test@agtim.io" || mailbox["id"] != "mbx_primary" || mailbox["is_primary"] != true {
		t.Fatalf("claim output mailbox = %v", result.StructuredContent)
	}
	quota, _ := result.StructuredContent["quota"].(map[string]any)
	if quota["available_quantity"] != float64(20) {
		t.Fatalf("claim output quota = %v", result.StructuredContent)
	}
	grants, _ := quota["grants"].([]any)
	if len(grants) != 1 {
		t.Fatalf("claim output grants = %v", quota["grants"])
	}

	result = env.callTool(t, "mcp:mail.read mcp:mail.write", "claim_mailbox", map[string]any{"prefix": "clink-test", "domain": "agtim.io"})
	if result.IsError {
		t.Fatalf("claim_mailbox with domain failed: %s", result.text())
	}
	if env.mail.lastDomain != "agtim.io" {
		t.Fatalf("claim domain = %q", env.mail.lastDomain)
	}

	env.mail.domains = &backend.MailDomains{
		Domains:       []string{"agtim.io", "agenticim.xyz", "agtrsi.xyz"},
		DefaultDomain: "agtim.io",
	}
	result = env.callTool(t, "mcp:mail.read", "list_mailbox_domains", map[string]any{})
	if result.IsError {
		t.Fatalf("list_mailbox_domains failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatalf("list_mailbox_domains agent = %q", env.mail.lastAgentID)
	}
	domains, _ := result.StructuredContent["domains"].([]any)
	if len(domains) != 3 || domains[0] != "agtim.io" || domains[1] != "agenticim.xyz" || domains[2] != "agtrsi.xyz" ||
		result.StructuredContent["default_domain"] != "agtim.io" {
		t.Fatalf("list_mailbox_domains output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "get_mailbox", map[string]any{})
	if result.IsError {
		t.Fatalf("get_mailbox failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != "" {
		t.Fatalf("get_mailbox default call = agent:%q mailbox:%q", env.mail.lastAgentID, env.mail.lastMailboxID)
	}
	if mailbox, _ := result.StructuredContent["mailbox"].(map[string]any); mailbox["address"] != "clink-test@agtim.io" {
		t.Fatalf("get_mailbox output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "get_mailbox", map[string]any{"mailbox_id": "mbx_secondary"})
	if result.IsError {
		t.Fatalf("get_mailbox with id failed: %s", result.text())
	}
	if env.mail.lastMailboxID != "mbx_secondary" {
		t.Fatalf("get_mailbox mailbox_id = %q", env.mail.lastMailboxID)
	}
	if mailbox, _ := result.StructuredContent["mailbox"].(map[string]any); mailbox["address"] != "clink-ops@agtim.io" {
		t.Fatalf("get_mailbox secondary output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "list_mailboxes", map[string]any{})
	if result.IsError {
		t.Fatalf("list_mailboxes failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatalf("list_mailboxes agent = %q", env.mail.lastAgentID)
	}
	mailboxes, _ := result.StructuredContent["mailboxes"].([]any)
	if len(mailboxes) != 2 {
		t.Fatalf("list_mailboxes output = %v", result.StructuredContent)
	}
	if quota, _ := result.StructuredContent["quota"].(map[string]any); quota["service_capacity"] != float64(22) {
		t.Fatalf("list_mailboxes quota = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "get_mailbox_quota", map[string]any{})
	if result.IsError {
		t.Fatalf("get_mailbox_quota failed: %s", result.text())
	}
	if quota, _ := result.StructuredContent["quota"].(map[string]any); quota["base_quantity"] != float64(2) || quota["used_quantity"] != float64(2) {
		t.Fatalf("get_mailbox_quota output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "list_inbox", map[string]any{"mailbox_id": "mbx_secondary", "limit": 10, "cursor": "c2VxOjI=", "unread_only": true})
	if result.IsError {
		t.Fatalf("list_inbox failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != "mbx_secondary" || env.mail.lastLimit != 10 || env.mail.lastCursor != "c2VxOjI=" || !env.mail.lastUnread {
		t.Fatalf("list backend call = agent:%q mailbox:%q limit:%d cursor:%q unread:%v", env.mail.lastAgentID, env.mail.lastMailboxID, env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}
	if page, _ := result.StructuredContent["next_cursor"]; page != "c2VxOjE=" {
		t.Fatalf("list_inbox output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "list_inbox", map[string]any{})
	if result.IsError {
		t.Fatalf("list_inbox without mailbox_id failed: %s", result.text())
	}
	if env.mail.lastMailboxID != "" {
		t.Fatalf("list_inbox default mailbox_id = %q, want primary", env.mail.lastMailboxID)
	}

	result = env.callTool(t, "mcp:mail.read", "read_email", map[string]any{"message_id": "msg_1", "mailbox_id": "mbx_secondary"})
	if result.IsError {
		t.Fatalf("read_email failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != "mbx_secondary" || env.mail.lastMessageID != "msg_1" {
		t.Fatalf("read backend call = agent:%q mailbox:%q message:%q", env.mail.lastAgentID, env.mail.lastMailboxID, env.mail.lastMessageID)
	}
	message, _ := result.StructuredContent["message"].(map[string]any)
	if message["text_body"] != "code 123456" {
		t.Fatalf("read output = %v", result.StructuredContent)
	}
}

func TestMailToolsRequireScopes(t *testing.T) {
	env := newTestEnv(t)
	readOnly := env.accessToken(t, "mcp:mail.read")
	rec, response := env.mcpCall(t, readOnly, "tools/call", map[string]any{
		"name":      "claim_mailbox",
		"arguments": map[string]any{"prefix": "clink-test"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("claim with read scope = %d %s", rec.Code, rec.Body.String())
	}
	if response.Error == nil || !strings.Contains(response.Error.Message, "insufficient_scope") {
		t.Fatalf("insufficient scope response = %s", rec.Body.String())
	}

	writeOnly := env.accessToken(t, "mcp:mail.write")
	for _, name := range []string{"list_inbox", "list_mailboxes", "get_mailbox_quota", "get_mailbox"} {
		rec, _ = env.mcpCall(t, writeOnly, "tools/call", map[string]any{
			"name":      name,
			"arguments": map[string]any{},
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s with write-only scope = %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestMailToolsValidationAndBackendErrors(t *testing.T) {
	env := newTestEnv(t)
	scopes := "mcp:mail.read mcp:mail.write"

	result := env.callTool(t, scopes, "claim_mailbox", map[string]any{"prefix": "  "})
	assertToolError(t, result, "INVALID_ARGUMENT", "prefix")

	result = env.callTool(t, scopes, "list_inbox", map[string]any{"limit": 0})
	assertToolError(t, result, "INVALID_ARGUMENT", "limit")

	result = env.callTool(t, scopes, "read_email", map[string]any{"message_id": "  "})
	assertToolError(t, result, "INVALID_ARGUMENT", "message_id")

	// Defaults must be applied and the unread flag must default to false.
	result = env.callTool(t, scopes, "list_inbox", map[string]any{})
	if result.IsError {
		t.Fatalf("list_inbox default failed: %s", result.text())
	}
	if env.mail.lastLimit != 20 || env.mail.lastUnread || env.mail.lastMailboxID != "" {
		t.Fatalf("list defaults = limit:%d unread:%v mailbox:%q", env.mail.lastLimit, env.mail.lastUnread, env.mail.lastMailboxID)
	}

	env.mail.claimErr = apperror.AlreadyExists("prefix already taken").WithField("prefix")
	result = env.callTool(t, scopes, "claim_mailbox", map[string]any{"prefix": "clink-test"})
	assertToolError(t, result, "ALREADY_EXISTS", "prefix")

	// Quota exhaustion is distinct from an address conflict and keeps the field.
	env.mail.claimErr = apperror.New(backend.CodeQuotaExceeded, "mailbox quota exceeded").WithField("prefix")
	result = env.callTool(t, scopes, "claim_mailbox", map[string]any{"prefix": "clink-test"})
	assertToolError(t, result, "QUOTA_EXCEEDED", "prefix")
	if !strings.Contains(result.text(), "quota") {
		t.Fatalf("quota error text = %q, want it to mention quota", result.text())
	}
	env.mail.claimErr = nil

	result = env.callTool(t, scopes, "get_mailbox", map[string]any{"mailbox_id": "mbx_missing"})
	assertToolError(t, result, "NOT_FOUND", "mailbox_id")

	env.mail.readErr = apperror.NotFound("message not found")
	result = env.callTool(t, scopes, "read_email", map[string]any{"message_id": "msg_missing"})
	assertToolError(t, result, "NOT_FOUND", "")

	env.mail.listMailboxesErr = apperror.ServiceUnavailable("mailbox service unavailable")
	result = env.callTool(t, scopes, "list_mailboxes", map[string]any{})
	assertToolError(t, result, "SERVICE_UNAVAILABLE", "")
}

func assertToolError(t *testing.T, result toolCallResult, code, field string) {
	t.Helper()
	if !result.IsError {
		t.Fatalf("expected tool error %s, got success: %v", code, result.StructuredContent)
	}
	errObj := result.errorField()
	if errObj["code"] != code {
		t.Fatalf("error code = %v, want %s (%s)", errObj["code"], code, result.text())
	}
	if field == "" {
		if _, ok := errObj["field"]; ok {
			t.Fatalf("unexpected error field in %v", errObj)
		}
	} else if errObj["field"] != field {
		t.Fatalf("error field = %v, want %s", errObj["field"], field)
	}
}
