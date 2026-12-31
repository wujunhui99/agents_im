package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

type fakeFeedbackBackend struct {
	mu     sync.Mutex
	calls  []backend.CreateFeedbackInput
	result backend.CreateFeedbackResult
	err    error
}

func (f *fakeFeedbackBackend) CreateFeedback(_ context.Context, in backend.CreateFeedbackInput) (backend.CreateFeedbackResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.err != nil {
		return backend.CreateFeedbackResult{}, f.err
	}
	if f.result.FeedbackID == "" {
		if f.result.Status == "" {
			f.result.Status = "new"
		}
		return backend.CreateFeedbackResult{
			FeedbackID:   "fb_000001",
			Status:       f.result.Status,
			Deduplicated: f.result.Deduplicated,
		}, nil
	}
	return f.result, nil
}

func (f *fakeFeedbackBackend) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeFeedbackBackend) lastCall() backend.CreateFeedbackInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return backend.CreateFeedbackInput{}
	}
	return f.calls[len(f.calls)-1]
}

func decodeToolCallResult(t *testing.T, rec *httptest.ResponseRecorder, response rpcResponse) toolCallResult {
	t.Helper()
	if rec.Code != http.StatusOK || response.Error != nil {
		t.Fatalf("tools/call transport = %d %s", rec.Code, rec.Body.String())
	}
	var result toolCallResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("decode tools/call result: %v", err)
	}
	return result
}

func (e *testEnv) callToolOnHost(t *testing.T, host, scopes, name string, arguments map[string]any) toolCallResult {
	t.Helper()
	params := map[string]any{"name": name, "arguments": arguments}
	if host == "" {
		rec, response := e.mcpCall(t, e.accessToken(t, scopes), "tools/call", params)
		return decodeToolCallResult(t, rec, response)
	}
	rec, response := mcpCallWithHost(t, e.handler, e.accessToken(t, scopes), host, "tools/call", params, nil)
	return decodeToolCallResult(t, rec, response)
}

func validFeedbackArgs() map[string]any {
	return map[string]any{
		"category":          "bug",
		"title":             "  list_inbox returns an error  ",
		"content":           "  list_inbox returned INTERNAL after a retry  ",
		"client_request_id": "run-1-feedback-1",
	}
}

func requireToolError(t *testing.T, result toolCallResult, code, field string) {
	t.Helper()
	if !result.IsError {
		t.Fatalf("expected tool error %s, got success: %+v", code, result)
	}
	payload := result.errorField()
	if payload["code"] != code {
		t.Fatalf("error code = %v, want %s; payload=%v", payload["code"], code, payload)
	}
	if field != "" && payload["field"] != field {
		t.Fatalf("error field = %v, want %s; payload=%v", payload["field"], field, payload)
	}
}

func TestSubmitFeedbackListedOnBothSurfacesWithNoExtraScope(t *testing.T) {
	full := newTestEnv(t)
	tool := findTool(t, full.listTools(t, "mcp:message.read"), "submit_feedback")
	if tool.Meta != nil {
		if _, exists := tool.Meta["agents_im/scope"]; exists {
			t.Fatalf("submit_feedback must not require an OAuth scope meta: %v", tool.Meta)
		}
	}
	if tool.Annotations == nil || tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
		t.Fatalf("unexpected submit_feedback annotations: %+v", tool.Annotations)
	}
	if tool.Annotations.Title != "Submit feedback" {
		t.Fatalf("submit_feedback title = %q, want %q", tool.Annotations.Title, "Submit feedback")
	}
	if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
		t.Fatalf("submit_feedback openWorldHint = %v, want false", tool.Annotations.OpenWorldHint)
	}
	required := requiredFields(t, tool)
	for _, field := range []string{"category", "title", "content", "client_request_id"} {
		if !required[field] {
			t.Fatalf("submit_feedback must require %s", field)
		}
	}
	if required["product"] {
		t.Fatal("submit_feedback product must be optional")
	}
	if got := property(t, tool, "category")["enum"]; got == nil {
		t.Fatal("submit_feedback category must declare an enum")
	}

	mail := newSurfacesTestEnv(t, "mail.agtim.io")
	names := listedToolNames(t, mail.handler, mail.accessToken(t, "mcp:mail.read"), "mail.agtim.io")
	found := false
	for _, name := range names {
		if name == "submit_feedback" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mail-only tools/list missing submit_feedback: %v", names)
	}
}

func TestSubmitFeedbackRecordsAgentAndSafeMetadata(t *testing.T) {
	env := newTestEnv(t)
	result := env.callToolOnHost(t, "", "mcp:message.read", "submit_feedback", validFeedbackArgs())
	if result.IsError {
		t.Fatalf("submit_feedback failed: %s", result.text())
	}
	if env.feedback.callCount() != 1 {
		t.Fatalf("feedback backend calls = %d, want 1", env.feedback.callCount())
	}
	call := env.feedback.lastCall()
	if call.UserID != testAgentID || call.Category != "bug" {
		t.Fatalf("unexpected feedback identity/category: %+v", call)
	}
	if call.Title != "list_inbox returns an error" || call.Content != "list_inbox returned INTERNAL after a retry" {
		t.Fatalf("feedback title/content not trimmed: %+v", call)
	}
	if call.ClientRequestID != "run-1-feedback-1" {
		t.Fatalf("client_request_id = %q", call.ClientRequestID)
	}
	wantMeta := map[string]any{
		"source":               "mcp",
		"surface":              "im",
		"product":              "im",
		"reporter_type":        "agent",
		"tool":                 "submit_feedback",
		"oauth_client_id":      testClient,
		"mcp_protocol_version": "2026-07-28",
	}
	for key, want := range wantMeta {
		if got := call.ClientMeta[key]; got != want {
			t.Fatalf("client_meta[%s] = %v, want %v; meta=%v", key, got, want, call.ClientMeta)
		}
	}
	if got := call.ClientMeta["trace_id"]; got == nil || got == "" {
		t.Fatalf("client_meta trace_id missing: %v", call.ClientMeta)
	}
	if result.StructuredContent["feedback_id"] != "fb_000001" || result.StructuredContent["status"] != "new" || result.StructuredContent["deduplicated"] != false {
		t.Fatalf("unexpected submit_feedback output: %+v", result.StructuredContent)
	}
	if result.Meta.TraceID == "" {
		t.Fatal("tool result trace_id missing")
	}
}

func TestSubmitFeedbackProductDefaultsAndDeduplicatedOutput(t *testing.T) {
	env := newTestEnv(t)
	args := validFeedbackArgs()
	args["product"] = "mail"
	result := env.callToolOnHost(t, "", "mcp:message.read", "submit_feedback", args)
	if result.IsError {
		t.Fatalf("full endpoint product=mail failed: %s", result.text())
	}
	if got := env.feedback.lastCall().ClientMeta["product"]; got != "mail" {
		t.Fatalf("product meta = %v, want mail", got)
	}

	env.feedback.mu.Lock()
	env.feedback.result = backend.CreateFeedbackResult{FeedbackID: "fb_existing", Status: "triaged", Deduplicated: true}
	env.feedback.mu.Unlock()
	retry := env.callToolOnHost(t, "", "mcp:message.read", "submit_feedback", args)
	if retry.IsError {
		t.Fatalf("deduplicated submit_feedback failed: %s", retry.text())
	}
	if retry.StructuredContent["feedback_id"] != "fb_existing" || retry.StructuredContent["status"] != "triaged" || retry.StructuredContent["deduplicated"] != true {
		t.Fatalf("deduplicated output mismatch: %+v", retry.StructuredContent)
	}

	mail := newSurfacesTestEnv(t, "mail.agtim.io")
	ok := mail.callToolOnHost(t, "mail.agtim.io", "mcp:mail.read", "submit_feedback", validFeedbackArgs())
	if ok.IsError {
		t.Fatalf("mail-only default product failed: %s", ok.text())
	}
	call := mail.feedback.lastCall()
	if call.ClientMeta["surface"] != "mail" || call.ClientMeta["product"] != "mail" {
		t.Fatalf("mail-only metadata = %v", call.ClientMeta)
	}
	badArgs := validFeedbackArgs()
	badArgs["product"] = "im"
	requireToolError(t, mail.callToolOnHost(t, "mail.agtim.io", "mcp:mail.read", "submit_feedback", badArgs), string(apperror.CodeInvalidArgument), "product")
}

func TestSubmitFeedbackValidatesArgumentsWithoutCallingBackend(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name   string
		mutate func(map[string]any)
		field  string
	}{
		{name: "missing category", mutate: func(a map[string]any) { delete(a, "category") }, field: "category"},
		{name: "bad category", mutate: func(a map[string]any) { a["category"] = "invalid" }, field: "category"},
		{name: "blank title", mutate: func(a map[string]any) { a["title"] = " " }, field: "title"},
		{name: "long title", mutate: func(a map[string]any) { a["title"] = strings.Repeat("x", 201) }, field: "title"},
		{name: "blank content", mutate: func(a map[string]any) { a["content"] = " " }, field: "content"},
		{name: "long content", mutate: func(a map[string]any) { a["content"] = strings.Repeat("x", 10001) }, field: "content"},
		{name: "missing client_request_id", mutate: func(a map[string]any) { delete(a, "client_request_id") }, field: "client_request_id"},
		{name: "long client_request_id", mutate: func(a map[string]any) { a["client_request_id"] = strings.Repeat("x", 65) }, field: "client_request_id"},
		{name: "bad product", mutate: func(a map[string]any) { a["product"] = "other" }, field: "product"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := validFeedbackArgs()
			tc.mutate(args)
			result := env.callToolOnHost(t, "", "mcp:message.read", "submit_feedback", args)
			requireToolError(t, result, string(apperror.CodeInvalidArgument), tc.field)
		})
	}
	if env.feedback.callCount() != 0 {
		t.Fatalf("invalid requests reached backend %d times", env.feedback.callCount())
	}
}

func TestSubmitFeedbackBackendErrorsAreVisible(t *testing.T) {
	env := newTestEnv(t)
	env.feedback.err = apperror.RateLimited("daily feedback limit (20) reached; try again tomorrow")
	result := env.callToolOnHost(t, "", "mcp:message.read", "submit_feedback", validFeedbackArgs())
	requireToolError(t, result, string(apperror.CodeRateLimited), "")
}
