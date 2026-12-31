package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/github"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// githubProvider is the provider key stored in account_identities. Migration
// 036 keeps the table provider-agnostic, so no new migration is needed.
const githubProvider = "github"

// githubStateCookie binds the browser that started the flow to the callback.
// The Redis state is still the source of truth and is consumed exactly once.
const githubStateCookie = "agtim_github_state"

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

// handleGitHubStart creates a one-time Redis state and redirects the browser to
// GitHub's authorization screen.
func (s *Server) handleGitHubStart(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	returnOrigin, ok := s.resolveReturnOrigin(r.URL.Query().Get("return_to"))
	if !ok {
		s.writeGitHubError(w, apperror.InvalidArgument("return_to is not allowed"))
		return
	}
	state, err := github.NewState()
	if err != nil {
		s.writeGitHubError(w, apperror.Internal("github login could not start"))
		return
	}
	if err := s.githubStates.PutState(r.Context(), state, github.StateData{ReturnOrigin: returnOrigin}, github.StateTTL); err != nil {
		s.logGitHub(r.Context(), "store state: %v", err)
		s.writeGitHubError(w, apperror.ServiceUnavailable("github login is temporarily unavailable"))
		return
	}
	target, err := s.github.AuthorizeURL(state)
	if err != nil {
		s.logGitHub(r.Context(), "build authorization url: %v", err)
		s.writeGitHubError(w, apperror.ServiceUnavailable("github login is temporarily unavailable"))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     githubStateCookie,
		Value:    state,
		Path:     "/auth/github",
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   int(github.StateTTL.Seconds()),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, target, http.StatusFound)
}

// handleGitHubCallback consumes the state, exchanges the code for an access
// token, requires a verified primary email, resolves/creates the human account,
// then hands a 60-second one-time code to the SPA.
func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	query := r.URL.Query()
	if query.Get("error") != "" {
		returnOrigin := s.consumeGitHubReturnOrigin(r, query.Get("state"))
		s.clearGitHubStateCookie(w, r)
		s.redirectGitHubError(w, r, "access_denied", returnOrigin)
		return
	}
	code := strings.TrimSpace(query.Get("code"))
	state := strings.TrimSpace(query.Get("state"))
	if code == "" || state == "" || len(code) > 512 || len(state) > 512 {
		s.redirectGitHubError(w, r, "invalid_request", "")
		return
	}
	cookie, err := r.Cookie(githubStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		s.redirectGitHubError(w, r, "invalid_state", "")
		return
	}
	stateData, ok, err := s.githubStates.ConsumeState(r.Context(), state)
	if err != nil {
		s.logGitHub(r.Context(), "consume state: %v", err)
		s.redirectGitHubError(w, r, "server_error", "")
		return
	}
	if !ok {
		s.redirectGitHubError(w, r, "invalid_state", "")
		return
	}
	s.clearGitHubStateCookie(w, r)
	returnOrigin := stateData.ReturnOrigin

	accessToken, err := s.github.Exchange(r.Context(), code)
	if err != nil {
		if errors.Is(err, github.ErrInvalidUser) {
			s.logGitHub(r.Context(), "invalid authorization code: %v", err)
			s.redirectGitHubError(w, r, "invalid_request", returnOrigin)
			return
		}
		s.logGitHub(r.Context(), "token exchange: %v", err)
		s.redirectGitHubError(w, r, "github_unavailable", returnOrigin)
		return
	}
	user, err := s.github.User(r.Context(), accessToken)
	if err != nil {
		switch {
		case errors.Is(err, github.ErrEmailUnverified):
			s.logGitHub(r.Context(), "rejected github account without a verified primary email")
			s.redirectGitHubError(w, r, "email_unverified", returnOrigin)
		case errors.Is(err, github.ErrInvalidUser):
			s.logGitHub(r.Context(), "invalid github user response: %v", err)
			s.redirectGitHubError(w, r, "invalid_token", returnOrigin)
		default:
			s.logGitHub(r.Context(), "fetch user: %v", err)
			s.redirectGitHubError(w, r, "github_unavailable", returnOrigin)
		}
		return
	}

	accountID, err := s.resolveSocialAccount(r.Context(), socialIdentity{
		Provider: githubProvider,
		Subject:  user.Subject,
		Email:    user.Email,
		Name:     user.Name,
		Picture:  user.Picture,
	})
	if err != nil {
		if errors.Is(err, errSocialEmailDomainBlocked) {
			s.logGitHub(r.Context(), "blocked registration domain for github subject %q", user.Subject)
			s.redirectGitHubError(w, r, "email_domain_blocked", returnOrigin)
			return
		}
		if errors.Is(err, errSocialAccountLinked) || errors.Is(err, errSocialAccountKind) {
			s.logGitHub(r.Context(), "account conflict for github subject %q: %v", user.Subject, err)
			s.redirectGitHubError(w, r, "account_conflict", returnOrigin)
			return
		}
		s.logGitHub(r.Context(), "resolve account: %v", err)
		s.redirectGitHubError(w, r, "login_failed", returnOrigin)
		return
	}

	payload, err := s.issueSocialLogin(r.Context(), accountID, githubProvider, clientIP(r))
	if err != nil {
		s.logGitHub(r.Context(), "issue login for %s: %v", accountID, err)
		s.redirectGitHubError(w, r, "login_failed", returnOrigin)
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.logGitHub(r.Context(), "login payload could not set session cookie for %s", accountID)
	}
	loginCode, err := github.NewLoginCode()
	if err != nil {
		s.redirectGitHubError(w, r, "server_error", returnOrigin)
		return
	}
	if err := s.githubStates.PutLoginCode(r.Context(), loginCode, payload, github.LoginCodeTTL); err != nil {
		s.logGitHub(r.Context(), "store login code: %v", err)
		s.redirectGitHubError(w, r, "server_error", returnOrigin)
		return
	}
	target, err := s.socialCompleteURL(githubProvider, returnOrigin)
	if err != nil || target == nil {
		s.writeGitHubError(w, apperror.Internal("github login redirect is not configured"))
		return
	}
	targetQuery := target.Query()
	targetQuery.Set("code", loginCode)
	target.RawQuery = targetQuery.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// handleGitHubExchange swaps the one-time login code for the same JWT/user
// payload /auth/login/with-email-code returns. The code is consumed atomically.
func (s *Server) handleGitHubExchange(w http.ResponseWriter, r *http.Request) {
	if !s.githubReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request struct {
		Code string `json:"code"`
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		s.writeGitHubError(w, apperror.InvalidArgument("code is required"))
		return
	}
	code := strings.TrimSpace(request.Code)
	if code == "" || len(code) > 512 {
		s.writeGitHubError(w, apperror.InvalidArgument("code is required"))
		return
	}
	payload, ok, err := s.githubStates.ConsumeLoginCode(r.Context(), code)
	if err != nil {
		s.logGitHub(r.Context(), "consume login code: %v", err)
		s.writeGitHubError(w, apperror.Internal("login code could not be consumed"))
		return
	}
	if !ok {
		s.writeGitHubError(w, apperror.Unauthenticated("login code is invalid or expired"))
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.writeGitHubError(w, apperror.Internal("login session could not be issued"))
		return
	}
	response.WriteOK(w, json.RawMessage(payload))
}

func (s *Server) writeGitHubError(w http.ResponseWriter, err error) {
	appErr := apperror.From(err)
	response.WriteJSON(w, apperror.HTTPStatus(appErr), string(appErr.Code), appErr.Message, nil)
}

func (s *Server) redirectGitHubError(w http.ResponseWriter, r *http.Request, code, returnOrigin string) {
	target, err := s.socialCompleteURL(githubProvider, returnOrigin)
	if err != nil || target == nil {
		s.writeGitHubError(w, apperror.Internal("github login redirect is not configured"))
		return
	}
	query := target.Query()
	query.Set("error", code)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) clearGitHubStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     githubStateCookie,
		Value:    "",
		Path:     "/auth/github",
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// consumeGitHubReturnOrigin best-effort consumes the stored state on an
// authorization error so the browser returns to the origin that started it.
func (s *Server) consumeGitHubReturnOrigin(r *http.Request, state string) string {
	state = strings.TrimSpace(state)
	if state == "" || len(state) > 512 {
		return ""
	}
	cookie, err := r.Cookie(githubStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		return ""
	}
	data, ok, err := s.githubStates.ConsumeState(r.Context(), state)
	if err != nil || !ok {
		return ""
	}
	return data.ReturnOrigin
}
