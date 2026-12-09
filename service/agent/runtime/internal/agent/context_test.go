package agent

import (
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

func TestBuildContextMapsRolesAndKeepsChronologicalOrder(t *testing.T) {
	profile := AgentProfile{
		DisplayName:  "AI 小助手",
		Description:  "平台内部 AI",
		SystemPrompt: "你是测试助手。",
	}
	history := []InboundMessage{
		{InternalID: "1", Seq: 1, SenderID: "usr_a", SenderAccountType: 1, Text: "你好"},
		{InternalID: "2", Seq: 2, SenderID: "agent", SenderAccountType: 2, Text: "你好，我是 AI"},
		{InternalID: "3", Seq: 3, SenderID: "usr_a", SenderAccountType: 1, Text: "帮我总结一下"},
	}
	window, err := ContextBuilder{MaxMessages: 10, MaxChars: 1000}.Build(profile, history, history[2])
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(window.SystemPrompt, "你是测试助手。") ||
		!strings.Contains(window.SystemPrompt, "AI 小助手") ||
		!strings.Contains(window.SystemPrompt, "平台内部 AI") {
		t.Fatalf("system prompt missing profile fields: %q", window.SystemPrompt)
	}
	if len(window.Messages) != 3 {
		t.Fatalf("messages = %d, want 3: %+v", len(window.Messages), window.Messages)
	}
	wantRoles := []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleUser}
	for i, want := range wantRoles {
		if window.Messages[i].Role != want {
			t.Fatalf("message %d role = %q, want %q", i, window.Messages[i].Role, want)
		}
	}
	if window.Messages[2].Content != "帮我总结一下" {
		t.Fatalf("last message = %q", window.Messages[2].Content)
	}
}

func TestBuildContextRespectsCharBudgetAndKeepsTrigger(t *testing.T) {
	history := []InboundMessage{
		{InternalID: "1", Seq: 1, SenderAccountType: 1, Text: strings.Repeat("旧", 50)},
		{InternalID: "2", Seq: 2, SenderAccountType: 1, Text: strings.Repeat("新", 200)},
	}
	window, err := ContextBuilder{MaxMessages: 10, MaxChars: 120}.Build(AgentProfile{}, history, history[1])
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(window.Messages) != 1 {
		t.Fatalf("messages = %d, want 1 (older message outside budget)", len(window.Messages))
	}
	if got := []rune(window.Messages[0].Content); len(got) > 120 {
		t.Fatalf("trigger truncated to %d runes, want <= 120", len(got))
	}
	if !strings.HasPrefix(window.Messages[0].Content, "新") {
		t.Fatalf("trigger must be the newest message: %q", window.Messages[0].Content)
	}
}

func TestBuildContextCoalescesConsecutiveRoles(t *testing.T) {
	history := []InboundMessage{
		{InternalID: "1", Seq: 1, SenderAccountType: 1, Text: "第一条"},
		{InternalID: "2", Seq: 2, SenderAccountType: 1, Text: "第二条"},
	}
	window, err := ContextBuilder{MaxMessages: 10, MaxChars: 1000}.Build(AgentProfile{}, history, history[1])
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(window.Messages) != 1 {
		t.Fatalf("coalesced messages = %d, want 1", len(window.Messages))
	}
	if window.Messages[0].Content != "第一条\n第二条" {
		t.Fatalf("coalesced content = %q", window.Messages[0].Content)
	}
}

func TestBuildContextRejectsEmptyTrigger(t *testing.T) {
	if _, err := (ContextBuilder{}).Build(AgentProfile{}, nil, InboundMessage{}); err == nil {
		t.Fatal("expected error for empty trigger")
	}
}

func TestSanitizeReply(t *testing.T) {
	cases := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"trim", "  hello  ", 0, "hello"},
		{"fence", "```\nhello\n```", 0, "hello"},
		{"truncate", "abcdef", 3, "abc"},
		{"empty", "   ", 10, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeReply(tc.in, tc.max); got != tc.want {
				t.Fatalf("SanitizeReply(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

func TestIdempotencyKeyIsStable(t *testing.T) {
	first := IdempotencyKey("1001", "single:1001:1002", "900")
	second := IdempotencyKey("1001", "single:1001:1002", "900")
	if first != second {
		t.Fatalf("idempotency key is not stable: %q vs %q", first, second)
	}
	if first == IdempotencyKey("1001", "single:1001:1002", "901") {
		t.Fatal("different trigger ids must produce different keys")
	}
}

func TestEstimateUsage(t *testing.T) {
	usage := EstimateUsage("system", []llm.Message{{Role: llm.RoleUser, Content: "12345678"}}, "reply")
	if usage.PromptTokens <= 0 || usage.CompletionTokens <= 0 || usage.TotalTokens != usage.PromptTokens+usage.CompletionTokens {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}
