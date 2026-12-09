package eino

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/engine"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm/mock"
)

func TestEngineRunsChatModelAgentWithMockProvider(t *testing.T) {
	router, err := llm.NewRouter(llm.Options{
		DefaultProvider: "mock",
		Providers:       map[string]llm.Provider{"mock": mock.New(mock.Config{})},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	instance, err := New(router)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	response, err := instance.Generate(context.Background(), engine.Request{
		SystemPrompt: "你是测试助手，回答要简洁。",
		Provider:     "mock",
		Model:        "mock-chat",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "你好"},
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.Contains(response.Text, "mock") || !strings.Contains(response.Text, "你好") {
		t.Fatalf("unexpected reply %q", response.Text)
	}
	if response.Usage.PromptTokens <= 0 || response.Usage.CompletionTokens <= 0 {
		t.Fatalf("usage was not propagated through Eino: %+v", response.Usage)
	}
	if response.Provider != "mock" {
		t.Fatalf("provider = %q, want mock", response.Provider)
	}
}

func TestEngineRejectsEmptyMessages(t *testing.T) {
	router, err := llm.NewRouter(llm.Options{
		DefaultProvider: "mock",
		Providers:       map[string]llm.Provider{"mock": mock.New(mock.Config{})},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	instance, _ := New(router)
	if _, err := instance.Generate(context.Background(), engine.Request{}); err == nil {
		t.Fatal("expected empty-message error")
	}
}
