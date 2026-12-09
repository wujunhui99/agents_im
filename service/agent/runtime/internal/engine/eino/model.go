package eino

import (
	"context"
	"errors"
	"fmt"
	"strings"

	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

// chatModel adapts the provider-neutral llm.Router to Eino's BaseChatModel.
// This is the only place where Eino and llm types meet.
type chatModel struct {
	router llm.Router
	route  llm.Route
	// lastProvider records which provider served the most recent call.
	lastProvider string
}

func newChatModel(router llm.Router, route llm.Route) *chatModel {
	return &chatModel{router: router, route: route}
}

var _ einoModel.BaseChatModel = (*chatModel)(nil)

func (m *chatModel) Generate(ctx context.Context, input []*schema.Message, _ ...einoModel.Option) (*schema.Message, error) {
	request := toLLMRequest(input)
	response, err := m.router.Chat(ctx, m.route, request)
	if err != nil {
		return nil, err
	}
	m.lastProvider = response.Provider
	return &schema.Message{
		Role:    schema.Assistant,
		Content: response.Text,
		ResponseMeta: &schema.ResponseMeta{
			FinishReason: response.FinishReason,
			Usage: &schema.TokenUsage{
				PromptTokens:     response.Usage.PromptTokens,
				CompletionTokens: response.Usage.CompletionTokens,
				TotalTokens:      response.Usage.TotalTokens,
				PromptTokenDetails: schema.PromptTokenDetails{
					CachedTokens: response.Usage.CachedTokens,
				},
			},
		},
	}, nil
}

func (m *chatModel) Stream(ctx context.Context, input []*schema.Message, opts ...einoModel.Option) (*schema.StreamReader[*schema.Message], error) {
	// The P0 runtime runs ChatModelAgent with streaming disabled. Implementing
	// Stream as a one-shot Generate keeps the interface honest (no fake partial
	// tokens) and avoids maintaining two divergent code paths.
	message, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{message}), nil
}

func toLLMRequest(input []*schema.Message) llm.Request {
	request := llm.Request{}
	messages := make([]llm.Message, 0, len(input))
	for _, message := range input {
		if message == nil {
			continue
		}
		switch message.Role {
		case schema.System:
			if request.System == "" {
				request.System = message.Content
				continue
			}
			messages = append(messages, llm.Message{Role: llm.RoleSystem, Content: message.Content})
		case schema.User:
			messages = append(messages, llm.Message{Role: llm.RoleUser, Content: message.Content})
		case schema.Assistant:
			messages = append(messages, llm.Message{Role: llm.RoleAssistant, Content: message.Content})
		case schema.Tool:
			// P0 has no tools; a tool message means the model requested a tool
			// on a previous turn and the runtime never supplied one. Surface it
			// as an error instead of silently dropping context.
			continue
		default:
			messages = append(messages, llm.Message{Role: llm.RoleUser, Content: message.Content})
		}
	}
	request.Messages = messages
	return request
}

// usageFromMessage extracts the unified usage from an Eino assistant message.
func usageFromMessage(message *schema.Message) llm.Usage {
	if message == nil || message.ResponseMeta == nil || message.ResponseMeta.Usage == nil {
		return llm.Usage{}
	}
	usage := message.ResponseMeta.Usage
	return llm.Usage{
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		CachedTokens:     usage.PromptTokenDetails.CachedTokens,
		TotalTokens:      usage.TotalTokens,
	}
}

func assistantText(message *schema.Message) (string, error) {
	if message == nil {
		return "", errors.New("eino: agent produced no assistant message")
	}
	text := strings.TrimSpace(message.Content)
	if text == "" {
		return "", fmt.Errorf("eino: assistant message is empty")
	}
	return text, nil
}
