package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// logGoogle logs a Google login failure with the request trace id so the
// http_request line and the provider error can be correlated.
func (s *Server) logGoogle(ctx context.Context, format string, args ...any) {
	traceID := ""
	if span := oteltrace.SpanContextFromContext(ctx); span.IsValid() {
		traceID = span.TraceID().String()
	}
	if traceID == "" {
		traceID = observability.TraceIDFromContext(ctx)
	}
	s.logger.Printf("google oauth trace_id=%s: "+format, append([]any{traceID}, args...)...)
}

// googleProvider is the provider key stored in account_identities.
const googleProvider = "google"

// authData mirrors the /auth/login/with-email-code JSON payload field-for-field so the SPA can
// persist a social-login session with the same code path as password login.
type authData struct {
	UserID        string `json:"user_id"`
	Identifier    string `json:"identifier,optional"`
	Email         string `json:"email,optional"`
	DisplayName   string `json:"display_name,optional"`
	Name          string `json:"name,optional"`
	Gender        string `json:"gender,optional"`
	BirthDate     string `json:"birth_date,optional"`
	Region        string `json:"region,optional"`
	AccountType   string `json:"account_type,optional"`
	AvatarMediaID string `json:"avatar_media_id,optional"`
	AvatarURL     string `json:"avatar_url,optional"`
	Token         string `json:"token"`
	ExpiresAt     string `json:"expires_at"`
	// ReturnOrigin is only populated by the social login exchange; it lets the
	// SPA completion page return to the origin that started the login (for
	// example mail.agtim.io) after the shared SSO cookie is issued.
	ReturnOrigin string `json:"return_origin,optional"`
}

func (s *Server) googleReady(w http.ResponseWriter) bool {
	if s.google != nil && s.googleStates != nil && s.loginTokens != nil && s.sessions != nil && s.users != nil && s.accounts != nil {
		return true
	}
	response.WriteJSON(w, http.StatusServiceUnavailable,
		string(apperror.CodeServiceUnavailable), "google login is not configured", nil)
	return false
}

// handleGoogleStart creates a one-time Redis transaction (state + nonce + PKCE
// verifier + validated return origin), sets a short-lived HttpOnly transaction
// cookie and returns the provider authorization URL as JSON (no 302). The
// provider redirects the browser back to the SPA completion page.
func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if !s.googleReady(w) {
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
	state, err := google.NewState()
	if err != nil {
		s.writeSocialError(w, apperror.Internal("google login could not start"))
		return
	}
	nonce, err := google.NewNonce()
	if err != nil {
		s.writeSocialError(w, apperror.Internal("google login could not start"))
		return
	}
	verifier, challenge, err := google.NewPKCE()
	if err != nil {
		s.writeSocialError(w, apperror.Internal("google login could not start"))
		return
	}
	if err := s.googleStates.PutState(r.Context(), state, google.LoginState{
		Nonce:        nonce,
		CodeVerifier: verifier,
		ReturnOrigin: returnOrigin,
		Attribution:  s.socialSignupAttribution(r, returnOrigin),
	}, google.StateTTL); err != nil {
		// Keep the internal error in the log (trace_id ties it to the response)
		// but classify the failure for the client. A Redis outage is a different
		// problem from an unreachable OIDC provider.
		s.logGoogle(r.Context(), "start: state store unavailable (reason=state_store): %v", err)
		s.writeSocialError(w, apperror.ServiceUnavailable("google login state store is unavailable"))
		return
	}
	target, err := s.google.AuthorizationURL(r.Context(), state, nonce, challenge)
	if err != nil {
		// Discovery is the first outbound call of the flow, so this is usually
		// DNS/egress/proxy trouble rather than a Google outage. Log the wrapped
		// reason (discovery URL + network error) without the client secret.
		s.logGoogle(r.Context(), "start: provider unavailable (reason=oidc_discovery): %v", err)
		s.writeSocialError(w, apperror.ServiceUnavailable("google login provider is unavailable"))
		return
	}
	s.setSocialTransactionCookie(w, googleProvider, state, google.StateTTL)
	s.writeSocialStart(w, target, s.now().UTC().Add(google.StateTTL))
}

// handleGoogleExchange consumes the one-time transaction bound to the browser's
// transaction cookie, exchanges the provider authorization code, verifies the
// ID token (audience/issuer/expiry/nonce/PKCE), resolves or creates the human
// account with the existing account_identities policy, and returns the same
// auth JSON/session as /auth/login/with-email-code. Provider tokens are never
// persisted.
func (s *Server) handleGoogleExchange(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if !s.googleReady(w) {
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
	if err := s.validateSocialTransactionCookie(r, googleProvider, request.State); err != nil {
		s.writeSocialError(w, err)
		return
	}
	loginState, ok, err := s.googleStates.ConsumeState(r.Context(), request.State)
	if err != nil {
		s.logGoogle(r.Context(), "exchange: consume state: %v", err)
		s.writeSocialError(w, apperror.Internal("login state could not be consumed"))
		return
	}
	if !ok {
		s.clearSocialTransactionCookie(w, googleProvider)
		s.writeSocialError(w, apperror.Unauthenticated("login state is invalid or expired"))
		return
	}
	s.clearSocialTransactionCookie(w, googleProvider)
	if request.Error != "" {
		s.logGoogle(r.Context(), "exchange: provider returned error %q", request.Error)
		s.writeSocialError(w, apperror.InvalidArgument("access_denied"))
		return
	}

	claims, err := s.google.Exchange(r.Context(), request.Code, loginState.CodeVerifier, loginState.Nonce)
	if err != nil {
		switch {
		case errors.Is(err, google.ErrEmailUnverified):
			s.logGoogle(r.Context(), "rejected unverified google email")
			s.writeSocialError(w, apperror.Unauthenticated("email_unverified"))
		case errors.Is(err, google.ErrInvalidIDToken):
			s.logGoogle(r.Context(), "invalid id token: %v", err)
			s.writeSocialError(w, apperror.Unauthenticated("invalid_token"))
		default:
			s.logGoogle(r.Context(), "token exchange: %v", err)
			s.writeSocialError(w, apperror.ServiceUnavailable("google_unavailable"))
		}
		return
	}

	accountID, err := s.resolveSocialAccount(signupattr.WithContext(r.Context(), loginState.Attribution), socialIdentity{
		Provider: googleProvider,
		Subject:  claims.Subject,
		Email:    claims.Email,
		Name:     claims.Name,
		Picture:  claims.Picture,
	})
	if err != nil {
		if errors.Is(err, errSocialEmailDomainBlocked) {
			s.logGoogle(r.Context(), "blocked registration domain for google subject %q", claims.Subject)
			s.writeSocialError(w, apperror.InvalidArgument("email_domain_blocked"))
			return
		}
		if errors.Is(err, errSocialAccountLinked) || errors.Is(err, errSocialAccountKind) {
			s.logGoogle(r.Context(), "account conflict for google subject %q: %v", claims.Subject, err)
			s.writeSocialError(w, apperror.Forbidden("account_conflict"))
			return
		}
		s.logGoogle(r.Context(), "resolve account: %v", err)
		s.writeSocialError(w, apperror.Internal("login_failed"))
		return
	}

	payload, err := s.issueSocialLogin(r.Context(), accountID, googleProvider, clientIP(r), loginState.ReturnOrigin)
	if err != nil {
		s.logGoogle(r.Context(), "issue login for %s: %v", accountID, err)
		s.writeSocialError(w, apperror.Internal("login_failed"))
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.logGoogle(r.Context(), "login payload could not set session cookie for %s", accountID)
		s.writeSocialError(w, apperror.Internal("login session could not be issued"))
		return
	}
	response.WriteOK(w, json.RawMessage(payload))
}

// googleCompleteURL returns the configured SPA completion page.
func (s *Server) googleCompleteURL() (string, error) {
	raw := s.cfg.Google.CompleteURL
	if raw == "" {
		raw = s.cfg.Google.RedirectURL
	}
	if raw == "" {
		return "", errors.New("google complete url is invalid")
	}
	return raw, nil
}
