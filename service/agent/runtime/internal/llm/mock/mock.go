// Package mock is the deterministic offline provider used by unit tests and by
// an explicit UAT chain-validation deployment without a real LLM key. It must
// be selected explicitly (LLM_PROVIDER=mock); it is never a fallback for a
// misconfigured real provider.
package mock

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

// Config configures the mock provider.
type Config struct {
	// Prefix is prepended to the reply so logs/UI can tell it is not real AI.
	Prefix string
	// FailWith makes every call fail with this error (refund/timeout tests).
	FailWith error
	// MaxRunes truncates the echoed reply.
	MaxRunes int
}

// Provider is a deterministic, offline llm.Provider.
type Provider struct {
	prefix   string
	failWith error
	maxRunes int
}

// New builds the mock provider.
func New(cfg Config) *Provider {
	prefix := cfg.Prefix
	if prefix == "" {
		prefix = "【mock AI】"
	}
	maxRunes := cfg.MaxRunes
	if maxRunes <= 0 {
		maxRunes = 400
	}
	return &Provider{prefix: prefix, failWith: cfg.FailWith, maxRunes: maxRunes}
}

// Name returns "mock".
func (p *Provider) Name() string { return "mock" }

func (p *Provider) reply(req llm.Request) string {
	last := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == llm.RoleUser {
			last = strings.TrimSpace(req.Messages[i].Content)
			break
		}
	}
	reply := p.prefix + "已收到：" + last
	if utf8.RuneCountInString(reply) > p.maxRunes {
		runes := []rune(reply)
		reply = string(runes[:p.maxRunes])
	}
	return reply
}

// Chat returns a deterministic echo response with estimated usage.
func (p *Provider) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	if p.failWith != nil {
		return llm.Response{}, p.failWith
	}
	text := p.reply(req)
	prompt := estimateTokens(req.System)
	for _, message := range req.Messages {
		prompt += estimateTokens(message.Content)
	}
	completion := estimateTokens(text)
	return llm.Response{
		Text: text,
		Usage: llm.Usage{
			PromptTokens:     prompt,
			CompletionTokens: completion,
			TotalTokens:      prompt + completion,
		},
		FinishReason: "stop",
		Model:        modelOr(req.Model, "mock-chat"),
		Provider:     "mock",
	}, nil
}

// Stream yields the reply in rune-sized chunks and a final usage chunk.
func (p *Provider) Stream(_ context.Context, req llm.Request) (llm.Stream, error) {
	if p.failWith != nil {
		return nil, p.failWith
	}
	response, err := p.Chat(context.Background(), req)
	if err != nil {
		return nil, err
	}
	return &stream{chunks: runeChunks(response.Text), usage: response.Usage}, nil
}

type stream struct {
	chunks []string
	index  int
	usage  llm.Usage
	closed bool
}

func (s *stream) Recv() (llm.Chunk, error) {
	if s.closed {
		return llm.Chunk{}, io.EOF
	}
	if s.index < len(s.chunks) {
		chunk := llm.Chunk{Delta: s.chunks[s.index]}
		s.index++
		return chunk, nil
	}
	s.closed = true
	usage := s.usage
	return llm.Chunk{Usage: &usage, FinishReason: "stop"}, nil
}

func (s *stream) Close() error { return nil }

func runeChunks(value string) []string {
	runes := []rune(value)
	if len(runes) == 0 {
		return nil
	}
	const size = 8
	out := make([]string, 0, (len(runes)+size-1)/size)
	for start := 0; start < len(runes); start += size {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[start:end]))
	}
	return out
}

func estimateTokens(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	// ~4 bytes/token for ASCII, ~1.5 for CJK; a rune-based estimate is
	// deterministic and only used by the mock provider.
	tokens := (utf8.RuneCountInString(value) + 3) / 4
	if tokens < 1 {
		tokens = 1
	}
	return tokens
}

func modelOr(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

// String is used only in tests/logs.
func (p *Provider) String() string { return fmt.Sprintf("mock(prefix=%q)", p.prefix) }
