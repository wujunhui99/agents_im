// Package llm is the provider-agnostic LLM adapter boundary.
//
// Business code (the runtime orchestrator) depends only on this package: it
// never imports Eino, OpenAI SDK types, or any provider-specific struct. The
// first implementation is OpenAI-compatible (DeepSeek today, LiteLLM/Bifrost
// later by changing base_url), and a mock provider keeps unit tests offline.
//
// The interface is intentionally small:
//
//	Provider.Chat   -> one complete response + unified usage
//	Provider.Stream -> incremental deltas + optional usage chunk
//
// Usage always reports prompt/completion/cached tokens regardless of the
// provider's wire names; billing lives in the runtime, not in the adapter.
package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Role is the OpenAI-style chat role.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one provider-neutral chat message.
type Message struct {
	Role    Role
	Content string
}

// Request is one provider-neutral chat request. A leading system message may be
// supplied either via System or as Messages[0]; providers merge System first.
type Request struct {
	System      string
	Messages    []Message
	Model       string
	Temperature *float64
	MaxTokens   int
}

// Usage is the unified token accounting. CachedTokens is a subset of
// PromptTokens reported by providers that support prompt caching.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	TotalTokens      int
}

// Response is one complete provider response.
type Response struct {
	Text         string
	Usage        Usage
	FinishReason string
	Model        string
	Provider     string
}

// Chunk is one streaming delta. Usage is set on the final chunk when the
// provider reports it.
type Chunk struct {
	Delta        string
	Usage        *Usage
	FinishReason string
}

// Stream is a provider-neutral streaming response.
type Stream interface {
	Recv() (Chunk, error)
	Close() error
}

// Provider is one configured upstream (one base URL + one credential).
type Provider interface {
	Chat(ctx context.Context, req Request) (Response, error)
	Stream(ctx context.Context, req Request) (Stream, error)
	Name() string
}

// Route selects a provider and optional model. Empty Provider falls back to the
// router default; empty Model uses the provider's configured default.
type Route struct {
	Provider string
	Model    string
}

// Router resolves routes, applies timeout/retry and optional provider fallback.
type Router interface {
	Chat(ctx context.Context, route Route, req Request) (Response, error)
	Stream(ctx context.Context, route Route, req Request) (Stream, error)
	// Providers lists configured provider ids (used by /readyz and logs).
	Providers() []string
}

// APIError is a non-2xx provider response. It keeps the status code and a
// bounded body so the router can classify retryable failures without leaking
// credentials.
type APIError struct {
	Provider   string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 512 {
		body = body[:512] + "..."
	}
	return fmt.Sprintf("llm: provider %s returned HTTP %d: %s", e.Provider, e.StatusCode, body)
}

// Retryable reports whether a retry may succeed: rate limits, transient 5xx and
// timeouts are retryable; other 4xx (bad request/auth) are not.
func (e *APIError) Retryable() bool {
	if e == nil {
		return false
	}
	return e.StatusCode == 408 || e.StatusCode == 409 || e.StatusCode == 429 || e.StatusCode >= 500
}

// Retryable reports whether err may be retried. Context cancellation/deadline is
// never retried; unknown transport errors are retried by default.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Retryable()
	}
	return true
}

// IsTerminal reports errors that must not fall back to another provider
// (invalid request shape, auth, content policy).
func IsTerminal(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && !apiErr.Retryable()
	}
	return errors.Is(err, context.Canceled)
}
