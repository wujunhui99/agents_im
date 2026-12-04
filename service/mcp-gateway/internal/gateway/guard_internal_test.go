package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestInsufficientScopeResultIsStructured locks the in-handler fallback used for
// transports the HTTP guard cannot pre-parse: it must carry a structured
// insufficient_scope code, never an UNAUTHENTICATED/401-shaped error.
func TestInsufficientScopeResultIsStructured(t *testing.T) {
	result := insufficientScopeResult(context.Background(), "mcp:message.write")
	if result == nil || !result.IsError {
		t.Fatalf("result = %+v", result)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.HasPrefix(text.Text, "insufficient_scope: ") {
		t.Fatalf("content = %+v", result.Content)
	}
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Scope   string `json:"scope"`
		} `json:"error"`
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode structured content: %v", err)
	}
	if payload.Error.Code != "insufficient_scope" {
		t.Fatalf("code = %q", payload.Error.Code)
	}
	if payload.Error.Scope != "mcp:message.write" {
		t.Fatalf("scope = %q", payload.Error.Scope)
	}
	if !strings.Contains(payload.Error.Message, "mcp:message.write") {
		t.Fatalf("message = %q", payload.Error.Message)
	}
	if result.Meta["trace_id"] == "" {
		t.Fatal("structured scope error must carry a trace id")
	}
}

func TestGuardStateRoundTrip(t *testing.T) {
	ctx := withGuardState(context.Background(), guardState{ScopeChecked: true, RateChecked: true})
	state := guardStateFrom(ctx)
	if !state.ScopeChecked || !state.RateChecked {
		t.Fatalf("state = %+v", state)
	}
	if guardStateFrom(context.Background()) != (guardState{}) {
		t.Fatal("empty context must not report a guard state")
	}
}

func TestWriteJSONRPCErrorPreservesID(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSONRPCError(rec, 429, json.RawMessage(`"req-7"`), rpcCodeServerError, "RATE_LIMITED: retry later",
		map[string]any{"code": "RATE_LIMITED", "retry_after": 3})
	if rec.Code != 429 {
		t.Fatalf("status = %d", rec.Code)
	}
	var payload struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.JSONRPC != "2.0" || payload.ID != "req-7" {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(string(payload.Error), `"code":-32000`) {
		t.Fatalf("error = %s", payload.Error)
	}
}
