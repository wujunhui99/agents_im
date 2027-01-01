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
	const base = "/agent/mailbox/v1"
	mux.Handle("GET "+base+"/mailboxes", s.mailREST(scope.MailRead, s.restListMailboxes))
	mux.Handle("POST "+base+"/mailboxes", s.mailREST(scope.MailWrite, s.restClaimMailbox))
	mux.Handle("GET "+base+"/domains", s.mailREST(scope.MailRead, s.restListDomains))
	mux.Handle("GET "+base+"/mailboxes/{mailbox_id}/messages", s.mailREST(scope.MailRead, s.restListInbox))
	mux.Handle("GET "+base+"/mailboxes/{mailbox_id}/messages/{message_id}", s.mailREST(scope.MailRead, s.restReadEmail))
	mux.Handle("GET "+base+"/quota", s.mailREST(scope.MailRead, s.restGetQuota))
	mux.Handle("GET "+base+"/organizations", s.mailREST(scope.MailRead, s.restListOrganizations))
	mux.Handle("POST "+base+"/organizations", s.mailREST(scope.MailWrite, s.restCreateOrganization))
	mux.Handle("POST "+base+"/organizations/join", s.mailREST(scope.MailWrite, s.restJoinOrganization))
	mux.Handle("PUT "+base+"/mailboxes/{mailbox_id}/organization", s.mailREST(scope.MailWrite, s.restAssignMailboxOrganization))
	mux.Handle("DELETE "+base+"/mailboxes/{mailbox_id}/organization", s.mailREST(scope.MailWrite, s.restRemoveMailboxOrganization))
	mux.Handle("GET "+base+"/organizations/{org_id}/mailboxes", s.mailREST(scope.MailRead, s.restListOrganizationMailboxes))
	mux.Handle("GET "+base+"/organizations/{org_id}/mailboxes/{mailbox_id}/messages", s.mailREST(scope.MailRead, s.restListOrganizationInbox))
	mux.Handle("GET "+base+"/organizations/{org_id}/mailboxes/{mailbox_id}/messages/{message_id}", s.mailREST(scope.MailRead, s.restReadOrganizationEmail))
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
		// The Agent mail REST API stays Agent-token-only: human mail tokens are
		// accepted only on the mail-only MCP surface.
		if session.IsHuman() {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeRESTError(w, apperror.Unauthenticated("token is not an agent token"))
			return
		}
		if !session.HasScope(requiredScope) {
			w.Header().Set("WWW-Authenticate", s.auth.ScopeChallenge([]string{requiredScope}))
			writeRESTErrorCode(w, http.StatusForbidden, "insufficient_scope", "token does not grant "+requiredScope, "")
			return
		}
		if s.limiter != nil {
			if allowed, retryAfter := s.limiter.AllowWithRetry(session.Subject(), "rest:mail"); !allowed {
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

type restCreateOrganizationInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	MaxMembers  *int32 `json:"max_members"`
}

type restJoinOrganizationInput struct {
	InviteCode string `json:"invite_code"`
}

type restAssignMailboxOrganizationInput struct {
	OrgID string `json:"org_id"`
}

func decodeRESTBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeRESTError(w, apperror.InvalidArgument("request body must be a JSON object"))
		return false
	}
	return true
}

func (s *Server) restListOrganizations(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.listOrganizations(r.Context(), emptyInput{}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restCreateOrganization(w http.ResponseWriter, r *http.Request, session auth.Session) {
	var in restCreateOrganizationInput
	if !decodeRESTBody(w, r, &in) {
		return
	}
	out, err := s.createOrganization(r.Context(), createOrganizationInput{
		Name:        in.Name,
		Description: in.Description,
		MaxMembers:  in.MaxMembers,
	}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restJoinOrganization(w http.ResponseWriter, r *http.Request, session auth.Session) {
	var in restJoinOrganizationInput
	if !decodeRESTBody(w, r, &in) {
		return
	}
	out, err := s.joinOrganization(r.Context(), joinOrganizationInput{InviteCode: in.InviteCode}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restAssignMailboxOrganization(w http.ResponseWriter, r *http.Request, session auth.Session) {
	var in restAssignMailboxOrganizationInput
	if !decodeRESTBody(w, r, &in) {
		return
	}
	out, err := s.assignMailboxOrganization(r.Context(), assignMailboxOrganizationInput{
		MailboxID: r.PathValue("mailbox_id"),
		OrgID:     in.OrgID,
	}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restRemoveMailboxOrganization(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.removeMailboxOrganization(r.Context(), removeMailboxOrganizationInput{
		MailboxID: r.PathValue("mailbox_id"),
	}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restListOrganizationMailboxes(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.listOrganizationMailboxes(r.Context(), orgIDInput{OrgID: r.PathValue("org_id")}, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restListOrganizationInbox(w http.ResponseWriter, r *http.Request, session auth.Session) {
	query := r.URL.Query()
	in := listOrganizationInboxInput{
		OrgID:      r.PathValue("org_id"),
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
	out, err := s.listOrganizationInbox(r.Context(), in, session)
	if err != nil {
		writeRESTError(w, err)
		return
	}
	writeRESTJSON(w, http.StatusOK, out)
}

func (s *Server) restReadOrganizationEmail(w http.ResponseWriter, r *http.Request, session auth.Session) {
	out, err := s.readOrganizationEmail(r.Context(), readOrganizationEmailInput{
		OrgID:     r.PathValue("org_id"),
		MailboxID: r.PathValue("mailbox_id"),
		MessageID: r.PathValue("message_id"),
	}, session)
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
