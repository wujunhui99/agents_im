// Package openai implements the OpenAI-compatible chat protocol used by
// DeepSeek, LiteLLM, Bifrost and most self-hosted gateways.
//
// Only the wire subset the runtime needs is implemented: POST
// {base_url}/chat/completions, non-streaming and SSE streaming, unified usage.
// There is no SDK dependency and no provider-specific type leaking upwards.
package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

// Config configures one OpenAI-compatible upstream.
type Config struct {
	Name    string
	BaseURL string
	APIKey  string
	// DefaultModel is used when the request carries no model.
	DefaultModel string
	// HTTPClient is injectable for tests; defaults to a client with no timeout
	// (the router applies the per-attempt timeout).
	HTTPClient *http.Client
	// Headers are extra static headers (e.g. LiteLLM routing headers).
	Headers map[string]string
}

// Provider is one OpenAI-compatible upstream.
type Provider struct {
	name         string
	baseURL      string
	apiKey       string
	defaultModel string
	client       *http.Client
	headers      map[string]string
}

// New validates and builds a provider.
func New(cfg Config) (*Provider, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = "openai"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("openai: base_url is required")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("openai: api_key is required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &Provider{
		name:         name,
		baseURL:      baseURL,
		apiKey:       strings.TrimSpace(cfg.APIKey),
		defaultModel: strings.TrimSpace(cfg.DefaultModel),
		client:       client,
		headers:      cfg.Headers,
	}, nil
}

// Name returns the configured provider id.
func (p *Provider) Name() string { return p.name }

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Stream      bool          `json:"stream,omitempty"`
	StreamOpts  *streamOpts   `json:"stream_options,omitempty"`
}

type streamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type usagePayload struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// DeepSeek reports prompt cache hits at the top level; OpenAI-compatible
	// gateways use prompt_tokens_details.cached_tokens. Accept either.
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails  *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *usagePayload) unified() llm.Usage {
	if u == nil {
		return llm.Usage{}
	}
	usage := llm.Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		usage.CachedTokens = u.PromptTokensDetails.CachedTokens
	} else if u.PromptCacheHitTokens > 0 {
		usage.CachedTokens = u.PromptCacheHitTokens
	}
	return usage
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      chatMessage `json:"message"`
		Delta        chatMessage `json:"delta"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage *usagePayload `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (p *Provider) buildRequest(req llm.Request, stream bool) (chatRequest, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.defaultModel
	}
	if model == "" {
		return chatRequest{}, errors.New("openai: model is required")
	}
	messages := make([]chatMessage, 0, len(req.Messages)+1)
	if system := strings.TrimSpace(req.System); system != "" {
		messages = append(messages, chatMessage{Role: string(llm.RoleSystem), Content: system})
	}
	for _, message := range req.Messages {
		role := strings.TrimSpace(string(message.Role))
		switch role {
		case string(llm.RoleSystem), string(llm.RoleUser), string(llm.RoleAssistant):
		default:
			return chatRequest{}, fmt.Errorf("openai: unsupported message role %q", role)
		}
		messages = append(messages, chatMessage{Role: role, Content: message.Content})
	}
	if len(messages) == 0 {
		return chatRequest{}, errors.New("openai: at least one message is required")
	}
	body := chatRequest{
		Model:       model,
		Messages:    messages,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
		Stream:      stream,
	}
	if stream {
		body.StreamOpts = &streamOpts{IncludeUsage: true}
	}
	return body, nil
}

func (p *Provider) endpoint() string {
	if strings.HasSuffix(p.baseURL, "/chat/completions") {
		return p.baseURL
	}
	return p.baseURL + "/chat/completions"
}

func (p *Provider) do(ctx context.Context, body chatRequest) (*http.Response, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint(), bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	for key, value := range p.headers {
		httpReq.Header.Set(key, value)
	}
	response, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: call %s: %w", p.name, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, &llm.APIError{Provider: p.name, StatusCode: response.StatusCode, Body: string(raw)}
	}
	return response, nil
}

// Chat performs one non-streaming completion.
func (p *Provider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	body, err := p.buildRequest(req, false)
	if err != nil {
		return llm.Response{}, err
	}
	response, err := p.do(ctx, body)
	if err != nil {
		return llm.Response{}, err
	}
	defer response.Body.Close()
	var parsed chatResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&parsed); err != nil {
		return llm.Response{}, fmt.Errorf("openai: decode response: %w", err)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return llm.Response{}, fmt.Errorf("openai: provider error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return llm.Response{}, errors.New("openai: response has no choices")
	}
	choice := parsed.Choices[0]
	return llm.Response{
		Text:         strings.TrimSpace(choice.Message.Content),
		Usage:        parsed.Usage.unified(),
		FinishReason: choice.FinishReason,
		Model:        firstNonEmpty(parsed.Model, body.Model),
		Provider:     p.name,
	}, nil
}

// Stream performs one SSE completion. The returned stream must be closed.
func (p *Provider) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	body, err := p.buildRequest(req, true)
	if err != nil {
		return nil, err
	}
	response, err := p.do(ctx, body)
	if err != nil {
		return nil, err
	}
	return newSSEStream(response.Body, p.name), nil
}

type sseStream struct {
	scanner      *bufio.Scanner
	body         io.ReadCloser
	provider     string
	finished     bool
	finishReason string
	usage        *llm.Usage
}

func newSSEStream(body io.ReadCloser, provider string) *sseStream {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &sseStream{scanner: scanner, body: body, provider: provider}
}

func (s *sseStream) Recv() (llm.Chunk, error) {
	if s.finished {
		return llm.Chunk{}, io.EOF
	}
	for s.scanner.Scan() {
		line := strings.TrimSpace(s.scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			s.finished = true
			return llm.Chunk{Usage: s.usage, FinishReason: s.finishReason}, nil
		}
		var chunk chatResponse
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return llm.Chunk{}, fmt.Errorf("openai: decode stream chunk: %w", err)
		}
		if chunk.Error != nil && strings.TrimSpace(chunk.Error.Message) != "" {
			return llm.Chunk{}, fmt.Errorf("openai: provider error: %s", chunk.Error.Message)
		}
		if chunk.Usage != nil {
			usage := chunk.Usage.unified()
			s.usage = &usage
		}
		out := llm.Chunk{Usage: s.usage}
		if len(chunk.Choices) > 0 {
			out.Delta = chunk.Choices[0].Delta.Content
			out.FinishReason = chunk.Choices[0].FinishReason
			if out.FinishReason != "" {
				s.finishReason = out.FinishReason
			}
		}
		return out, nil
	}
	if err := s.scanner.Err(); err != nil {
		return llm.Chunk{}, fmt.Errorf("openai: read stream: %w", err)
	}
	s.finished = true
	return llm.Chunk{Usage: s.usage, FinishReason: s.finishReason}, nil
}

func (s *sseStream) Close() error {
	if s.body != nil {
		return s.body.Close()
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
