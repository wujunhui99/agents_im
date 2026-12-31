package gateway_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// These tests pin the MCP tool contract that a generic client (Codex, the
// QQ/Lark agents in the bug report) sees: schema, annotations, cache hints and
// structured errors.

type toolAnnotations struct {
	Title           string `json:"title"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	DestructiveHint *bool  `json:"destructiveHint"`
	OpenWorldHint   *bool  `json:"openWorldHint"`
}

type toolDef struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations"`
	Meta        map[string]any   `json:"_meta"`
}

type listToolsResult struct {
	TTLMs      int       `json:"ttlMs"`
	CacheScope string    `json:"cacheScope"`
	Tools      []toolDef `json:"tools"`
}

type toolCallResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	Meta              struct {
		TraceID string `json:"trace_id"`
	} `json:"_meta"`
}

func (r toolCallResult) text() string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}

func (r toolCallResult) errorField() map[string]any {
	raw, _ := r.StructuredContent["error"].(map[string]any)
	return raw
}

func backendState(t *testing.T, conversationID string, maxSeq, hasRead, unread int64) []backend.ConversationState {
	t.Helper()
	return []backend.ConversationState{{
		ConversationID: conversationID,
		MaxSeq:         maxSeq,
		HasReadSeq:     hasRead,
		UnreadCount:    unread,
	}}
}

func notFoundError() error { return apperror.NotFound("conversation_id not found") }

func (e *testEnv) listTools(t *testing.T, scopes string) listToolsResult {
	t.Helper()
	rec, response := e.mcpCall(t, e.accessToken(t, scopes), "tools/list", nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list = %d %s", rec.Code, rec.Body.String())
	}
	var result listToolsResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	return result
}

func (e *testEnv) callTool(t *testing.T, scopes, name string, arguments map[string]any) toolCallResult {
	t.Helper()
	rec, response := e.mcpCall(t, e.accessToken(t, scopes), "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("%s transport = %d %s", name, rec.Code, rec.Body.String())
	}
	var result toolCallResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode %s result: %v", name, err)
	}
	return result
}

func findTool(t *testing.T, result listToolsResult, name string) toolDef {
	t.Helper()
	for _, tool := range result.Tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found in tools/list", name)
	return toolDef{}
}

func requiredFields(t *testing.T, tool toolDef) map[string]bool {
	t.Helper()
	raw, ok := tool.InputSchema["required"].([]any)
	if !ok {
		return map[string]bool{}
	}
	out := make(map[string]bool, len(raw))
	for _, value := range raw {
		if name, ok := value.(string); ok {
			out[name] = true
		}
	}
	return out
}

func property(t *testing.T, tool toolDef, name string) map[string]any {
	t.Helper()
	properties, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("tool %s has no properties", tool.Name)
	}
	value, ok := properties[name].(map[string]any)
	if !ok {
		t.Fatalf("tool %s has no property %q", tool.Name, name)
	}
	return value
}

func assertStructuredError(t *testing.T, result toolCallResult, code, field, messagePart string) {
	t.Helper()
	if !result.IsError {
		t.Fatalf("expected a tool error, got %+v", result)
	}
	payload := result.errorField()
	if payload == nil {
		t.Fatalf("structuredContent.error is missing: %+v", result.StructuredContent)
	}
	if payload["code"] != code {
		t.Fatalf("error code = %v, want %s", payload["code"], code)
	}
	if field != "" && payload["field"] != field {
		t.Fatalf("error field = %v, want %s", payload["field"], field)
	}
	if got, _ := payload["message"].(string); !strings.Contains(got, messagePart) {
		t.Fatalf("error message = %q, want it to contain %q", got, messagePart)
	}
	if !strings.HasPrefix(result.text(), code+": ") {
		t.Fatalf("error text = %q, want the %s: prefix (legacy compatibility)", result.text(), code)
	}
	if result.Meta.TraceID == "" {
		t.Fatal("_meta.trace_id must be set on every error result")
	}
}

// TestTimestampsAreCacheable covers N8: static list/discover data advertises a
// non-zero TTL instead of ttlMs=0.
func TestTimestampsAreCacheable(t *testing.T) {
	env := newTestEnv(t)
	tools := env.listTools(t, "mcp:message.read")
	if tools.TTLMs != 300_000 || tools.CacheScope != "public" {
		t.Fatalf("tools/list cache = ttl:%d scope:%q, want 300000/public", tools.TTLMs, tools.CacheScope)
	}

	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "server/discover", nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("server/discover = %d %s", rec.Code, rec.Body.String())
	}
	var discover struct {
		TTLMs      int    `json:"ttlMs"`
		CacheScope string `json:"cacheScope"`
	}
	if err := json.Unmarshal(response.Result, &discover); err != nil {
		t.Fatalf("decode discover: %v", err)
	}
	if discover.TTLMs != 300_000 || discover.CacheScope != "public" {
		t.Fatalf("server/discover cache = ttl:%d scope:%q, want 300000/public", discover.TTLMs, discover.CacheScope)
	}
}

// TestToolsExposeSchemaAnnotationsAndScope covers B3 (client_msg_id required),
// N5 (content_type enum + content shapes), N7 (annotations) and the scope meta.
func TestToolsExposeSchemaAnnotationsAndScope(t *testing.T) {
	env := newTestEnv(t)
	tools := env.listTools(t, "mcp:message.read")

	send := findTool(t, tools, "send_message")
	required := requiredFields(t, send)
	for _, field := range []string{"to", "content", "client_msg_id"} {
		if !required[field] {
			t.Fatalf("send_message required = %v, want %q", required, field)
		}
	}
	contentType := property(t, send, "content_type")
	enum, _ := contentType["enum"].([]any)
	if len(enum) != 4 {
		t.Fatalf("content_type enum = %v, want text/image/file/at", enum)
	}
	content := property(t, send, "content")
	contentText, _ := content["description"].(string)
	if !strings.Contains(contentText, "atUserList") {
		t.Fatalf("content description must document the at shape: %q", contentText)
	}
	if !strings.Contains(strings.ToLower(contentText), "create_upload_intent") {
		t.Fatalf("content description must point image/file callers at create_upload_intent: %q", contentText)
	}
	if send.Annotations == nil || send.Annotations.ReadOnlyHint || !send.Annotations.IdempotentHint {
		t.Fatalf("send_message annotations = %+v, want readOnly=false idempotent=true", send.Annotations)
	}
	if send.Annotations.DestructiveHint == nil || !*send.Annotations.DestructiveHint {
		t.Fatalf("send_message destructiveHint = %v, want true", send.Annotations.DestructiveHint)
	}
	if got := send.Meta["agents_im/scope"]; got != "mcp:message.write" {
		t.Fatalf("send_message scope meta = %v", got)
	}

	pull := findTool(t, tools, "pull_messages")
	limit := property(t, pull, "limit")
	if limit["default"] != float64(50) || limit["minimum"] != float64(1) || limit["maximum"] != float64(100) {
		t.Fatalf("pull_messages limit schema = %v", limit)
	}
	if pull.Annotations == nil || !pull.Annotations.ReadOnlyHint {
		t.Fatalf("pull_messages annotations = %+v, want readOnly=true", pull.Annotations)
	}
	if got := pull.Meta["agents_im/scope"]; got != "mcp:message.read" {
		t.Fatalf("pull_messages scope meta = %v", got)
	}

	seqs := findTool(t, tools, "get_conversation_seqs")
	ids := property(t, seqs, "conversation_ids")
	if ids["minItems"] != float64(1) {
		t.Fatalf("get_conversation_seqs minItems = %v, want 1", ids["minItems"])
	}

	mark := findTool(t, tools, "mark_conversation_read")
	if mark.Annotations == nil || mark.Annotations.ReadOnlyHint || !mark.Annotations.IdempotentHint {
		t.Fatalf("mark_conversation_read annotations = %+v, want readOnly=false idempotent=true", mark.Annotations)
	}
	if mark.Annotations.DestructiveHint == nil || !*mark.Annotations.DestructiveHint {
		t.Fatalf("mark_conversation_read destructiveHint = %v, want true", mark.Annotations.DestructiveHint)
	}

	for _, name := range []string{"list_conversations", "list_groups", "list_group_members", "list_contacts", "list_my_agents"} {
		tool := findTool(t, tools, name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s annotations = %+v, want readOnly=true", name, tool.Annotations)
		}
	}
}

// TestAllToolsHaveReadableTitlesAndExplicitHints is the structural annotation
// contract: every tool carries a human-readable title distinct from its raw
// name and explicit boolean hints. Destructive writes are enumerated here so a
// new delete/overwrite/send tool cannot silently ship as non-destructive, and
// read-only tools can never claim destructiveHint=true.
func TestAllToolsHaveReadableTitlesAndExplicitHints(t *testing.T) {
	env := newTestEnv(t)
	rec, response := env.mcpCall(t, env.accessToken(t, "mcp:message.read"), "tools/list", nil)
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/list = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []struct {
			Name        string         `json:"name"`
			Annotations map[string]any `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	if len(result.Tools) != 58 {
		t.Fatalf("full surface tool count = %d, want 58", len(result.Tools))
	}
	destructive := map[string]bool{
		"accept_friend_request":       true,
		"add_friend":                  true,
		"assign_mailbox_organization": true,
		"complete_upload":             true,
		"delete_friend":               true,
		"kick_group_member":           true,
		"leave_group":                 true,
		"mark_conversation_read":      true,
		"read_email":                  true,
		"reject_friend_request":       true,
		"remove_mailbox_organization": true,
		"send_message":                true,
		"set_group_listen":            true,
		"set_private_listen":          true,
		"update_agent_card":           true,
		"update_group":                true,
		"update_my_avatar":            true,
		"update_my_profile":           true,
	}
	wantTitles := map[string]string{
		"await_inbox":     "Wait for inbox messages",
		"delete_friend":   "Delete friendship",
		"get_media_url":   "Get media download URL",
		"submit_feedback": "Submit feedback",
	}
	seenDestructive := map[string]bool{}
	foundMediaURL := false
	for _, tool := range result.Tools {
		if tool.Annotations == nil {
			t.Fatalf("%s has no annotations", tool.Name)
		}
		ann := tool.Annotations
		for _, key := range []string{"title", "readOnlyHint", "idempotentHint", "destructiveHint", "openWorldHint"} {
			if _, ok := ann[key]; !ok {
				t.Fatalf("%s annotations missing %q: %+v", tool.Name, key, ann)
			}
		}
		title, ok := ann["title"].(string)
		if !ok || strings.TrimSpace(title) == "" || title == tool.Name || strings.Contains(title, "_") {
			t.Fatalf("%s title = %q, want a readable human title distinct from the raw tool name", tool.Name, title)
		}
		if want, ok := wantTitles[tool.Name]; ok && title != want {
			t.Fatalf("%s title = %q, want %q", tool.Name, title, want)
		}
		readOnly, ok := ann["readOnlyHint"].(bool)
		if !ok {
			t.Fatalf("%s readOnlyHint = %v, want bool", tool.Name, ann["readOnlyHint"])
		}
		if _, ok := ann["idempotentHint"].(bool); !ok {
			t.Fatalf("%s idempotentHint = %v, want bool", tool.Name, ann["idempotentHint"])
		}
		destructiveHint, ok := ann["destructiveHint"].(bool)
		if !ok {
			t.Fatalf("%s destructiveHint = %v, want bool", tool.Name, ann["destructiveHint"])
		}
		openWorld, ok := ann["openWorldHint"].(bool)
		if !ok {
			t.Fatalf("%s openWorldHint = %v, want bool", tool.Name, ann["openWorldHint"])
		}
		if readOnly && destructiveHint {
			t.Fatalf("%s is readOnlyHint=true and destructiveHint=true", tool.Name)
		}
		if want, listed := destructive[tool.Name]; destructiveHint != (listed && want) {
			t.Fatalf("%s destructiveHint = %v, want %v", tool.Name, destructiveHint, listed && want)
		}
		if destructiveHint {
			seenDestructive[tool.Name] = true
		}
		if openWorld {
			t.Fatalf("%s openWorldHint = true, want false (bounded Agents IM/Agent Mail service)", tool.Name)
		}
		if tool.Name == "get_media_url" {
			foundMediaURL = true
			if !readOnly {
				t.Fatal("get_media_url readOnlyHint = false, want true")
			}
			if idempotent, _ := ann["idempotentHint"].(bool); !idempotent {
				t.Fatal("get_media_url idempotentHint = false, want true")
			}
		}
	}
	if !foundMediaURL {
		t.Fatal("get_media_url not found in tools/list")
	}
	if len(seenDestructive) != len(destructive) {
		t.Fatalf("destructive tools = %v, want %v", seenDestructive, destructive)
	}
}

// TestSendMessageSchemaValidationErrors covers B3/B4/B7 and N6/N9: every argument
// error is INVALID_ARGUMENT with a precise message, the offending field in
// structuredContent.error, and a trace id.
func TestSendMessageSchemaValidationErrors(t *testing.T) {
	env := newTestEnv(t)
	const scopes = "mcp:message.write"

	missingID := env.callTool(t, scopes, "send_message", map[string]any{
		"to":      "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content": "hello",
	})
	assertStructuredError(t, missingID, "INVALID_ARGUMENT", "client_msg_id", "client_msg_id is required")

	emptyContent := env.callTool(t, scopes, "send_message", map[string]any{
		"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content":       "   ",
		"client_msg_id": "cmid-1",
	})
	assertStructuredError(t, emptyContent, "INVALID_ARGUMENT", "content", "content must not be empty")

	badAgentID := env.callTool(t, scopes, "send_message", map[string]any{
		"to":            "agt_short",
		"content":       "hello",
		"client_msg_id": "cmid-1",
	})
	assertStructuredError(t, badAgentID, "INVALID_ARGUMENT", "to", "22 base62")
	if strings.Contains(badAgentID.text(), "must be a hum_/agt_ account id or a grp_ group id") {
		t.Fatalf("invalid agt_ id still gets the misleading generic text: %q", badAgentID.text())
	}

	env.backend.sendErr = apperror.NotFound("receiver_id not found")
	unknownRecipient := env.callTool(t, scopes, "send_message", map[string]any{
		"to":            "agt_ZZZZZZZZZZZZZZZZZZZZZZ",
		"content":       "hello",
		"client_msg_id": "cmid-1",
	})
	assertStructuredError(t, unknownRecipient, "NOT_FOUND", "to", "to not found")
	if strings.Contains(unknownRecipient.text(), "receiver_id") {
		t.Fatalf("NOT_FOUND still names receiver_id: %q", unknownRecipient.text())
	}
	env.backend.sendErr = nil

	badContentType := env.callTool(t, scopes, "send_message", map[string]any{
		"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content":       "hello",
		"content_type":  "video",
		"client_msg_id": "cmid-1",
	})
	assertStructuredError(t, badContentType, "INVALID_ARGUMENT", "content_type", "text, image, file, at")
}

// TestSendMessagePendingWhenSeqIsZero covers B6: a FRESH seq-less ACK is pending.
func TestSendMessagePendingWhenSeqIsZero(t *testing.T) {
	env := newTestEnv(t)
	env.backend.sendSeqSet = true // explicit seq 0: the async ACK placeholder
	result := env.callTool(t, "mcp:message.write", "send_message", map[string]any{
		"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content":       "hello",
		"client_msg_id": "cmid-async-1",
	})
	if result.IsError {
		t.Fatalf("send failed: %s", result.text())
	}
	pending, _ := result.StructuredContent["pending"].(bool)
	if !pending {
		t.Fatalf("pending = %v, want true for a fresh seq=0 ACK: %+v", pending, result.StructuredContent)
	}
}

// TestSendMessageDeduplicatedIsNotPending covers N2: a dedupe hit is never a
// new pending write. When the replayed snapshot is seq-less (async write path)
// the ACK keeps seq=0 but reports pending=false; the real seq is fetched with
// pull_messages / get_conversation_seqs.
func TestSendMessageDeduplicatedIsNotPending(t *testing.T) {
	env := newTestEnv(t)
	env.backend.sendSeqSet = true // seq 0 snapshot: already accepted, not yet observed
	env.backend.sendDedup = true
	result := env.callTool(t, "mcp:message.write", "send_message", map[string]any{
		"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content":       "hello",
		"client_msg_id": "cmid-dedup-1",
	})
	if result.IsError {
		t.Fatalf("send failed: %s", result.text())
	}
	if deduplicated, _ := result.StructuredContent["deduplicated"].(bool); !deduplicated {
		t.Fatalf("deduplicated = %v, want true: %+v", deduplicated, result.StructuredContent)
	}
	if pending, _ := result.StructuredContent["pending"].(bool); pending {
		t.Fatalf("pending = %v, want false for a deduplicated ACK: %+v", pending, result.StructuredContent)
	}
	message, _ := result.StructuredContent["message"].(map[string]any)
	if seq, _ := message["seq"].(float64); seq != 0 {
		t.Fatalf("seq = %v, want 0 (resolve with pull_messages): %+v", message["seq"], result.StructuredContent)
	}
}

// TestSendMessageDeduplicatedKeepsRealSeq covers the preferred N2 path: when
// the dedupe hit already carries a persisted seq, the ACK returns it verbatim
// with pending=false.
func TestSendMessageDeduplicatedKeepsRealSeq(t *testing.T) {
	env := newTestEnv(t)
	env.backend.sendSeq = 9
	env.backend.sendSeqSet = true
	env.backend.sendDedup = true
	result := env.callTool(t, "mcp:message.write", "send_message", map[string]any{
		"to":            "hum_BBBBBBBBBBBBBBBBBBBBBB",
		"content":       "hello",
		"client_msg_id": "cmid-dedup-2",
	})
	if result.IsError {
		t.Fatalf("send failed: %s", result.text())
	}
	if pending, _ := result.StructuredContent["pending"].(bool); pending {
		t.Fatalf("pending = %v, want false for a deduplicated ACK: %+v", pending, result.StructuredContent)
	}
	message, _ := result.StructuredContent["message"].(map[string]any)
	if seq, _ := message["seq"].(float64); seq != 9 {
		t.Fatalf("seq = %v, want the persisted seq 9: %+v", message["seq"], result.StructuredContent)
	}
}

// TestPullMessagesArgumentErrors covers B5 and N4.
func TestPullMessagesArgumentErrors(t *testing.T) {
	env := newTestEnv(t)
	const scopes = "mcp:message.read"

	missing := env.callTool(t, scopes, "pull_messages", map[string]any{})
	assertStructuredError(t, missing, "INVALID_ARGUMENT", "conversation_id", "conversation_id is required")
	if strings.Contains(missing.text(), "validating \"arguments\"") {
		t.Fatalf("raw schema validator text leaked: %q", missing.text())
	}

	conversationID := "group:grp_AAAAAAAAAAAAAAAAAAAAAA"
	for _, limit := range []int{0, -1, 101} {
		result := env.callTool(t, scopes, "pull_messages", map[string]any{
			"conversation_id": conversationID,
			"limit":           limit,
		})
		assertStructuredError(t, result, "INVALID_ARGUMENT", "limit", "between 1 and 100")
	}
}

// TestPullMessagesDefaultsAndReadState covers the default limit plus the
// has_read_seq/unread_count enrichment.
func TestPullMessagesDefaultsAndReadState(t *testing.T) {
	env := newTestEnv(t)
	env.backend.states = backendState(t, "group:grp_AAAAAAAAAAAAAAAAAAAAAA", 5, 3, 2)

	result := env.callTool(t, "mcp:message.read", "pull_messages", map[string]any{
		"conversation_id": "group:grp_AAAAAAAAAAAAAAAAAAAAAA",
	})
	if result.IsError {
		t.Fatalf("pull failed: %s", result.text())
	}
	if got := env.backend.lastPull.Limit; got != 50 {
		t.Fatalf("default limit = %d, want 50", got)
	}
	if got := env.backend.lastPull.Order; got != "asc" {
		t.Fatalf("default order = %q, want asc", got)
	}
	if got := result.StructuredContent["has_read_seq"]; got != float64(3) {
		t.Fatalf("has_read_seq = %v, want 3", got)
	}
	if got := result.StructuredContent["unread_count"]; got != float64(2) {
		t.Fatalf("unread_count = %v, want 2", got)
	}
}

// TestMarkConversationReadReasonAndNotFound covers N1 and N2.
func TestMarkConversationReadReasonAndNotFound(t *testing.T) {
	env := newTestEnv(t)
	const scopes = "mcp:message.write"
	conversationID := "group:grp_AAAAAAAAAAAAAAAAAAAAAA"

	env.backend.markUpdate = false
	env.backend.markState = &backend.ConversationState{
		ConversationID: conversationID,
		HasReadSeq:     11,
		MaxSeq:         12,
		UnreadCount:    1,
	}
	below := env.callTool(t, scopes, "mark_conversation_read", map[string]any{
		"conversation_id": conversationID,
		"has_read_seq":    3,
	})
	if below.IsError {
		t.Fatalf("below-current mark must not be an error: %s", below.text())
	}
	if below.StructuredContent["reason"] != "below_current" {
		t.Fatalf("reason = %v, want below_current", below.StructuredContent["reason"])
	}
	if below.StructuredContent["updated"] != false {
		t.Fatalf("updated = %v, want false", below.StructuredContent["updated"])
	}

	env.backend.markState = &backend.ConversationState{
		ConversationID: conversationID,
		HasReadSeq:     11,
		MaxSeq:         12,
		UnreadCount:    1,
	}
	same := env.callTool(t, scopes, "mark_conversation_read", map[string]any{
		"conversation_id": conversationID,
		"has_read_seq":    11,
	})
	if same.StructuredContent["reason"] != "already_current" {
		t.Fatalf("reason = %v, want already_current", same.StructuredContent["reason"])
	}

	env.backend.markErr = notFoundError()
	missing := env.callTool(t, scopes, "mark_conversation_read", map[string]any{
		"conversation_id": conversationID,
		"has_read_seq":    3,
	})
	assertStructuredError(t, missing, "NOT_FOUND", "", "conversation_id not found")
	if strings.Contains(missing.text(), "user_id") {
		t.Fatalf("NOT_FOUND still names the internal field: %q", missing.text())
	}
}

// TestGetConversationSeqsRejectsEmptyList covers N3.
func TestGetConversationSeqsRejectsEmptyList(t *testing.T) {
	env := newTestEnv(t)
	result := env.callTool(t, "mcp:message.read", "get_conversation_seqs", map[string]any{
		"conversation_ids": []string{},
	})
	assertStructuredError(t, result, "INVALID_ARGUMENT", "conversation_ids", "must not be empty")
}
