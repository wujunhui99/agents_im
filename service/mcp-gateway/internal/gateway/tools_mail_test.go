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

type fakeMailBackend struct {
	mu sync.Mutex

	mailbox *backend.Mailbox
	page    *backend.MailInboxPage
	message *backend.MailMessage

	claimErr error
	getErr   error
	listErr  error
	readErr  error

	lastAgentID   string
	lastPrefix    string
	lastLimit     int
	lastCursor    string
	lastUnread    bool
	lastMessageID string
}

func (f *fakeMailBackend) ClaimMailbox(_ context.Context, agentID, prefix string) (*backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastPrefix = agentID, prefix
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	if f.mailbox != nil {
		copy := *f.mailbox
		return &copy, nil
	}
	return &backend.Mailbox{Address: prefix + "@agtim.xyz", Prefix: prefix, Domain: "agtim.xyz"}, nil
}

func (f *fakeMailBackend) GetMailbox(_ context.Context, agentID string) (*backend.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID = agentID
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.mailbox != nil {
		copy := *f.mailbox
		return &copy, nil
	}
	return &backend.Mailbox{Address: "clink-test@agtim.xyz", Prefix: "clink-test", Domain: "agtim.xyz"}, nil
}

func (f *fakeMailBackend) ListInbox(_ context.Context, agentID string, limit int, cursor string, unreadOnly bool) (*backend.MailInboxPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastLimit, f.lastCursor, f.lastUnread = agentID, limit, cursor, unreadOnly
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.page != nil {
		copy := *f.page
		return &copy, nil
	}
	return &backend.MailInboxPage{Messages: []backend.MailSummary{}, NextCursor: ""}, nil
}

func (f *fakeMailBackend) ReadEmail(_ context.Context, agentID, messageID string) (*backend.MailMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAgentID, f.lastMessageID = agentID, messageID
	if f.readErr != nil {
		return nil, f.readErr
	}
	if f.message != nil {
		copy := *f.message
		return &copy, nil
	}
	return &backend.MailMessage{ID: messageID, Subject: "Clink OTP", IsRead: true, To: []string{}, CC: []string{}, Attachments: []backend.MailAttachment{}}, nil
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
	if !requiredFields(t, claim)["prefix"] {
		t.Fatal("claim_mailbox.prefix must be required")
	}

	get := findTool(t, tools, "get_mailbox")
	if get.Meta["agents_im/scope"] != "mcp:mail.read" || !get.Annotations.ReadOnlyHint {
		t.Fatalf("get_mailbox = %+v", get)
	}
	if len(requiredFields(t, get)) != 0 {
		t.Fatalf("get_mailbox required = %v", requiredFields(t, get))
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

	read := findTool(t, tools, "read_email")
	if read.Meta["agents_im/scope"] != "mcp:mail.read" || read.Annotations.ReadOnlyHint {
		t.Fatalf("read_email = %+v", read)
	}
	if !requiredFields(t, read)["message_id"] {
		t.Fatal("read_email.message_id must be required")
	}
}

func TestMailToolsUseAuthenticatedAgent(t *testing.T) {
	env := newTestEnv(t)
	env.mail.mailbox = &backend.Mailbox{Address: "clink-test@agtim.xyz", Prefix: "clink-test", Domain: "agtim.xyz"}
	env.mail.page = &backend.MailInboxPage{
		Messages:   []backend.MailSummary{{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.xyz"}, Subject: "Clink OTP", Snippet: "code", ReceivedAt: "2026-12-28T19:01:00Z"}},
		NextCursor: "c2VxOjE=",
	}
	env.mail.message = &backend.MailMessage{ID: "msg_1", From: "noreply@clink.ai", To: []string{"clink-test@agtim.xyz"}, Subject: "Clink OTP", TextBody: "code 123456", IsRead: true, CC: []string{}, Attachments: []backend.MailAttachment{}}

	result := env.callTool(t, "mcp:mail.read mcp:mail.write", "claim_mailbox", map[string]any{"prefix": "clink-test"})
	if result.IsError {
		t.Fatalf("claim_mailbox failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastPrefix != "clink-test" {
		t.Fatalf("claim backend call = agent:%q prefix:%q", env.mail.lastAgentID, env.mail.lastPrefix)
	}
	mailbox, _ := result.StructuredContent["mailbox"].(map[string]any)
	if mailbox["address"] != "clink-test@agtim.xyz" {
		t.Fatalf("claim output = %v", result.StructuredContent)
	}

	result = env.callTool(t, "mcp:mail.read", "list_inbox", map[string]any{"limit": 10, "cursor": "c2VxOjI=", "unread_only": true})
	if result.IsError {
		t.Fatalf("list_inbox failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastLimit != 10 || env.mail.lastCursor != "c2VxOjI=" || !env.mail.lastUnread {
		t.Fatalf("list backend call = agent:%q limit:%d cursor:%q unread:%v", env.mail.lastAgentID, env.mail.lastLimit, env.mail.lastCursor, env.mail.lastUnread)
	}
	if env.mail.lastAgentID != testAgentID {
		t.Fatal("list_inbox must use the authenticated agent, not a request-supplied id")
	}

	result = env.callTool(t, "mcp:mail.read", "read_email", map[string]any{"message_id": "msg_1"})
	if result.IsError {
		t.Fatalf("read_email failed: %s", result.text())
	}
	if env.mail.lastAgentID != testAgentID || env.mail.lastMessageID != "msg_1" {
		t.Fatalf("read backend call = agent:%q message:%q", env.mail.lastAgentID, env.mail.lastMessageID)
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
	rec, _ = env.mcpCall(t, writeOnly, "tools/call", map[string]any{
		"name":      "list_inbox",
		"arguments": map[string]any{},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("list_inbox with write-only scope = %d %s", rec.Code, rec.Body.String())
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
	if env.mail.lastLimit != 20 || env.mail.lastUnread {
		t.Fatalf("list defaults = limit:%d unread:%v", env.mail.lastLimit, env.mail.lastUnread)
	}

	env.mail.claimErr = apperror.AlreadyExists("prefix already taken").WithField("prefix")
	result = env.callTool(t, scopes, "claim_mailbox", map[string]any{"prefix": "clink-test"})
	assertToolError(t, result, "ALREADY_EXISTS", "prefix")

	env.mail.readErr = apperror.NotFound("message not found")
	result = env.callTool(t, scopes, "read_email", map[string]any{"message_id": "msg_missing"})
	assertToolError(t, result, "NOT_FOUND", "")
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
