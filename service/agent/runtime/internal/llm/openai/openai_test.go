package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

func TestChatParsesUsageAndCachedTokens(t *testing.T) {
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "model": "deepseek-chat",
		  "choices": [{"message": {"role":"assistant","content":" hello "}, "finish_reason":"stop"}],
		  "usage": {"prompt_tokens": 12, "completion_tokens": 7, "total_tokens": 19,
		            "prompt_tokens_details": {"cached_tokens": 4}}
		}`))
	}))
	defer server.Close()

	provider, err := New(Config{Name: "deepseek", BaseURL: server.URL, APIKey: "secret-key", DefaultModel: "deepseek-chat"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	response, err := provider.Chat(context.Background(), llm.Request{
		System:   "be nice",
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotPath != "/chat/completions" || gotAuth != "Bearer secret-key" {
		t.Fatalf("path/auth = %q/%q", gotPath, gotAuth)
	}
	if response.Text != "hello" || response.Usage.PromptTokens != 12 || response.Usage.CachedTokens != 4 {
		t.Fatalf("response = %+v", response)
	}
}

func TestChatParsesDeepSeekTopLevelCacheHit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "model": "deepseek-flash",
		  "choices": [{"message": {"role":"assistant","content":"ok"}, "finish_reason":"stop"}],
		  "usage": {"prompt_tokens": 100, "completion_tokens": 5, "total_tokens": 105,
		            "prompt_cache_hit_tokens": 80, "prompt_cache_miss_tokens": 20}
		}`))
	}))
	defer server.Close()
	provider, err := New(Config{Name: "deepseek", BaseURL: server.URL, APIKey: "secret-key", DefaultModel: "deepseek-flash"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	response, err := provider.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if response.Usage.CachedTokens != 80 {
		t.Fatalf("cached tokens = %d, want 80", response.Usage.CachedTokens)
	}
}

func TestStreamParsesSSEAndFinalUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	provider, err := New(Config{Name: "deepseek", BaseURL: server.URL, APIKey: "secret-key", DefaultModel: "deepseek-chat"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	stream, err := provider.Stream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer stream.Close()

	var text strings.Builder
	var usage *llm.Usage
	for {
		chunk, err := stream.Recv()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Recv: %v", err)
			}
			break
		}
		text.WriteString(chunk.Delta)
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
	}
	if text.String() != "你好" {
		t.Fatalf("stream text = %q", text.String())
	}
	if usage == nil || usage.PromptTokens != 3 || usage.CompletionTokens != 2 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestChatMapsHTTPErrorToAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer server.Close()
	provider, _ := New(Config{Name: "deepseek", BaseURL: server.URL, APIKey: "k", DefaultModel: "m"})
	_, err := provider.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *llm.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests || !apiErr.Retryable() {
		t.Fatalf("error = %v", err)
	}
}
