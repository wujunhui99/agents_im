// Package gateway wires the stateless MCP server: OAuth bearer auth, per-tool
// scope, per (agent, tool) rate limiting and the tools/call audit trail.
package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel/trace"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/oauthmeta"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/ratelimit"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

// Server is the MCP gateway HTTP surface.
type Server struct {
	cfg     config.Config
	backend backend.Backend
	audit   AuditRecorder
	limiter *ratelimit.Limiter
	auth    *auth.Validator
	logger  *log.Logger

	mcpServer *mcp.Server
}

// AuditRecorder persists one tools/call row. *store.Postgres implements it.
type AuditRecorder interface {
	RecordToolCall(ctx context.Context, record store.ToolCallRecord) error
}

// Options bundles the injected dependencies (tests pass fakes).
type Options struct {
	Config    config.Config
	Backend   backend.Backend
	Audit     AuditRecorder
	Validator *auth.Validator
	Limiter   *ratelimit.Limiter
	Logger    *log.Logger
}

// New builds the MCP server and registers every P1 tool.
func New(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	cfg := opts.Config.Normalize()
	limiter := opts.Limiter
	if limiter == nil {
		limiter = ratelimit.New(cfg.RateLimit.RPS, cfg.RateLimit.Burst, cfg.RateLimit.MaxBuckets)
	}
	s := &Server{
		cfg:     cfg,
		backend: opts.Backend,
		audit:   opts.Audit,
		limiter: limiter,
		auth:    opts.Validator,
		logger:  logger,
	}
	s.mcpServer = mcp.NewServer(
		&mcp.Implementation{Name: "agents-im-mcp-gateway", Version: "1.0.0"},
		&mcp.ServerOptions{
			Instructions: "Stateless MCP 2026-07-28 endpoint for agents_im agents. " +
				"Every request is authenticated with an OAuth 2.1 agent access token; " +
				"tools are scoped per tool and audited.",
			// Only the stateless 2026-07-28 protocol. Older initialize-based
			// versions are rejected by the SDK before any tool runs.
			// New stateless revision plus the legacy initialize-handshake revisions
			// still used by Codex, Claude Code and Trae.
			SupportedProtocolVersions: []string{"2026-07-28", "2025-11-25", "2025-06-18"},
			Capabilities:              &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
			Logger:                    slog.New(slog.NewTextHandler(logWriter{logger}, &slog.HandlerOptions{Level: slog.LevelWarn})),
		},
	)
	s.registerTools()
	return s
}

// Handler returns the HTTP mux: MCP endpoint, RFC 9728 metadata and probes are
// added by main (probes) or here (MCP + metadata).
func (s *Server) Handler() *http.ServeMux {
	mux := http.NewServeMux()
	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.mcpServer },
		&mcp.StreamableHTTPOptions{
			Stateless: true,
			// P1 returns JSON responses; request-level SSE is P2.
			JSONResponse:        true,
			MaxRequestBodyBytes: 1 << 20,
			Logger:              slog.New(slog.NewTextHandler(logWriter{s.logger}, &slog.HandlerOptions{Level: slog.LevelWarn})),
		},
	)
	// The auth middleware runs before the SDK handler, so unauthenticated
	// clients never reach server/discover or any tool.
	mux.Handle("POST /mcp", s.withAuth(streamable))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	return mux
}

// withAuth is a nil-safe wrapper so unit tests can build a server without a
// validator (they always call Authenticate explicitly in that case).
func (s *Server) withAuth(next http.Handler) http.Handler {
	if s.auth == nil {
		return next
	}
	return s.auth.Middleware(next)
}

// handleProtectedResourceMetadata serves the RFC 9728 document on the MCP
// origin (the authorization server serves the same document for testing).
func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_ = json.NewEncoder(w).Encode(oauthmeta.ProtectedResourceMetadata(s.cfg.PublicURL, s.cfg.IssuerURL))
}

// toolSpec describes one MCP tool registration.
type toolSpec struct {
	Name        string
	Description string
	Scope       string
}

// addTool registers one typed tool with auth/scope/rate-limit/audit. The audit
// row is written for every outcome: ok, error, denied and rate_limited.
func addTool[In, Out any](s *Server, spec toolSpec, handler func(context.Context, In, auth.Session) (Out, error)) {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        spec.Name,
		Description: spec.Description,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (result *mcp.CallToolResult, output Out, err error) {
		var zero Out
		session, ok := auth.SessionFrom(ctx)
		if !ok {
			return nil, zero, apperror.Unauthenticated("authenticated agent is required")
		}
		started := time.Now()
		status := store.StatusOK
		errorCode := ""
		defer func() {
			s.recordToolCall(ctx, spec, session, in, status, errorCode, time.Since(started))
		}()

		if !session.HasScope(spec.Scope) {
			status = store.StatusDenied
			errorCode = "insufficient_scope"
			return nil, zero, apperror.Forbidden("token does not grant " + spec.Scope)
		}
		if !s.limiter.Allow(session.AgentID, spec.Name) {
			status = store.StatusRateLimited
			errorCode = "rate_limited"
			return nil, zero, apperror.RateLimited("too many calls for this tool; retry later")
		}
		output, err = handler(ctx, in, session)
		if err != nil {
			status = store.StatusError
			errorCode = errorCodeOf(err)
		}
		return nil, output, err
	})
}

// recordToolCall writes the audit row. A failed insert is logged and dropped:
// the message path must not fail because the audit table is unavailable.
func (s *Server) recordToolCall(ctx context.Context, spec toolSpec, session auth.Session, args any, status, errorCode string, duration time.Duration) {
	if s.audit == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	record := store.ToolCallRecord{
		AccountID:  session.AgentID,
		ClientID:   session.ClientID,
		Tool:       spec.Name,
		Scope:      spec.Scope,
		ArgsDigest: digestArgs(args),
		Status:     status,
		ErrorCode:  errorCode,
		DurationMS: duration.Milliseconds(),
		TraceID:    traceID(ctx),
	}
	if err := s.audit.RecordToolCall(auditCtx, record); err != nil {
		s.logger.Printf("mcp-gateway: audit tools/call %s for %s: %v", spec.Name, session.AgentID, err)
	}
}

// digestArgs stores only a SHA-256 of the arguments; message bodies never land in
// the audit table.
func digestArgs(args any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func traceID(ctx context.Context) string {
	spanContext := trace.SpanContextFromContext(ctx)
	if !spanContext.IsValid() {
		return ""
	}
	return spanContext.TraceID().String()
}

func errorCodeOf(err error) string {
	if err == nil {
		return ""
	}
	return string(apperror.From(err).Code)
}

// logWriter adapts *log.Logger to io.Writer for the SDK's slog logger.
type logWriter struct{ logger *log.Logger }

func (w logWriter) Write(p []byte) (int, error) {
	if w.logger == nil {
		return len(p), nil
	}
	w.logger.Print(string(p))
	return len(p), nil
}
