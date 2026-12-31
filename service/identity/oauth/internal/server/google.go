package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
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

// googleStateCookie binds the browser that started the flow to the callback.
// The Redis state is still the source of truth and is consumed exactly once.
const googleStateCookie = "agtim_google_state"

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
}

func (s *Server) googleReady(w http.ResponseWriter) bool {
	if s.google != nil && s.googleStates != nil && s.loginTokens != nil && s.sessions != nil && s.users != nil && s.accounts != nil {
		return true
	}
	response.WriteJSON(w, http.StatusServiceUnavailable,
		string(apperror.CodeServiceUnavailable), "google login is not configured", nil)
	return false
}

// handleGoogleStart creates a one-time Redis state (state + nonce + PKCE
// verifier) and redirects the browser to Google's consent screen.
func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	returnOrigin, ok := s.resolveReturnOrigin(r.URL.Query().Get("return_to"))
	if !ok {
		s.writeGoogleError(w, apperror.InvalidArgument("return_to is not allowed"))
		return
	}
	state, err := google.NewState()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	nonce, err := google.NewNonce()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	verifier, challenge, err := google.NewPKCE()
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login could not start"))
		return
	}
	if err := s.googleStates.PutState(r.Context(), state, google.LoginState{
		Nonce:        nonce,
		CodeVerifier: verifier,
		ReturnOrigin: returnOrigin,
	}, google.StateTTL); err != nil {
		// Keep the internal error in the log (trace_id ties it to the response)
		// but classify the failure for the client. A Redis outage is a different
		// problem from an unreachable OIDC provider.
		s.logGoogle(r.Context(), "start: state store unavailable (reason=state_store): %v", err)
		s.writeGoogleError(w, apperror.ServiceUnavailable("google login state store is unavailable"))
		return
	}
	target, err := s.google.AuthorizationURL(r.Context(), state, nonce, challenge)
	if err != nil {
		// Discovery is the first outbound call of the flow, so this is usually
		// DNS/egress/proxy trouble rather than a Google outage. Log the wrapped
		// reason (discovery URL + network error) without the client secret.
		s.logGoogle(r.Context(), "start: provider unavailable (reason=oidc_discovery): %v", err)
		s.writeGoogleError(w, apperror.ServiceUnavailable("google login provider is unavailable"))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Value:    state,
		Path:     "/auth/google",
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   int(google.StateTTL.Seconds()),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, target, http.StatusFound)
}

// handleGoogleCallback consumes the state, exchanges the code, verifies the ID
// token, resolves/creates the human account, then hands a 60-second one-time
// code to the SPA. The JWT never appears in a URL.
func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	query := r.URL.Query()
	if query.Get("error") != "" {
		returnOrigin := s.consumeGoogleReturnOrigin(r, query.Get("state"))
		s.clearGoogleStateCookie(w, r)
		s.redirectGoogleError(w, r, "access_denied", returnOrigin)
		return
	}
	code := strings.TrimSpace(query.Get("code"))
	state := strings.TrimSpace(query.Get("state"))
	if code == "" || state == "" || len(code) > 512 || len(state) > 512 {
		s.redirectGoogleError(w, r, "invalid_request", "")
		return
	}
	cookie, err := r.Cookie(googleStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		s.redirectGoogleError(w, r, "invalid_state", "")
		return
	}
	loginState, ok, err := s.googleStates.ConsumeState(r.Context(), state)
	if err != nil {
		s.logger.Printf("google oauth: consume state: %v", err)
		s.redirectGoogleError(w, r, "server_error", "")
		return
	}
	if !ok {
		s.redirectGoogleError(w, r, "invalid_state", "")
		return
	}
	s.clearGoogleStateCookie(w, r)
	returnOrigin := loginState.ReturnOrigin

	claims, err := s.google.Exchange(r.Context(), code, loginState.CodeVerifier, loginState.Nonce)
	if err != nil {
		switch {
		case errors.Is(err, google.ErrEmailUnverified):
			s.logger.Printf("google oauth: rejected unverified google email")
			s.redirectGoogleError(w, r, "email_unverified", returnOrigin)
		case errors.Is(err, google.ErrInvalidIDToken):
			s.logger.Printf("google oauth: invalid id token: %v", err)
			s.redirectGoogleError(w, r, "invalid_token", returnOrigin)
		default:
			s.logger.Printf("google oauth: token exchange: %v", err)
			s.redirectGoogleError(w, r, "google_unavailable", returnOrigin)
		}
		return
	}

	accountID, err := s.resolveSocialAccount(r.Context(), socialIdentity{
		Provider: googleProvider,
		Subject:  claims.Subject,
		Email:    claims.Email,
		Name:     claims.Name,
		Picture:  claims.Picture,
	})
	if err != nil {
		if errors.Is(err, errSocialEmailDomainBlocked) {
			s.logger.Printf("google oauth: blocked registration domain for google subject %q", claims.Subject)
			s.redirectGoogleError(w, r, "email_domain_blocked", returnOrigin)
			return
		}
		if errors.Is(err, errSocialAccountLinked) || errors.Is(err, errSocialAccountKind) {
			s.logger.Printf("google oauth: account conflict for google subject %q: %v", claims.Subject, err)
			s.redirectGoogleError(w, r, "account_conflict", returnOrigin)
			return
		}
		s.logger.Printf("google oauth: resolve account: %v", err)
		s.redirectGoogleError(w, r, "login_failed", returnOrigin)
		return
	}

	payload, err := s.issueSocialLogin(r.Context(), accountID, googleProvider, clientIP(r))
	if err != nil {
		s.logger.Printf("google oauth: issue login for %s: %v", accountID, err)
		s.redirectGoogleError(w, r, "login_failed", returnOrigin)
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.logger.Printf("google oauth: login payload could not set session cookie for %s", accountID)
	}
	loginCode, err := google.NewLoginCode()
	if err != nil {
		s.redirectGoogleError(w, r, "server_error", returnOrigin)
		return
	}
	if err := s.googleStates.PutLoginCode(r.Context(), loginCode, payload, google.LoginCodeTTL); err != nil {
		s.logger.Printf("google oauth: store login code: %v", err)
		s.redirectGoogleError(w, r, "server_error", returnOrigin)
		return
	}
	target, err := s.socialCompleteURL(googleProvider, returnOrigin)
	if err != nil {
		s.logger.Printf("google oauth: complete url: %v", err)
		s.writeGoogleError(w, apperror.Internal("google login redirect is not configured"))
		return
	}
	query = target.Query()
	query.Set("code", loginCode)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// handleGoogleExchange swaps the one-time login code for the same JWT/user
// payload /auth/login/with-email-code returns. The code is consumed atomically.
func (s *Server) handleGoogleExchange(w http.ResponseWriter, r *http.Request) {
	if !s.googleReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request struct {
		Code string `json:"code"`
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		s.writeGoogleError(w, apperror.InvalidArgument("code is required"))
		return
	}
	code := strings.TrimSpace(request.Code)
	if code == "" || len(code) > 512 {
		s.writeGoogleError(w, apperror.InvalidArgument("code is required"))
		return
	}
	payload, ok, err := s.googleStates.ConsumeLoginCode(r.Context(), code)
	if err != nil {
		s.logger.Printf("google oauth: consume login code: %v", err)
		s.writeGoogleError(w, apperror.Internal("login code could not be consumed"))
		return
	}
	if !ok {
		s.writeGoogleError(w, apperror.Unauthenticated("login code is invalid or expired"))
		return
	}
	if !s.setSocialSessionCookie(w, payload) {
		s.writeGoogleError(w, apperror.Internal("login session could not be issued"))
		return
	}
	response.WriteOK(w, json.RawMessage(payload))
}

func (s *Server) writeGoogleError(w http.ResponseWriter, err error) {
	appErr := apperror.From(err)
	response.WriteJSON(w, apperror.HTTPStatus(appErr), string(appErr.Code), appErr.Message, nil)
}

func (s *Server) redirectGoogleError(w http.ResponseWriter, r *http.Request, code, returnOrigin string) {
	target, err := s.socialCompleteURL(googleProvider, returnOrigin)
	if err != nil {
		s.writeGoogleError(w, apperror.Internal("google login redirect is not configured"))
		return
	}
	query := target.Query()
	query.Set("error", code)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) googleCompleteURL() (*url.URL, error) {
	raw := strings.TrimSpace(s.cfg.Google.CompleteURL)
	if raw == "" {
		raw = strings.TrimSuffix(s.cfg.Google.RedirectURL, "/callback") + "/complete"
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() {
		return nil, errors.New("google complete url is invalid")
	}
	return parsed, nil
}

func (s *Server) clearGoogleStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookie,
		Value:    "",
		Path:     "/auth/google",
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// consumeGoogleReturnOrigin best-effort consumes the stored state on an
// authorization error so the browser returns to the same origin that started
// the login. A missing/mismatched cookie yields the default completion page.
func (s *Server) consumeGoogleReturnOrigin(r *http.Request, state string) string {
	state = strings.TrimSpace(state)
	if state == "" || len(state) > 512 {
		return ""
	}
	cookie, err := r.Cookie(googleStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		return ""
	}
	loginState, ok, err := s.googleStates.ConsumeState(r.Context(), state)
	if err != nil || !ok {
		return ""
	}
	return loginState.ReturnOrigin
}
