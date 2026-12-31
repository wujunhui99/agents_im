package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

const testOrgID = "org_aaaaaaaaaaaaaaaaaaaaaa"

type fakeOrgBackend struct {
	mu sync.Mutex

	org     *backend.Organization
	orgs    []backend.Organization
	member  *backend.OrganizationMember
	already bool
	err     error

	lastAccountID   string
	lastOrgID       string
	lastInviteCode  string
	lastCreateInput backend.OrganizationCreateInput
	createCalls     int
	listCalls       int
	joinCalls       int
	membershipCalls int
}

func defaultOrg() backend.Organization {
	return backend.Organization{
		OrgID: testOrgID, Name: "Acme Org", Description: "Shared mailboxes", CurrentUserRole: "owner",
		MemberCount: 1, MaxMembers: 200, InviteCode: "INVITE123", Status: "active",
	}
}

func (f *fakeOrgBackend) CreateOrganization(_ context.Context, accountID string, in backend.OrganizationCreateInput) (*backend.Organization, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	f.lastAccountID, f.lastCreateInput = accountID, in
	if f.err != nil {
		return nil, f.err
	}
	if f.org != nil {
		org := *f.org
		return &org, nil
	}
	org := defaultOrg()
	org.Name = in.Name
	org.Description = in.Description
	return &org, nil
}

func (f *fakeOrgBackend) ListOrganizations(_ context.Context, accountID string) ([]backend.Organization, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	f.lastAccountID = accountID
	if f.err != nil {
		return nil, f.err
	}
	if f.orgs != nil {
		return append([]backend.Organization(nil), f.orgs...), nil
	}
	return []backend.Organization{defaultOrg()}, nil
}

func (f *fakeOrgBackend) JoinOrganization(_ context.Context, accountID, inviteCode string) (*backend.OrganizationMember, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.joinCalls++
	f.lastAccountID, f.lastInviteCode = accountID, inviteCode
	if f.err != nil {
		return nil, false, f.err
	}
	if f.member != nil {
		member := *f.member
		return &member, f.already, nil
	}
	return &backend.OrganizationMember{OrgID: testOrgID, AccountID: accountID, Role: "member", Status: "active"}, f.already, nil
}

func (f *fakeOrgBackend) RequireOrganizationMembership(_ context.Context, accountID, orgID string) (*backend.Organization, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.membershipCalls++
	f.lastAccountID, f.lastOrgID = accountID, orgID
	if f.err != nil {
		return nil, f.err
	}
	if f.org != nil {
		org := *f.org
		return &org, nil
	}
	org := defaultOrg()
	return &org, nil
}

func TestOrganizationToolContractAndScopes(t *testing.T) {
	env := newTestEnv(t)
	tools := env.listTools(t, "mcp:mail.read mcp:mail.write")

	create := findTool(t, tools, "create_organization")
	if create.Meta["agents_im/scope"] != "mcp:mail.write" || create.Annotations.ReadOnlyHint {
		t.Fatalf("create_organization = %+v", create)
	}
	if !requiredFields(t, create)["name"] {
		t.Fatal("create_organization.name must be required")
	}

	join := findTool(t, tools, "join_organization")
	if join.Meta["agents_im/scope"] != "mcp:mail.write" || join.Annotations.ReadOnlyHint {
		t.Fatalf("join_organization = %+v", join)
	}
	if !requiredFields(t, join)["invite_code"] {
		t.Fatal("join_organization.invite_code must be required")
	}

	for _, name := range []string{"list_organizations", "list_organization_mailboxes", "list_organization_inbox", "read_organization_email"} {
		tool := findTool(t, tools, name)
		if tool.Meta["agents_im/scope"] != "mcp:mail.read" || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s = %+v", name, tool)
		}
	}
	assign := findTool(t, tools, "assign_mailbox_organization")
	if assign.Meta["agents_im/scope"] != "mcp:mail.write" || !requiredFields(t, assign)["mailbox_id"] || !requiredFields(t, assign)["org_id"] {
		t.Fatalf("assign_mailbox_organization = %+v", assign)
	}
	remove := findTool(t, tools, "remove_mailbox_organization")
	if remove.Meta["agents_im/scope"] != "mcp:mail.write" || !requiredFields(t, remove)["mailbox_id"] {
		t.Fatalf("remove_mailbox_organization = %+v", remove)
	}
	listOrgMailboxes := findTool(t, tools, "list_organization_mailboxes")
	if !requiredFields(t, listOrgMailboxes)["org_id"] {
		t.Fatal("list_organization_mailboxes.org_id must be required")
	}
	orgInbox := findTool(t, tools, "list_organization_inbox")
	if !requiredFields(t, orgInbox)["org_id"] || !requiredFields(t, orgInbox)["mailbox_id"] {
		t.Fatal("list_organization_inbox must require org_id and mailbox_id")
	}
	if limit := property(t, orgInbox, "limit"); limit["type"] != "integer" || limit["default"] != float64(20) {
		t.Fatalf("list_organization_inbox.limit = %v", limit)
	}
	orgRead := findTool(t, tools, "read_organization_email")
	if !requiredFields(t, orgRead)["org_id"] || !requiredFields(t, orgRead)["mailbox_id"] || !requiredFields(t, orgRead)["message_id"] {
		t.Fatal("read_organization_email must require org_id, mailbox_id and message_id")
	}
}

func TestOrganizationToolsUseAuthenticatedAgent(t *testing.T) {
	env := newTestEnv(t)
	scopes := "mcp:mail.read mcp:mail.write"

	result := env.callTool(t, scopes, "create_organization", map[string]any{"name": "Acme Org", "description": "Shared mailboxes"})
	if result.IsError {
		t.Fatalf("create_organization failed: %s", result.text())
	}
	if env.orgs.lastAccountID != testAgentID || env.orgs.lastCreateInput.Name != "Acme Org" {
		t.Fatalf("create args = account:%q input:%+v", env.orgs.lastAccountID, env.orgs.lastCreateInput)
	}
	if org, _ := result.StructuredContent["organization"].(map[string]any); org["org_id"] != testOrgID {
		t.Fatalf("create output = %v", result.StructuredContent)
	}

	result = env.callTool(t, scopes, "list_organizations", map[string]any{})
	if result.IsError {
		t.Fatalf("list_organizations failed: %s", result.text())
	}
	if env.orgs.lastAccountID != testAgentID {
		t.Fatalf("list account = %q", env.orgs.lastAccountID)
	}
	if orgs, _ := result.StructuredContent["organizations"].([]any); len(orgs) != 1 {
		t.Fatalf("list output = %v", result.StructuredContent)
	}

	env.orgs.already = true
	result = env.callTool(t, scopes, "join_organization", map[string]any{"invite_code": "INVITE123"})
	if result.IsError {
		t.Fatalf("join_organization failed: %s", result.text())
	}
	if env.orgs.lastAccountID != testAgentID || env.orgs.lastInviteCode != "INVITE123" || result.StructuredContent["already_member"] != true {
		t.Fatalf("join output = %v args=%+v", result.StructuredContent, env.orgs)
	}

	mailboxID := "mbx_primary"
	env.mail.mailbox = &backend.Mailbox{ID: mailboxID, Address: "clink-test@agtim.io", Status: "active"}
	result = env.callTool(t, scopes, "assign_mailbox_organization", map[string]any{"mailbox_id": mailboxID, "org_id": "1"})
	if result.IsError {
		t.Fatalf("assign_mailbox_organization failed: %s", result.text())
	}
	if env.orgs.membershipCalls != 1 || env.orgs.lastAccountID != testAgentID || env.orgs.lastOrgID != "1" {
		t.Fatalf("membership call = %d account:%q org:%q", env.orgs.membershipCalls, env.orgs.lastAccountID, env.orgs.lastOrgID)
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != mailboxID || env.mail.lastOrgID != testOrgID {
		t.Fatalf("assign args = agent:%q mailbox:%q org:%q", env.mail.lastAgentID, env.mail.lastMailboxID, env.mail.lastOrgID)
	}
	if mailbox, _ := result.StructuredContent["mailbox"].(map[string]any); mailbox["org_id"] != testOrgID {
		t.Fatalf("assign output = %v", result.StructuredContent)
	}

	result = env.callTool(t, scopes, "remove_mailbox_organization", map[string]any{"mailbox_id": mailboxID})
	if result.IsError {
		t.Fatalf("remove_mailbox_organization failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMailboxID != mailboxID {
		t.Fatalf("remove args = agent:%q mailbox:%q", env.mail.lastAgentID, env.mail.lastMailboxID)
	}

	env.mail.orgMailboxes = []backend.Mailbox{{ID: mailboxID, Address: "clink-test@agtim.io", OrgID: testOrgID, Status: "active"}}
	result = env.callTool(t, scopes, "list_organization_mailboxes", map[string]any{"org_id": "1"})
	if result.IsError {
		t.Fatalf("list_organization_mailboxes failed: %s", result.text())
	}
	if env.mail.lastOrgID != testOrgID {
		t.Fatalf("list org mailboxes org = %q", env.mail.lastOrgID)
	}
	if mailboxes, _ := result.StructuredContent["mailboxes"].([]any); len(mailboxes) != 1 {
		t.Fatalf("list org mailboxes output = %v", result.StructuredContent)
	}

	env.mail.orgPage = &backend.MailInboxPage{
		Messages:   []backend.MailSummary{{ID: "msg_1", From: "digest@example.com", To: []string{"clink-test@agtim.io"}, Subject: "Shared"}},
		NextCursor: "cursor_2",
	}
	result = env.callTool(t, scopes, "list_organization_inbox", map[string]any{
		"org_id": "1", "mailbox_id": mailboxID, "limit": 10, "cursor": "cursor_1", "unread_only": true,
	})
	if result.IsError {
		t.Fatalf("list_organization_inbox failed: %s", result.text())
	}
	if env.mail.lastOrgID != testOrgID || env.mail.lastMailboxID != mailboxID || env.mail.lastLimit != 10 || env.mail.lastCursor != "cursor_1" || !env.mail.lastUnread {
		t.Fatalf("org inbox args = org:%q mailbox:%q limit:%d cursor:%q unread:%v", env.mail.lastOrgID, env.mail.lastMailboxID, env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}
	if result.StructuredContent["next_cursor"] != "cursor_2" {
		t.Fatalf("org inbox output = %v", result.StructuredContent)
	}

	env.mail.orgMessage = &backend.MailMessage{ID: "msg_1", From: "digest@example.com", To: []string{"clink-test@agtim.io"}, Subject: "Shared", TextBody: "body", CC: []string{}, Attachments: []backend.MailAttachment{}}
	result = env.callTool(t, scopes, "read_organization_email", map[string]any{"org_id": "1", "mailbox_id": mailboxID, "message_id": "msg_1"})
	if result.IsError {
		t.Fatalf("read_organization_email failed: %s", result.text())
	}
	if env.mail.lastOrgID != testOrgID || env.mail.lastMailboxID != mailboxID || env.mail.lastMessageID != "msg_1" {
		t.Fatalf("org read args = org:%q mailbox:%q message:%q", env.mail.lastOrgID, env.mail.lastMailboxID, env.mail.lastMessageID)
	}
	if message, _ := result.StructuredContent["message"].(map[string]any); message["text_body"] != "body" {
		t.Fatalf("org read output = %v", result.StructuredContent)
	}
}

func TestOrganizationToolsRejectNonMembersAndValidate(t *testing.T) {
	env := newTestEnv(t)
	scopes := "mcp:mail.read mcp:mail.write"
	env.orgs.err = apperror.Forbidden("requester is not an organization member")

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"list_organization_mailboxes", map[string]any{"org_id": testOrgID}},
		{"list_organization_inbox", map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1"}},
		{"read_organization_email", map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1", "message_id": "msg_1"}},
		{"assign_mailbox_organization", map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1"}},
	} {
		result := env.callTool(t, scopes, tc.name, tc.args)
		assertToolError(t, result, "FORBIDDEN", "")
	}
	if env.mail.lastOrgID != "" || env.mail.lastMailboxID != "" {
		t.Fatalf("non-member reached mail backend: org=%q mailbox=%q", env.mail.lastOrgID, env.mail.lastMailboxID)
	}

	env.orgs.err = nil
	result := env.callTool(t, scopes, "create_organization", map[string]any{"name": "  "})
	assertToolError(t, result, "INVALID_ARGUMENT", "name")
	result = env.callTool(t, scopes, "join_organization", map[string]any{"invite_code": "  "})
	assertToolError(t, result, "INVALID_ARGUMENT", "invite_code")
	result = env.callTool(t, scopes, "list_organization_mailboxes", map[string]any{"org_id": " "})
	assertToolError(t, result, "INVALID_ARGUMENT", "org_id")
	result = env.callTool(t, scopes, "assign_mailbox_organization", map[string]any{"mailbox_id": " ", "org_id": testOrgID})
	assertToolError(t, result, "INVALID_ARGUMENT", "mailbox_id")
	result = env.callTool(t, scopes, "list_organization_inbox", map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1", "limit": 0})
	assertToolError(t, result, "INVALID_ARGUMENT", "limit")
	result = env.callTool(t, scopes, "read_organization_email", map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1", "message_id": " "})
	assertToolError(t, result, "INVALID_ARGUMENT", "message_id")

	readOnly := env.accessToken(t, "mcp:mail.read")
	for _, name := range []string{"create_organization", "join_organization", "assign_mailbox_organization", "remove_mailbox_organization"} {
		rec, response := env.mcpCall(t, readOnly, "tools/call", map[string]any{
			"name": name, "arguments": map[string]any{"name": "x", "invite_code": "x", "mailbox_id": "mbx_1", "org_id": testOrgID},
		})
		if rec.Code != http.StatusForbidden || response.Error == nil || !strings.Contains(response.Error.Message, "insufficient_scope") {
			t.Fatalf("%s with read scope = %d %s", name, rec.Code, rec.Body.String())
		}
	}
	writeOnly := env.accessToken(t, "mcp:mail.write")
	for _, name := range []string{"list_organizations", "list_organization_mailboxes", "list_organization_inbox", "read_organization_email"} {
		rec, _ := env.mcpCall(t, writeOnly, "tools/call", map[string]any{
			"name": name, "arguments": map[string]any{"org_id": testOrgID, "mailbox_id": "mbx_1", "message_id": "msg_1"},
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s with write-only scope = %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestMailRESTOrganizationFlowAndScopes(t *testing.T) {
	env := newTestEnv(t)
	readToken := env.accessToken(t, "mcp:mail.read")
	writeToken := env.accessToken(t, "mcp:mail.write")
	allToken := env.accessToken(t, "mcp:mail.read mcp:mail.write")

	// Scope enforcement for the new REST routes.
	rec := env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations", writeToken, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET organizations with write-only = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/organizations", readToken, `{"name":"Acme"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST organizations with read-only = %d %s", rec.Code, rec.Body.String())
	}

	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/organizations", allToken, `{"name":"Acme Org","description":"Shared"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create organization = %d %s", rec.Code, rec.Body.String())
	}
	if env.orgs.lastAccountID != testAgentID || env.orgs.lastCreateInput.Name != "Acme Org" {
		t.Fatalf("REST create args = account:%q input:%+v", env.orgs.lastAccountID, env.orgs.lastCreateInput)
	}
	var created struct {
		Organization map[string]any `json:"organization"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Organization["org_id"] != testOrgID {
		t.Fatalf("REST create response = %s, %v", rec.Body.String(), err)
	}

	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations", readToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list organizations = %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Organizations []map[string]any `json:"organizations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Organizations) != 1 {
		t.Fatalf("REST list organizations = %s, %v", rec.Body.String(), err)
	}

	rec = env.restCall(t, http.MethodPost, "/agent/mailbox/v1/organizations/join", writeToken, `{"invite_code":"INVITE123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("join organization = %d %s", rec.Code, rec.Body.String())
	}
	if env.orgs.lastInviteCode != "INVITE123" {
		t.Fatalf("REST join invite = %q", env.orgs.lastInviteCode)
	}

	rec = env.restCall(t, http.MethodPut, "/agent/mailbox/v1/mailboxes/mbx_1/organization", writeToken, `{"org_id":"1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("assign organization = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastOrgID != testOrgID || env.mail.lastMailboxID != "mbx_1" || env.mail.lastAgentID != testAgentID {
		t.Fatalf("REST assign args = org:%q mailbox:%q agent:%q", env.mail.lastOrgID, env.mail.lastMailboxID, env.mail.lastAgentID)
	}

	rec = env.restCall(t, http.MethodDelete, "/agent/mailbox/v1/mailboxes/mbx_1/organization", writeToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("remove organization = %d %s", rec.Code, rec.Body.String())
	}

	env.mail.orgMailboxes = []backend.Mailbox{{ID: "mbx_1", Address: "clink-test@agtim.io", OrgID: testOrgID, Status: "active"}}
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations/"+testOrgID+"/mailboxes", readToken, "")
	if rec.Code != http.StatusOK || env.mail.lastOrgID != testOrgID {
		t.Fatalf("REST org mailboxes = %d %s org=%q", rec.Code, rec.Body.String(), env.mail.lastOrgID)
	}

	env.mail.orgPage = &backend.MailInboxPage{
		Messages:   []backend.MailSummary{{ID: "msg_1", From: "digest@example.com", To: []string{"clink-test@agtim.io"}, Subject: "Shared"}},
		NextCursor: "cursor_2",
	}
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations/"+testOrgID+"/mailboxes/mbx_1/messages?limit=10&cursor=cursor_1&unread_only=true", readToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("REST org inbox = %d %s", rec.Code, rec.Body.String())
	}
	if env.mail.lastLimit != 10 || env.mail.lastCursor != "cursor_1" || !env.mail.lastUnread {
		t.Fatalf("REST org inbox args = limit:%d cursor:%q unread:%v", env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}
	var page struct {
		Messages   []map[string]any `json:"messages"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Messages) != 1 || page.NextCursor != "cursor_2" {
		t.Fatalf("REST org inbox response = %s, %v", rec.Body.String(), err)
	}

	env.mail.orgMessage = &backend.MailMessage{ID: "msg_1", From: "digest@example.com", To: []string{"clink-test@agtim.io"}, Subject: "Shared", TextBody: "body", CC: []string{}, Attachments: []backend.MailAttachment{}}
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations/"+testOrgID+"/mailboxes/mbx_1/messages/msg_1", readToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("REST org read = %d %s", rec.Code, rec.Body.String())
	}
	var message struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &message); err != nil || message.Message["text_body"] != "body" {
		t.Fatalf("REST org read response = %s, %v", rec.Body.String(), err)
	}

	// Non-member organization access stays 403 and never reaches the mailbox backend.
	env.orgs.err = apperror.Forbidden("requester is not an organization member")
	rec = env.restCall(t, http.MethodGet, "/agent/mailbox/v1/organizations/"+testOrgID+"/mailboxes", readToken, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("REST non-member org mailboxes = %d %s", rec.Code, rec.Body.String())
	}
	if body := decodeRESTError(t, rec); body.Error.Code != "FORBIDDEN" {
		t.Fatalf("REST non-member error = %+v", body)
	}

	if len(env.audit.records) != 0 {
		t.Fatalf("REST calls must not write mcp_tool_calls, got %d rows", len(env.audit.records))
	}
}
