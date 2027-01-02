package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// githubProvider is the provider key stored in account_identities. Migration
// 036 keeps the table provider-agnostic, so no new migration is needed.
const githubProvider = "github"

func (s *Server) githubReady(w http.ResponseWriter) bool {
	if s.github != nil && s.githubStates != nil && s.loginTokens != nil && s.sessions != nil && s.users != nil && s.accounts != nil {
		return true
	}
	response.WriteJSON(w, http.StatusServiceUnavailable,
		string(apperror.CodeServiceUnavailable), "github login is not configured", nil)
	return false
}

// logGitHub logs a GitHub login failure with the request trace id so the
// http_request line and the provider error can be correlated.
func (s *Server) logGitHub(ctx context.Context, format string, args ...any) {
	traceID := ""
	if span := oteltrace.SpanContextFromContext(ctx); span.IsValid() {
		traceID = span.TraceID().String()
	}
	if traceID == "" {
		traceID = observability.TraceIDFromContext(ctx)
	}
	s.logger.Printf("github oauth trace_id=%s: "+format, append([]any{traceID}, args...)...)
}

// handleGitHubStart creates a one-time Redis transaction, sets the short-lived
// transaction cookie and returns the GitHub authorization URL as JSON (no 302).
func (s *Server) handleGitHubStart(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if !s.githubReady(w) {
		return
	}
	if err := s.validateSocialRequest(r); err != nil {
		s.writeSocialError(w, err)
		return
	}
	returnOrigin, ok := s.resolveReturnOrigin(r.URL.Query().Get("return_to"))
	if !ok {
		s.writeSocialError(w, apperror.InvalidArgument("return_to is not allowed"))
		return
	}
	state, err := github.NewState()
	if err != nil {
		s.writeSocialError(w, apperror.Internal("github login could not start"))
		return
	}
	if err := s.githubStates.PutState(r.Context(), state, github.StateData{
		ReturnOrigin: returnOrigin,
		Attribution:  s.socialSignupAttribution(r, returnOrigin),
	}, github.StateTTL); err != nil {
		s.logGitHub(r.Context(), "store state: %v", err)
		s.writeSocialError(w, apperror.ServiceUnavailable("github login is temporarily unavailable"))
		return
	}
	target, err := s.github.AuthorizeURL(state)
	if err != nil {
		s.logGitHub(r.Context(), "build authorization url: %v", err)
		s.writeSocialError(w, apperror.ServiceUnavailable("github login is temporarily unavailable"))
		return
	}
	s.setSocialTransactionCookie(w, githubProvider, state, github.StateTTL)
	s.writeSocialStart(w, target, s.now().UTC().Add(github.StateTTL))
}

// handleGitHubExchange consumes the one-time transaction bound to the browser's
// transaction cookie, exchanges the provider code, requires a verified primary
// email, resolves/creates the human account with the existing account_identities
// policy, and returns the auth JSON/session. GitHub's access token is used only
// in memory and never persisted.
func (s *Server) handleGitHubExchange(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if !s.githubReady(w) {
		return
	}
	if err := s.validateSocialRequest(r); err != nil {
		s.writeSocialError(w, err)
		return
	}
	request, invalid := decodeSocialExchange(w, r)
	if invalid != nil {
		s.writeSocialError(w, invalid)
		return
	}
	if err := s.validateSocialTransactionCookie(r, githubProvider, request.State); err != nil {
		s.writeSocialError(w, err)
		return
	}
	stateData, ok, err := s.githubStates.ConsumeState(r.Context(), request.State)
	if err != nil {
		s.logGitHub(r.Context(), "exchange: consume state: %v", err)
		s.writeSocialError(w, apperror.Internal("login state could not be consumed"))
		return
	}
	if !ok {
		s.clearSocialTransactionCookie(w, githubProvider)
		s.writeSocialError(w, apperror.Unauthenticated("login state is invalid or expired"))
		return
	}
	s.clearSocialTransactionCookie(w, githubProvider)
	if request.Error != "" {
		s.logGitHub(r.Context(), "exchange: provider returned error %q", request.Error)
		s.writeSocialError(w, apperror.InvalidArgument("access_denied"))
		return
	}

	accessToken, err := s.github.Exchange(r.Context(), request.Code)
	if err != nil {
		if errors.Is(err, github.ErrInvalidUser) {
			s.logGitHub(r.Context(), "invalid authorization code: %v", err)
			s.writeSocialError(w, apperror.InvalidArgument("invalid_request"))
			return
		}
		s.logGitHub(r.Context(), "token exchange: %v", err)
		s.writeSocialError(w, apperror.ServiceUnavailable("github_unavailable"))
		return
	}
	user, err := s.github.User(r.Context(), accessToken)
	if err != nil {
		switch {
		case errors.Is(err, github.ErrEmailUnverified):
			s.logGitHub(r.Context(), "rejected github account without a verified primary email")
			s.writeSocialError(w, apperror.Unauthenticated("email_unverified"))
		case errors.Is(err, github.ErrInvalidUser):
			s.logGitHub(r.Context(), "invalid github user response: %v", err)
			s.writeSocialError(w, apperror.Unauthenticated("invalid_token"))
		default:
			s.logGitHub(r.Context(), "fetch user: %v", err)
			s.writeSocialError(w, apperror.ServiceUnavailable("github_unavailable"))
		}
		return
	}

	accountID, err := s.resolveSocialAccount(signupattr.WithContext(r.Context(), stateData.Attribution), socialIdentity{
		Provider: githubProvider,
		Subject:  user.Subject,
		Email:    user.Email,
		Name:     user.Name,
		Picture:  user.Picture,
	})
	if err != nil {
		if errors.Is(err, errSocialEmailDomainBlocked) {
			s.logGitHub(r.Context(), "blocked registration domain for github subject %q", user.Subject)
			s.writeSocialError(w, apperror.InvalidArgument("email_domain_blocked"))
			return
		}
		if errors.Is(err, errSocialAccountLinked) || errors.Is(err, errSocialAccountKind) {
			s.logGitHub(r.Context(), "account conflict for github subject %q: %v", user.Subject, err)
			s.writeSocialError(w, apperror.Forbidden("account_conflict"))
			return
		}
		s.logGitHub(r.Context(), "resolve account: %v", err)
		s.writeSocialError(w, apperror.Internal("login_failed"))
		return
	}

	payload, err := s.issueSocialLogin(r.Context(), accountID, githubProvider, clientIP(r), stateData.ReturnOrigin)
	if err != nil {
		s.logGitHub(r.Context(), "issue login for %s: %v", accountID, err)
		s.writeSocialError(w, apperror.Internal("login_failed"))
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.logGitHub(r.Context(), "login payload could not set session cookie for %s", accountID)
		s.writeSocialError(w, apperror.Internal("login session could not be issued"))
		return
	}
	response.WriteOK(w, json.RawMessage(payload))
}
