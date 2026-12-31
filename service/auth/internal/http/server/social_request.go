package server

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// Social login transaction cookie names. They bind the browser that called
// start to the exchange call; Redis still stores the one-time state.
const (
	googleTransactionCookie = "agtim_google_tx"
	githubTransactionCookie = "agtim_github_tx"
)

type socialStartResponse struct {
	AuthorizationURL string `json:"authorization_url"`
	ExpiresAt        string `json:"expires_at"`
}

type socialExchangeRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
	Error string `json:"error"`
}

// setNoStore marks every response from the social login endpoints as
// non-cacheable (tokens and transaction state must never be cached).
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// isPrefetchRequest reports browser prefetch/prerender or non-XHR subresource
// requests that must not mint one-time login transactions or overwrite cookies.
func isPrefetchRequest(r *http.Request) bool {
	for _, header := range []string{"Sec-Purpose", "Purpose", "X-Purpose"} {
		value := strings.ToLower(strings.TrimSpace(r.Header.Get(header)))
		if strings.Contains(value, "prefetch") || strings.Contains(value, "prerender") {
			return true
		}
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Moz")), "prefetch") {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest"))) {
	case "", "empty", "document":
	default:
		return true
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode")), "no-cors") {
		return true
	}
	return false
}

// validateSocialRequest enforces the browser-origin guarantees on start and
// exchange: reject prefetch, require an Origin or Referer, and require every
// supplied origin to be in the exact allowlist.
func (s *Server) validateSocialRequest(r *http.Request) *apperror.Error {
	if isPrefetchRequest(r) {
		return apperror.Forbidden("prefetch requests are not allowed")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	referer := strings.TrimSpace(r.Header.Get("Referer"))
	if origin == "" && referer == "" {
		return apperror.Forbidden("origin or referer is required")
	}
	allowed := s.allowedRequestOrigins()
	if origin != "" {
		normalized, ok := normalizeOrigin(origin)
		if !ok {
			return apperror.Forbidden("origin is not allowed")
		}
		if _, ok := allowed[normalized]; !ok {
			return apperror.Forbidden("origin is not allowed")
		}
	}
	if referer != "" {
		parsed, err := url.Parse(referer)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return apperror.Forbidden("referer is not allowed")
		}
		normalized, ok := normalizeOrigin(parsed.Scheme + "://" + parsed.Host)
		if !ok {
			return apperror.Forbidden("referer is not allowed")
		}
		if _, ok := allowed[normalized]; !ok {
			return apperror.Forbidden("referer is not allowed")
		}
	}
	return nil
}

func (s *Server) writeSocialError(w http.ResponseWriter, err error) {
	appErr := apperror.From(err)
	response.WriteJSON(w, apperror.HTTPStatus(appErr), string(appErr.Code), appErr.Message, nil)
}

// writeSocialStart writes the JSON authorization_url payload (not a 302).
func (s *Server) writeSocialStart(w http.ResponseWriter, authorizationURL string, expiresAt time.Time) {
	setNoStore(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(socialStartResponse{
		AuthorizationURL: authorizationURL,
		ExpiresAt:        expiresAt.UTC().Format(time.RFC3339),
	})
}

func transactionCookieName(provider string) string {
	if provider == githubProvider {
		return githubTransactionCookie
	}
	return googleTransactionCookie
}

func transactionCookiePath(provider string) string {
	return "/c/auth/" + provider
}

func (s *Server) setSocialTransactionCookie(w http.ResponseWriter, provider, state string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     transactionCookieName(provider),
		Value:    state,
		Path:     transactionCookiePath(provider),
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   int(ttl.Seconds()),
		Expires:  s.now().UTC().Add(ttl),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSocialTransactionCookie(w http.ResponseWriter, provider string) {
	http.SetCookie(w, &http.Cookie{
		Name:     transactionCookieName(provider),
		Value:    "",
		Path:     transactionCookiePath(provider),
		Domain:   gatewayauth.SessionCookieDomain(),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// validateSocialTransactionCookie checks that the browser presents the
// transaction cookie matching the state. A mismatch fails without consuming the
// server-side state, so the legitimate browser can still complete the login.
func (s *Server) validateSocialTransactionCookie(r *http.Request, provider, state string) *apperror.Error {
	cookie, err := r.Cookie(transactionCookieName(provider))
	if err != nil || cookie == nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		return apperror.Forbidden("login transaction is invalid")
	}
	return nil
}

// decodeSocialExchange reads the JSON exchange body {code, state, error?}.
func decodeSocialExchange(w http.ResponseWriter, r *http.Request) (*socialExchangeRequest, *apperror.Error) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request socialExchangeRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		return nil, apperror.InvalidArgument("code and state are required")
	}
	request.Code = strings.TrimSpace(request.Code)
	request.State = strings.TrimSpace(request.State)
	request.Error = strings.TrimSpace(request.Error)
	if request.State == "" || len(request.State) > 512 {
		return nil, apperror.InvalidArgument("state is required")
	}
	if request.Error == "" && (request.Code == "" || len(request.Code) > 512) {
		return nil, apperror.InvalidArgument("code is required")
	}
	if len(request.Code) > 512 || len(request.Error) > 512 {
		return nil, apperror.InvalidArgument("invalid request")
	}
	return &request, nil
}
