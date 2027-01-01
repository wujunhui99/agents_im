// Package gateway wires the stateless MCP server: OAuth bearer auth, per-tool
// scope, per (agent, tool) rate limiting and the tools/call audit trail.
package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel/trace"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/oauthmeta"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/config"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/ratelimit"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/store"
)

// Server is the MCP gateway HTTP surface.
type Server struct {
	cfg      config.Config
	backend  backend.Backend
	mail     backend.MailBackend
	mailOrgs backend.OrgBackend
	feedback backend.FeedbackBackend
	audit    AuditRecorder
	limiter  *ratelimit.Limiter
	auth     *auth.Validator
	logger   *log.Logger

	// toolSpecs is the (read-only after startup) registry used by the HTTP
	// guard to resolve the required scope of a tools/call before the SDK parses
	// it. Tool registration fills it in New.
	toolSpecs map[string]toolSpec

	mcpServer *mcp.Server
	listeners ListenerStore
	hub       *InboxHub
	mailOnly  bool
}

// AuditRecorder persists one tools/call row. *store.Postgres implements it.
type AuditRecorder interface {
	RecordToolCall(ctx context.Context, record store.ToolCallRecord) error
}

// Options bundles the injected dependencies (tests pass fakes).
type Options struct {
	// Listeners persists per-session listen prefs; nil disables listen tools.
	Config  config.Config
	Backend backend.Backend
	// Mail is the mailbox service port; nil disables mail tools at call time.
	Mail backend.MailBackend
	// MailOrgs is the organizations domain port used by the mail/org tools;
	// nil makes organization-backed tools fail explicitly at call time.
	MailOrgs backend.OrgBackend
	// Feedback is the admin feedback writer used by submit_feedback. It is
	// optional; when nil the tool fails explicitly instead of reporting success.
	Feedback  backend.FeedbackBackend
	Listeners ListenerStore
	Audit     AuditRecorder
	Validator *auth.Validator
	Limiter   *ratelimit.Limiter
	Logger    *log.Logger
	// MailOnly builds the Agent Mail-only surface: registerMailTools() plus
	// registerMailBillingTools(), with no IM/social/media/listener tools and no
	// listener-inbox resource. Production builds both surfaces through
	// NewSurfaces and selects by request Host.
	MailOnly bool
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
		cfg:       cfg,
		backend:   opts.Backend,
		mail:      opts.Mail,
		mailOrgs:  opts.MailOrgs,
		feedback:  opts.Feedback,
		audit:     opts.Audit,
		limiter:   limiter,
		auth:      opts.Validator,
		logger:    logger,
		toolSpecs: make(map[string]toolSpec),
		listeners: opts.Listeners,
		mailOnly:  opts.MailOnly,
	}
	serverOptions := &mcp.ServerOptions{
		Instructions: "Stateless MCP 2026-07-28 endpoint for agents_im agents. " +
			"Every request is authenticated with an OAuth 2.1 agent access token; " +
			"tools require their declared OAuth scopes where applicable and are audited.",
		// Only the stateless 2026-07-28 protocol. Older initialize-based
		// versions are rejected by the SDK before any tool runs.
		// New stateless revision plus the legacy initialize-handshake revisions
		// still used by Codex and Trae.
		SupportedProtocolVersions: []string{"2026-07-28", "2025-11-25", "2025-06-18"},
		Capabilities: &mcp.ServerCapabilities{
			Tools: &mcp.ToolCapabilities{},
		},
		Logger: slog.New(slog.NewTextHandler(logWriter{logger}, &slog.HandlerOptions{Level: slog.LevelWarn})),
		// tools/list and server/discover are static for the lifetime of a
		// deployment: let clients cache them for 5 minutes instead of the
		// protocol default (ttlMs=0 = immediately stale).
		SetCacheable: staticCacheable,
	}
	if !opts.MailOnly {
		serverOptions.Capabilities.Resources = &mcp.ResourceCapabilities{Subscribe: true}
		serverOptions.SubscribeHandler = func(ctx context.Context, req *mcp.SubscribeRequest) error {
			return s.handleResourceSubscribe(ctx, req)
		}
		serverOptions.UnsubscribeHandler = func(ctx context.Context, req *mcp.UnsubscribeRequest) error {
			return s.handleResourceUnsubscribe(ctx, req)
		}
	}
	s.mcpServer = mcp.NewServer(
		&mcp.Implementation{Name: "agents-im-mcp-gateway", Version: "1.0.0"},
		serverOptions,
	)
	if opts.MailOnly {
		s.registerMailTools()
		s.registerMailBillingTools()
	} else {
		s.registerTools()
		s.hub = newInboxHub(s.mcpServer, logger)
		s.registerResources()
	}
	s.registerSupportTools()
	return s
}

// mcpHandler builds the authenticated, guarded MCP transport for this server.
func (s *Server) mcpHandler() http.Handler {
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
	// The auth middleware runs first, so unauthenticated clients never reach
	// server/discover or any tool. The guard then resolves tools/call's scope
	// and rate limit at the HTTP layer, which is what lets denials carry real
	// 403/429 status codes instead of a 200-wrapped tool error.
	return s.withAuth(s.guardToolCall(streamable))
}

// Handler returns the HTTP mux: MCP endpoint, RFC 9728 metadata and probes are
// added by main (probes) or here (MCP + metadata).
func (s *Server) Handler() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /mcp", s.mcpHandler())
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleProtectedResourceMetadata)
	s.registerMailREST(mux)
	return mux
}

// Surfaces is the combined mcp-gateway process: the full Agents IM + Agent Mail
// surface and, when Config.MailOnlyHosts is non-empty, a mail-only surface
// selected by the request Host. Both servers share the same backend, audit
// store, rate limiter and token validation policy (audience/issuer/revocation),
// so identity, scopes, quota authority and audit behavior are identical. Each
// mail-only origin gets its own RFC 9728 metadata document and 401 challenge URL.
type Surfaces struct {
	full     *Server
	mailOnly map[string]*Server
}

// NewSurfaces builds the full MCP server and, when Config.MailOnlyHosts has
// entries, the mail-only server. Host selection uses the exact host allowlist
// from config; no request header can choose a profile.
func NewSurfaces(opts Options) *Surfaces {
	if opts.Limiter == nil {
		cfg := opts.Config.Normalize()
		opts.Limiter = ratelimit.New(cfg.RateLimit.RPS, cfg.RateLimit.Burst, cfg.RateLimit.MaxBuckets)
	}
	fullOpts := opts
	fullOpts.MailOnly = false
	full := New(fullOpts)
	surfaces := &Surfaces{full: full, mailOnly: make(map[string]*Server)}
	for _, raw := range opts.Config.MailOnlyHosts {
		host := normalizeHost(raw)
		if host == "" {
			continue
		}
		if _, exists := surfaces.mailOnly[host]; exists {
			continue
		}
		mailOpts := opts
		mailOpts.MailOnly = true
		// RFC 9728: this origin is the protected resource. The OAuth audience
		// and authorization server stay Config.PublicURL / Config.IssuerURL
		// (https://agtim.io); only the metadata document and the 401 challenge
		// URL are host-specific.
		resourceOrigin := "https://" + host
		mailOpts.Config.PublicURL = resourceOrigin
		mailOpts.Validator = opts.Validator.WithHumanMailTokens().WithResourceMetadataURL(resourceOrigin + "/.well-known/oauth-protected-resource")
		surfaces.mailOnly[host] = New(mailOpts)
	}
	return surfaces
}

// Handler returns the combined HTTP mux. POST /mcp and the RFC 9728 protected
// resource metadata are host-dispatched; the Agent mail REST surface is shared.
func (s *Surfaces) Handler() *http.ServeMux {
	mux := http.NewServeMux()
	fullMCP := s.full.mcpHandler()
	if len(s.mailOnly) == 0 {
		mux.Handle("POST /mcp", fullMCP)
	} else {
		mailMCP := make(map[string]http.Handler, len(s.mailOnly))
		for host, server := range s.mailOnly {
			mailMCP[host] = server.mcpHandler()
		}
		mux.HandleFunc("POST /mcp", func(w http.ResponseWriter, r *http.Request) {
			if handler, ok := mailMCP[normalizeHost(r.Host)]; ok {
				handler.ServeHTTP(w, r)
				return
			}
			fullMCP.ServeHTTP(w, r)
		})
	}
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleProtectedResourceMetadata)
	s.full.registerMailREST(mux)
	return mux
}

// handleProtectedResourceMetadata serves the RFC 9728 document for the origin
// addressed by the request Host. Only the configured mail-only hosts use their
// own document; every other host keeps the main agtim.io document.
func (s *Surfaces) handleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if server := s.mailOnly[normalizeHost(r.Host)]; server != nil {
		server.handleProtectedResourceMetadata(w, r)
		return
	}
	s.full.handleProtectedResourceMetadata(w, r)
}

// normalizeHost lowercases a Host header or allowlist entry, strips an optional
// port and trailing dot, and returns "" when nothing usable remains.
func normalizeHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return strings.TrimSuffix(host, ".")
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
	_ = json.NewEncoder(w).Encode(s.protectedResourceMetadata())
}

// protectedResourceMetadata renders the RFC 9728 document for this server. The
// mail-only surface advertises only the mail scopes and a resource-specific
// name; the full surface keeps the main document unchanged.
func (s *Server) protectedResourceMetadata() map[string]any {
	if s.mailOnly {
		return map[string]any{
			"resource":                 s.cfg.PublicURL,
			"authorization_servers":    []string{s.cfg.IssuerURL},
			"scopes_supported":         append([]string(nil), scope.MailScopes...),
			"bearer_methods_supported": []string{"header"},
			"resource_name":            "Agent Mail MCP gateway",
		}
	}
	return oauthmeta.ProtectedResourceMetadata(s.cfg.PublicURL, s.cfg.IssuerURL)
}

// staticCacheable marks the static list/discover results cacheable for 5
// minutes. They only change on deploy, and a generic client that sees ttlMs=0
// re-fetches the tool list on every connection.
func staticCacheable(_ context.Context, _ mcp.Request, cache *mcp.Cacheable) {
	cache.TTLMs = 300_000 // 300s
	cache.CacheScope = "public"
}

// toolSpec describes one MCP tool registration.
type toolSpec struct {
	Name        string
	Title       string
	Description string
	Scope       string
	InputSchema any
	ReadOnly    bool
	Idempotent  bool
	Destructive bool
	OpenWorld   bool
}

// addTool registers one typed tool with auth/scope/rate-limit/audit. The tool
// definition (hand-written schema, annotations, scope metadata) is part of the
// contract; the handler still validates every argument so a missing/invalid
// value always surfaces as a structured INVALID_ARGUMENT instead of the SDK's
// raw JSON-Schema validator text. The audit row is written for every outcome:
// ok, error, denied and rate_limited.
func addTool[In, Out any](s *Server, spec toolSpec, handler func(context.Context, In, auth.Session) (Out, error)) {
	s.toolSpecs[spec.Name] = spec
	destructive := spec.Destructive
	openWorld := spec.OpenWorld
	tool := &mcp.Tool{
		Name:        spec.Name,
		Description: spec.Description,
		InputSchema: spec.InputSchema,
		Annotations: &mcp.ToolAnnotations{
			Title:           spec.Title,
			ReadOnlyHint:    spec.ReadOnly,
			IdempotentHint:  spec.Idempotent,
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
		},
	}
	// Scope is not an MCP annotation; expose it in _meta so a client can
	// pre-check its token before calling. A tool with no required scope (the
	// authenticated-agent-only submit_feedback) omits the key entirely.
	if spec.Scope != "" {
		tool.Meta = mcp.Meta{"agents_im/scope": spec.Scope}
	}
	if outputSchema, err := jsonschema.ForType(reflect.TypeFor[Out](), nil); err == nil {
		tool.OutputSchema = outputSchema
	} else {
		s.logger.Printf("mcp-gateway: tool %s output schema: %v", spec.Name, err)
	}

	s.mcpServer.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		session, ok := auth.SessionFrom(ctx)
		if !ok {
			return toolErrorResult(ctx, apperror.Unauthenticated("authenticated agent is required")), nil
		}
		started := time.Now()
		status := store.StatusOK
		errorCode := ""
		var in In
		defer func() {
			s.recordToolCall(ctx, spec, session, in, status, errorCode, time.Since(started))
		}()

		guarded := guardStateFrom(ctx)
		if !guarded.ScopeChecked && !session.HasScope(spec.Scope) {
			status = store.StatusDenied
			errorCode = "insufficient_scope"
			return insufficientScopeResult(ctx, spec.Scope), nil
		}
		// The HTTP guard already consumed a rate-limit token for a single
		// tools/call; only transports it could not pre-parse (e.g. a batch) fall
		// through to the in-handler bucket.
		if !guarded.RateChecked && !s.limiter.Allow(session.Subject(), spec.Name) {
			status = store.StatusRateLimited
			errorCode = "rate_limited"
			return toolErrorResult(ctx, apperror.RateLimited("too many calls for this tool; retry later")), nil
		}

		if raw := req.Params.Arguments; len(raw) > 0 {
			if err := json.Unmarshal(raw, &in); err != nil {
				status = store.StatusError
				errorCode = string(apperror.CodeInvalidArgument)
				return toolErrorResult(ctx, apperror.InvalidArgument("arguments must be a JSON object")), nil
			}
		}
		output, err := handler(contextWithMCPProtocolVersion(ctx, req), in, session)
		if err != nil {
			status = store.StatusError
			errorCode = errorCodeOf(err)
			return toolErrorResult(ctx, err), nil
		}
		raw, err := json.Marshal(output)
		if err != nil {
			status = store.StatusError
			errorCode = string(apperror.CodeInternal)
			return toolErrorResult(ctx, apperror.Internal("failed to encode tool output")), nil
		}
		return toolResult(ctx, raw), nil
	})
}

// toolResult is a successful tool response: the JSON output is carried both as
// structuredContent and as the legacy text content, and _meta.trace_id lets a
// client correlate the call with the server logs/trace.
func toolResult(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(raw)}},
		StructuredContent: raw,
		Meta:              mcp.Meta{"trace_id": responseTraceID(ctx)},
	}
}

// toolErrorResult is an MCP tool error (isError=true) with the stable text form
// "CODE: message" for pre-existing clients plus structuredContent.error
// {code,message,field} and _meta.trace_id.
func toolErrorResult(ctx context.Context, err error) *mcp.CallToolResult {
	var appErr *apperror.Error
	if !errors.As(err, &appErr) {
		// Keep the underlying text for a non-domain failure (the pre-existing
		// SDK behaviour exposed it); the code is still INTERNAL and the response
		// carries a trace id.
		appErr = apperror.Internal(err.Error())
	}
	payload := map[string]any{
		"code":    string(appErr.Code),
		"message": appErr.Message,
	}
	if appErr.Field != "" {
		payload["field"] = appErr.Field
	}
	structured, marshalErr := json.Marshal(map[string]any{"error": payload})
	if marshalErr != nil {
		structured = []byte(`{"error":{"code":"INTERNAL","message":"internal server error"}}`)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: appErr.Error()}},
		StructuredContent: json.RawMessage(structured),
		IsError:           true,
		Meta:              mcp.Meta{"trace_id": responseTraceID(ctx)},
	}
}

// insufficientScopeResult is the in-handler fallback for a missing scope. The
// normal single tools/call path is rejected by the HTTP guard with 403; this
// keeps a structured, non-401 error for transports the guard cannot pre-parse.
func insufficientScopeResult(ctx context.Context, scopeValue string) *mcp.CallToolResult {
	message := "token does not grant " + scopeValue
	structured, err := json.Marshal(map[string]any{"error": map[string]any{
		"code":    "insufficient_scope",
		"message": message,
		"scope":   scopeValue,
	}})
	if err != nil {
		structured = []byte(`{"error":{"code":"insufficient_scope"}}`)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: "insufficient_scope: " + message}},
		StructuredContent: json.RawMessage(structured),
		IsError:           true,
		Meta:              mcp.Meta{"trace_id": responseTraceID(ctx)},
	}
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
		AccountID:  session.Subject(),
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
		s.logger.Printf("mcp-gateway: audit tools/call %s for %s: %v", spec.Name, session.Subject(), err)
	}
}

// digestRawArgs hashes the raw JSON arguments (guard path, before the typed
// unmarshal) with the same rule as digestArgs: never store message bodies.
func digestRawArgs(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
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

// responseTraceID always yields an id: the request's OTel trace when tracing is
// installed, otherwise a random per-response id so an error report still has a
// correlation key.
func responseTraceID(ctx context.Context) string {
	if id := traceID(ctx); id != "" {
		return id
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(buf[:])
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
