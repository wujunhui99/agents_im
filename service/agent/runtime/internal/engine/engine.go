// Package engine is the framework-neutral generation boundary.
//
// The business layer (internal/agent) depends on Engine only. The Eino ADK
// implementation lives in internal/engine/eino and imports the LLM adapter
// (internal/llm), never the reverse. This keeps Eino types out of orchestration,
// persistence and billing code.
package engine

import (
	"context"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/llm"
)

// Request is one bounded generation request. SystemPrompt is rendered from the
// Agent profile by the context builder; Messages are the bounded recent window.
type Request struct {
	SystemPrompt string
	Provider     string
	Model        string
	Messages     []llm.Message
}

// Response is one generated assistant reply plus unified usage.
type Response struct {
	Text     string
	Usage    llm.Usage
	Model    string
	Provider string
}

// Engine generates one assistant reply.
type Engine interface {
	Generate(ctx context.Context, req Request) (Response, error)
}
