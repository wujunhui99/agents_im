// HTTP-layer enforcement for MCP tools/call.
//
// The MCP SDK answers a tool error inside a 200 JSON-RPC response, so a
// scope denial or a rate limit would otherwise look like success at the
// transport layer. This guard parses a single tools/call request before the SDK
// sees it and rejects it with the status the HTTP contract requires:
//
//   - missing scope  -> 403 + WWW-Authenticate: Bearer error="insufficient_scope"
//   - bucket empty   -> 429 + Retry-After (seconds)
//
// Both responses keep a JSON-RPC error body whose message and data.code carry
// the same insufficient_scope / RATE_LIMITED codes the tool layer used, so a
// JSON-RPC client can still branch on the semantic code. The tool handler keeps
// its own checks for transports the guard cannot pre-parse (currently batches).
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

const (
	// maxGuardedBodyBytes mirrors StreamableHTTPOptions.MaxRequestBodyBytes.
	maxGuardedBodyBytes = 1 << 20

	// JSON-RPC implementation-defined server errors; MCP reserves -32000..-32099.
	// -32000 is the generic server error (rate limit / too large); -32001 marks a
	// scope authorization failure.
	rpcCodeServerError       = -32000
	rpcCodeInsufficientScope = -32001
)

// guardState records what the HTTP guard already enforced, so the tool handler
// does not consume a second rate-limit token or repeat the scope check.
type guardState struct {
	ScopeChecked bool
	RateChecked  bool
}

type guardStateKey struct{}

func withGuardState(ctx context.Context, state guardState) context.Context {
	return context.WithValue(ctx, guardStateKey{}, state)
}

func guardStateFrom(ctx context.Context) guardState {
	if ctx == nil {
		return guardState{}
	}
	state, _ := ctx.Value(guardStateKey{}).(guardState)
	return state
}

// guardToolCall is mounted between the auth middleware and the MCP transport.
// It only intercepts a single JSON-RPC tools/call whose tool is registered;
// everything else is forwarded untouched.
func (s *Server) guardToolCall(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, ok := auth.SessionFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxGuardedBodyBytes+1))
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if len(body) > maxGuardedBodyBytes {
			// The SDK's own limit would reject this; answer 413 here instead of
			// forwarding a truncated body that would parse as invalid JSON.
			writeJSONRPCError(w, http.StatusRequestEntityTooLarge, nil, rpcCodeServerError,
				"request body exceeds the MCP limit", nil)
			return
		}
		// Restore the body for the SDK even when the guard does not act on it.
		r.Body = io.NopCloser(bytes.NewReader(body))
		if len(body) == 0 {
			next.ServeHTTP(w, r)
			return
		}

		var envelope struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Method != "tools/call" {
			next.ServeHTTP(w, r)
			return
		}
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(envelope.Params, &params) != nil || params.Name == "" {
			next.ServeHTTP(w, r)
			return
		}
		spec, ok := s.toolSpecs[params.Name]
		if !ok {
			// Unknown tool: let the SDK produce its method/tool error.
			next.ServeHTTP(w, r)
			return
		}

		started := time.Now()
		if !session.HasScope(spec.Scope) {
			s.recordGuardRejection(r.Context(), spec, session, params.Arguments, store.StatusDenied, "insufficient_scope", started)
			w.Header().Set("WWW-Authenticate", s.scopeChallenge(spec.Scope))
			writeJSONRPCError(w, http.StatusForbidden, envelope.ID, rpcCodeInsufficientScope,
				"insufficient_scope: token does not grant "+spec.Scope,
				map[string]any{"code": "insufficient_scope", "scope": spec.Scope})
			return
		}

		allowed, retryAfter := s.limiter.AllowWithRetry(session.Subject(), spec.Name)
		if !allowed {
			seconds := int(math.Ceil(retryAfter.Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			s.recordGuardRejection(r.Context(), spec, session, params.Arguments, store.StatusRateLimited, "rate_limited", started)
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			writeJSONRPCError(w, http.StatusTooManyRequests, envelope.ID, rpcCodeServerError,
				"RATE_LIMITED: too many calls for this tool; retry later",
				map[string]any{"code": "RATE_LIMITED", "retry_after": seconds})
			return
		}

		next.ServeHTTP(w, r.WithContext(withGuardState(r.Context(), guardState{
			ScopeChecked: true,
			RateChecked:  true,
		})))
	})
}

// scopeChallenge renders the RFC 6750 challenge for this resource.
func (s *Server) scopeChallenge(scopeValue string) string {
	if s.auth != nil {
		return s.auth.ScopeChallenge([]string{scopeValue})
	}
	challenge := `Bearer error="insufficient_scope"`
	if scopeValue = strings.TrimSpace(scopeValue); scopeValue != "" {
		challenge += `, scope="` + scopeValue + `"`
	}
	if s.cfg.PublicURL != "" {
		challenge += ", resource_metadata=\"" + s.cfg.PublicURL + "/.well-known/oauth-protected-resource\""
	}
	return challenge
}

// writeJSONRPCError writes a JSON-RPC 2.0 error with an HTTP status, preserving
// the request id so an MCP client can correlate the response.
func writeJSONRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string, data map[string]any) {
	var requestID any
	if len(id) > 0 {
		_ = json.Unmarshal(id, &requestID)
	}
	rpcError := map[string]any{"code": code, "message": message}
	if len(data) > 0 {
		rpcError["data"] = data
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      requestID,
		"error":   rpcError,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// recordGuardRejection writes the audit row for a request the guard rejected
// before the tool handler ran. It mirrors recordToolCall: an audit failure is
// logged and never changes the response.
func (s *Server) recordGuardRejection(ctx context.Context, spec toolSpec, session auth.Session, rawArgs json.RawMessage, status, errorCode string, started time.Time) {
	if s.audit == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	record := store.ToolCallRecord{
		AccountID:  session.Subject(),
		ClientID:   session.ClientID,
		Tool:       spec.Name,
		Scope:      spec.Scope,
		ArgsDigest: digestRawArgs(rawArgs),
		Status:     status,
		ErrorCode:  errorCode,
		DurationMS: time.Since(started).Milliseconds(),
		TraceID:    traceID(ctx),
	}
	if err := s.audit.RecordToolCall(auditCtx, record); err != nil {
		s.logger.Printf("mcp-gateway: audit tools/call %s for %s: %v", spec.Name, session.Subject(), err)
	}
}
