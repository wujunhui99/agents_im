package agent

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

// ContextBuilder turns a bounded message history into the provider-neutral
// prompt. It is pure (no DB/RPC) so the token/char budget and role mapping are
// unit-testable.
type ContextBuilder struct {
	// MaxMessages caps the recent window (default 24).
	MaxMessages int
	// MaxChars caps the total user/assistant content per request (default 12000).
	MaxChars int
}

// ContextWindow is the assembled prompt plus the messages it covers.
type ContextWindow struct {
	SystemPrompt string
	Messages     []llm.Message
	// Covered lists the history messages actually included, oldest first.
	Covered []InboundMessage
}

const defaultSystemPrompt = "你是 agents_im 平台上的 AI 助手。回答要准确、简洁、自然，使用与用户相同的语言。不要声称自己是人类，也不要编造不知道的事实。"

// Build assembles the bounded context. history must be chronological and end at
// (or after) the trigger message; the trigger is always included.
func (b ContextBuilder) Build(profile AgentProfile, history []InboundMessage, trigger InboundMessage) (ContextWindow, error) {
	if strings.TrimSpace(trigger.InternalID) == "" && strings.TrimSpace(trigger.PublicID) == "" {
		return ContextWindow{}, fmt.Errorf("agent context: trigger message is required")
	}
	maxMessages := b.MaxMessages
	if maxMessages <= 0 {
		maxMessages = 24
	}
	maxChars := b.MaxChars
	if maxChars <= 0 {
		maxChars = 12000
	}

	systemPrompt := buildSystemPrompt(profile)
	// Reserve part of the budget for the system prompt so a long prompt does
	// not starve the conversation, but never drop the trigger.
	budget := maxChars - utf8.RuneCountInString(systemPrompt)
	if budget < 1 {
		budget = 1
	}

	selected := make([]InboundMessage, 0, len(history))
	used := 0
	for i := len(history) - 1; i >= 0; i-- {
		message := history[i]
		text := strings.TrimSpace(message.Text)
		if text == "" {
			continue
		}
		cost := utf8.RuneCountInString(text)
		if len(selected) >= maxMessages {
			break
		}
		if used+cost > budget && len(selected) > 0 {
			break
		}
		// A single oversized trigger/message is truncated rather than dropped.
		if used+cost > budget {
			text = truncateRunes(text, budget)
			cost = utf8.RuneCountInString(text)
		}
		message.Text = text
		selected = append(selected, message)
		used += cost
	}
	if len(selected) == 0 {
		return ContextWindow{}, fmt.Errorf("agent context: no usable text in trigger message")
	}
	// Restore chronological order.
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}

	messages := make([]llm.Message, 0, len(selected))
	for _, message := range selected {
		role := llm.RoleUser
		if message.IsFromAgent() {
			role = llm.RoleAssistant
		}
		messages = append(messages, llm.Message{Role: role, Content: message.Text})
	}
	return ContextWindow{SystemPrompt: systemPrompt, Messages: coalesce(messages), Covered: selected}, nil
}

// buildSystemPrompt merges the operator prompt with platform boundaries.
func buildSystemPrompt(profile AgentProfile) string {
	parts := make([]string, 0, 3)
	if prompt := strings.TrimSpace(profile.SystemPrompt); prompt != "" {
		parts = append(parts, prompt)
	} else {
		parts = append(parts, defaultSystemPrompt)
	}
	if name := strings.TrimSpace(profile.DisplayName); name != "" {
		parts = append(parts, "你的名字是「"+name+"」。")
	}
	if description := strings.TrimSpace(profile.Description); description != "" {
		parts = append(parts, "你的简介："+description)
	}
	parts = append(parts, "你正在与用户一对一私聊；只回复最后一条用户消息，不要输出 Markdown 代码围栏以外的系统说明。")
	return strings.Join(parts, "\n")
}

// coalesce merges consecutive messages with the same role; providers accept
// them, but merging keeps prompts shorter and matches how a human reads a
// burst of messages.
func coalesce(messages []llm.Message) []llm.Message {
	if len(messages) == 0 {
		return messages
	}
	out := make([]llm.Message, 0, len(messages))
	for _, message := range messages {
		last := len(out) - 1
		if last >= 0 && out[last].Role == message.Role {
			out[last].Content = out[last].Content + "\n" + message.Content
			continue
		}
		out = append(out, message)
	}
	return out
}

// truncateRunes keeps the first n runes.
func truncateRunes(value string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return string(runes[:n])
}

// SanitizeReply trims a model reply and enforces the configured maximum.
func SanitizeReply(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	// Some providers wrap the answer in a code fence; strip a single outer
	// ```...``` wrapper without otherwise touching Markdown.
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") {
		inner := strings.TrimPrefix(text, "```")
		inner = strings.TrimSuffix(inner, "```")
		if newline := strings.IndexByte(inner, '\n'); newline >= 0 {
			inner = inner[newline+1:]
		}
		if trimmed := strings.TrimSpace(inner); trimmed != "" {
			text = trimmed
		}
	}
	if maxRunes > 0 && utf8.RuneCountInString(text) > maxRunes {
		text = truncateRunes(text, maxRunes)
	}
	return strings.TrimSpace(text)
}

// IdempotencyKey is stable for one (agent, conversation, trigger) triple.
func IdempotencyKey(agentAccountID, conversationID, triggerMessageID string) string {
	return "agent_run:" + strings.TrimSpace(agentAccountID) + ":" + strings.TrimSpace(conversationID) + ":" + strings.TrimSpace(triggerMessageID)
}

// EstimateUsage is the fallback when a provider omits usage: ~4 runes/token.
func EstimateUsage(systemPrompt string, messages []llm.Message, reply string) llm.Usage {
	prompt := utf8.RuneCountInString(systemPrompt)
	for _, message := range messages {
		prompt += utf8.RuneCountInString(message.Content)
	}
	prompt = (prompt + 3) / 4
	completion := (utf8.RuneCountInString(reply) + 3) / 4
	return llm.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion}
}
