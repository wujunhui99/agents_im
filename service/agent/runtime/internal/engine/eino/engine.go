// Package eino implements the engine.Engine boundary with CloudWeGo Eino ADK.
//
// It pins the stable ADK API (adk.ChatModelAgent + adk.Runner) from
// github.com/cloudwego/eino v0.9.24 — no alpha module is imported. Eino sees
// only schema.Message and a BaseChatModel adapter over internal/llm; business
// code never imports this package's Eino types.
package eino

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/engine"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

const agentName = "agents-im-internal-agent"

// Engine runs one ChatModelAgent per generation.
//
// Agent construction is intentionally per-request: the instruction and model
// come from the Agent profile row, which an operator may change without a
// restart, and a 2C4G node gains nothing from caching a few structs. The router
// and provider connections are shared.
type Engine struct {
	router llm.Router
}

// New builds the Eino engine over an LLM router.
func New(router llm.Router) (*Engine, error) {
	if router == nil {
		return nil, fmt.Errorf("eino: llm router is required")
	}
	return &Engine{router: router}, nil
}

var _ engine.Engine = (*Engine)(nil)

// Generate runs one Eino ChatModelAgent turn and returns the assistant text.
func (e *Engine) Generate(ctx context.Context, req engine.Request) (engine.Response, error) {
	if len(req.Messages) == 0 {
		return engine.Response{}, fmt.Errorf("eino: at least one message is required")
	}
	modelAdapter := newChatModel(e.router, llm.Route{Provider: req.Provider, Model: req.Model})

	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:        agentName,
		Description: "agents_im internal AI assistant",
		Instruction: req.SystemPrompt,
		Model:       modelAdapter,
		// The default GenModelInput runs the instruction through an FString
		// template when session values exist. Our prompts are operator-authored
		// text that may contain literal braces (JSON examples), so prepend the
		// system message verbatim instead.
		GenModelInput: func(_ context.Context, instruction string, input *adk.AgentInput) ([]adk.Message, error) {
			messages := make([]adk.Message, 0, len(input.Messages)+1)
			if strings.TrimSpace(instruction) != "" {
				messages = append(messages, schema.SystemMessage(instruction))
			}
			messages = append(messages, input.Messages...)
			return messages, nil
		},
		MaxIterations: 1,
	})
	if err != nil {
		return engine.Response{}, fmt.Errorf("eino: build chat model agent: %w", err)
	}

	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: false})
	input := make([]adk.Message, 0, len(req.Messages))
	for _, message := range req.Messages {
		switch message.Role {
		case llm.RoleAssistant:
			input = append(input, schema.AssistantMessage(message.Content, nil))
		case llm.RoleSystem:
			input = append(input, schema.SystemMessage(message.Content))
		default:
			input = append(input, schema.UserMessage(message.Content))
		}
	}

	iterator := runner.Run(ctx, input)
	var reply *schema.Message
	for {
		event, ok := iterator.Next()
		if !ok {
			break
		}
		if event == nil {
			continue
		}
		if event.Err != nil {
			return engine.Response{}, fmt.Errorf("eino: agent run: %w", event.Err)
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		variant := event.Output.MessageOutput
		if variant.Role != schema.Assistant || variant.IsStreaming {
			continue
		}
		if variant.Message == nil || strings.TrimSpace(variant.Message.Content) == "" {
			continue
		}
		reply = variant.Message
	}
	text, err := assistantText(reply)
	if err != nil {
		return engine.Response{}, err
	}
	usage := usageFromMessage(reply)
	return engine.Response{
		Text:     text,
		Usage:    usage,
		Model:    req.Model,
		Provider: modelAdapter.lastProvider,
	}, nil
}
