package gateway

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerMailREST mounts the Agent mail REST API on the same mux as /mcp.
// Requests authenticate with the same Agent OAuth access token (same audience,
// signature, issuer, typ/agt_ checks and oauth_tokens revocation through
// auth.Validator). These routes never write mcp_tool_calls: that table audits
// MCP tools/call only. Message bodies are never logged.
func (s *Server) registerMailREST(mux *http.ServeMux) {
	const base = "/api/mail/v1"
	mux.Handle("GET "+base+"/mailboxes", s.mailREST(scope.MailRead, s.restListMailboxes))
	mux.Handle("POST "+base+"/mailboxes", s.mailREST(scope.MailWrite, s.restClaimMailbox))
	mux.Handle("GET "+base+"/domains", s.mailREST(scope.MailRead, s.restListDomains))
	mux.Handle("GET "+base+"/mailboxes/{mailbox_id}/messages", s.mailREST(scope.MailRead, s.restListInbox))
	mux.Handle("GET "+base+"/mailboxes/{mailbox_id}/messages/{message_id}", s.mailREST(scope.MailRead, s.restReadEmail))
	mux.Handle("GET "+base+"/quota", s.mailREST(scope.MailRead, s.restGetQuota))
}

type mailRESTHandler func(http.ResponseWriter, *http.Request, auth.Session)

// mailREST authenticates the bearer token, enforces the endpoint scope and a
// simple per-agent rate limit, then injects the session into the request
// context. Revocation is checked before the limiter, so a revoked token can
// never reach a handler or consume a bucket.
func (s *Server) mailREST(requiredScope string, next mailRESTHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			writeRESTError(w, apperror.Internal("authentication is not configured"))
			return
		}
		session, err := s.auth.Authenticate(r)
		if err != nil {
			var scopeErr *auth.ScopeError
			if errors.As(err, &scopeErr) {
				// The token is valid but grants no MCP scope at all: 403 with
				// insufficient_scope, never an invalid_token 401.
				w.Header().Set("WWW-Authenticate", s.auth.ScopeChallenge([]string{requiredScope}))
				writeRESTErrorCode(w, http.StatusForbidden, "insufficient_scope", scopeErr.Error(), "")
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.cfg.PublicURL+`/.well-known/oauth-protected-resource"`)
			writeRESTError(w, err)
			return
		}
		if !session.HasScope(requiredScope) {
			w.Header().Set("WWW-Authenticate", s.auth.ScopeChallenge([]string{requiredScope}))
			writeRESTErrorCode(w, http.StatusForbidden, "insufficient_scope", "token does not grant "+requiredScope, "")
			return
		}
		if s.limiter != nil {
			if allowed, retryAfter := s.limiter.AllowWithRetry(session.AgentID, "rest:mail"); !allowed {
				seconds := int(math.Ceil(retryAfter.Seconds()))
				if seconds < 1 {
					seconds = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(seconds))
				writeRESTError(w, apperror.RateLimited("too many mail API calls; retry later"))
				return
			}
		}
		next(w, r.WithContext(auth.WithSession(r.Context(), session)), session)
	})
}

type restClaimMailboxInput struct {
	Prefix string `json:"prefix"`
	Domain string `json:"domain"`
}

func (s *Server) restListMailboxes(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.listMailboxes(r.Context(), emptyInput{}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restClaimMailbox(w http.ResponseWriter, r *http.Request, session auth.Session) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in restClaimMailboxInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeRESTError(w, apperror.InvalidArgument("request body must be a JSON object with a prefix"))
		return
	}
	out, err := s.claimMailbox(r.Context(), claimMailboxInput{Prefix: in.Prefix, Domain: in.Domain}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restListDomains(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.listMailboxDomains(r.Context(), emptyInput{}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restListInbox(w http.ResponseWriter, r *http.Request, session auth.Session) {
	query := r.URL.Query()
	in := listInboxInput{
		MailboxID:  r.PathValue("mailbox_id"),
		Cursor:     query.Get("cursor"),
		UnreadOnly: false,
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			writeRESTError(w, apperror.InvalidArgumentField("limit must be an integer between 1 and 50", "limit"))
			return
		}
		limit := int32(parsed)
		in.Limit = &limit
	}
	if raw := strings.TrimSpace(query.Get("unread_only")); raw != "" {
		unread, err := strconv.ParseBool(raw)
		if err != nil {
			writeRESTError(w, apperror.InvalidArgumentField("unread_only must be a boolean", "unread_only"))
			return
		}
		in.UnreadOnly = unread
	}
	out, err := s.listInbox(r.Context(), in, session)
	if err != nil {
		writeRESTError(w, normalizeMailAccessError(err, "mailbox not found"))
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restReadEmail(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.readEmail(r.Context(), readEmailInput{
		MessageID: r.PathValue("message_id"),
		MailboxID: r.PathValue("mailbox_id"),
	}, session)
	if err != nil {
		writeRESTError(w, normalizeMailAccessError(err, "message not found"))
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restGetQuota(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.getMailboxQuota(r.Context(), emptyInput{}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

// normalizeMailAccessError hides whether a mailbox/message exists for another
// agent: an unknown id, a foreign id and a malformed mailbox_id all become the
// same 404 instead of leaking the mailbox service's distinction.
func normalizeMailAccessError(err error, message string) error {
	appErr := apperror.From(err)
	if appErr == nil {
		return err
	}
	switch appErr.Code {
	case apperror.CodeNotFound, apperror.CodeForbidden:
		return apperror.NotFound(message)
	case apperror.CodeInvalidArgument:
		if appErr.Field == "mailbox_id" {
			return apperror.NotFound(message)
		}
	}
	return err
}

// restHTTPStatus maps app errors to HTTP statuses, adding the mailbox quota
// conflict that pkg/apperror does not know about.
func restHTTPStatus(err error) int {
	appErr := apperror.From(err)
	if appErr == nil {
		return http.StatusOK
	}
	if appErr.Code == backend.CodeQuotaExceeded {
		return http.StatusConflict
	}
	return apperror.HTTPStatus(appErr)
}

func writeRESTError(w http.ResponseWriter, err error) {
	appErr := apperror.From(err)
	if appErr == nil {
		writeRESTErrorCode(w, http.StatusInternalServerError, string(apperror.CodeInternal), "internal server error", "")
		return
	}
	writeRESTErrorCode(w, restHTTPStatus(appErr), string(appErr.Code), appErr.Message, appErr.Field)
}

func writeRESTErrorCode(w http.ResponseWriter, status int, code, message, field string) {
	payload := map[string]any{"code": code, "message": message}
	if field != "" {
		payload["field"] = field
	}
	writeRESTJSON(w, status, map[string]any{"error": payload})
}

func writeRESTJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
