package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/google"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
)

// Server is the OAuth 2.1 authorization server HTTP face.
type Server struct {
	cfg    config.Config
	store  store.Store
	tokens *token.HMACTokenManager
	logger *log.Logger

	now    func() time.Time
	random io.Reader

	// Human Google login (optional). All of these are nil unless the service is
	// configured for it; handlers then answer 503 without affecting MCP OAuth.
	loginTokens  *token.HMACTokenManager
	sessions     middleware.SessionStore
	users        userclient.User
	accounts     userclient.AccountDirectory
	google       *google.Provider
	googleStates google.StateStore
}

// Option configures the optional human login surface.
type Option func(*Server)

// WithGoogle enables the /auth/google/* endpoints.
func WithGoogle(provider *google.Provider, states google.StateStore) Option {
	return func(s *Server) {
		s.google = provider
		s.googleStates = states
	}
}

// WithLoginTokens supplies the human login JWT signer (same secret as the
// gateway; TTL comes from TokenAuth.AccessExpire).
func WithLoginTokens(tokens *token.HMACTokenManager) Option {
	return func(s *Server) { s.loginTokens = tokens }
}

// WithSessions supplies the active-session store so Google-issued JWTs pass the
// same jti check as password-issued JWTs.
func WithSessions(sessions middleware.SessionStore) Option {
	return func(s *Server) { s.sessions = sessions }
}

// WithUsers supplies the identity-rpc user client used for typed account lookup,
// human account creation and profile hydration.
func WithUsers(users userclient.User, accounts userclient.AccountDirectory) Option {
	return func(s *Server) {
		s.users = users
		s.accounts = accounts
	}
}

// New builds the authorization server. cfg is normalized here so tests and main
// share the same defaults.
func New(cfg config.Config, st store.Store, tokens *token.HMACTokenManager, logger *log.Logger, opts ...Option) *Server {
	if logger == nil {
		logger = log.Default()
	}
	server := &Server{
		cfg:    cfg.Normalize(),
		store:  st,
		tokens: tokens,
		logger: logger,
		now:    time.Now,
		random: rand.Reader,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(server)
		}
	}
	return server
}

// Handler returns the HTTP mux for the OAuth endpoints plus /metrics. Probes are
// wired by main so the service owns its readiness policy.
func (s *Server) Handler(metrics http.HandlerFunc) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleAuthorizationServerMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	mux.HandleFunc("POST /oauth/token", s.handleToken)
	mux.HandleFunc("GET /oauth/authorize", s.handleAuthorizeGet)
	mux.HandleFunc("POST /oauth/authorize", s.handleAuthorizePost)
	mux.HandleFunc("POST /oauth/revoke", s.handleRevoke)
	// Human Google login (issue #704). These are browser endpoints on the same
	// issuer origin; the SPA exchange call returns the normal auth JSON envelope.
	mux.HandleFunc("GET /auth/google/start", s.handleGoogleStart)
	mux.HandleFunc("GET /auth/google/callback", s.handleGoogleCallback)
	mux.HandleFunc("POST /auth/google/exchange", s.handleGoogleExchange)
	if metrics != nil {
		mux.HandleFunc("GET /metrics", metrics)
	}
	return mux
}

// handleAuthorizationServerMetadata serves RFC 8414 metadata.
func (s *Server) handleAuthorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	writeOAuthJSON(w, http.StatusOK, authorizationServerMetadata(s.cfg))
}

// handleProtectedResourceMetadata serves RFC 9728 metadata. The MCP gateway
// serves the same document on its own origin; keeping it here too makes the
// authorization server self-describing for local testing.
func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeOAuthJSON(w, http.StatusOK, protectedResourceMetadata(s.cfg))
}

// readClientAuth extracts client credentials from HTTP Basic or the form body
// (RFC 6749 §2.3.1). Basic values are form-urlencoded before base64.
func readClientAuth(r *http.Request) (clientID, clientSecret string) {
	if id, secret, ok := r.BasicAuth(); ok {
		return decodeBasicComponent(id), decodeBasicComponent(secret)
	}
	if r.PostForm == nil {
		return "", ""
	}
	return strings.TrimSpace(r.PostForm.Get("client_id")), r.PostForm.Get("client_secret")
}

func decodeBasicComponent(raw string) string {
	if decoded, err := url.QueryUnescape(raw); err == nil {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(raw)
}

// authenticateClient validates a confidential client against agent_credentials.
func (s *Server) authenticateClient(ctx context.Context, r *http.Request) (*store.Credential, *oauthError) {
	clientID, clientSecret := readClientAuth(r)
	if clientID == "" || clientSecret == "" {
		return nil, errInvalidClient()
	}
	credential, err := s.store.FindCredential(ctx, clientID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errInvalidClient()
		}
		s.logger.Printf("oauth: find credential %q: %v", clientID, err)
		return nil, errServerError()
	}
	if credential.Revoked {
		return nil, errInvalidClient()
	}
	if bcrypt.CompareHashAndPassword([]byte(credential.SecretHash), []byte(clientSecret)) != nil {
		return nil, errInvalidClient()
	}
	return credential, nil
}

// issueAccessToken signs one OAuth access token and returns its storage row. The
// caller persists the row atomically with the grant that produced it.
func (s *Server) issueAccessToken(ctx context.Context, account *store.Account, clientID, scopes string) (string, store.Token, int64, *oauthError) {
	ttl := time.Duration(s.cfg.AccessTokenTTL) * time.Second
	raw, claims, err := s.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:  account.PublicID,
		ClientID: clientID,
		Audience: s.cfg.ResourceURL,
		Scope:    scopes,
		Issuer:   s.cfg.IssuerURL,
		Email:    account.Email,
		TTL:      ttl,
	})
	if err != nil {
		s.logger.Printf("oauth: issue access token for %q: %v", account.PublicID, err)
		return "", store.Token{}, 0, errServerError()
	}
	row := store.Token{
		TokenHash: hashOpaqueToken(raw),
		TokenType: store.TokenTypeAccess,
		AccountID: account.AccountID,
		ClientID:  clientID,
		Scope:     scopes,
		Audience:  s.cfg.ResourceURL,
		ExpiresAt: claims.ExpiresAt,
	}
	return raw, row, int64(ttl / time.Second), nil
}

// newRefreshToken mints an opaque refresh token and its storage row.
func (s *Server) newRefreshToken(account *store.Account, clientID, scopes string) (string, store.Token, *oauthError) {
	raw, err := s.newOpaqueToken("agtr_")
	if err != nil {
		s.logger.Printf("oauth: generate refresh token: %v", err)
		return "", store.Token{}, errServerError()
	}
	expiresAt := s.now().UTC().Add(time.Duration(s.cfg.RefreshTokenTTL) * time.Second)
	return raw, store.Token{
		TokenHash: hashOpaqueToken(raw),
		TokenType: store.TokenTypeRefresh,
		AccountID: account.AccountID,
		ClientID:  clientID,
		Scope:     scopes,
		Audience:  s.cfg.ResourceURL,
		ExpiresAt: expiresAt,
	}, nil
}

// newAuthorizationCode mints one one-time PKCE code.
func (s *Server) newAuthorizationCode() (string, error) {
	return s.newOpaqueToken("agco_")
}

// newOpaqueToken returns prefix + base64url(32 random bytes).
func (s *Server) newOpaqueToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(s.random, buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// scopesForClient narrows a requested scope string against the client's allowed
// scopes. An empty request means "all allowed".
func scopesForClient(requested, allowed string) (string, *oauthError) {
	if strings.TrimSpace(requested) == "" {
		return strings.TrimSpace(allowed), nil
	}
	requestedScopes := scope.Parse(requested)
	if len(requestedScopes) == 0 {
		return "", errInvalidScope("requested scope is not a registered MCP scope")
	}
	if !scope.IsSubset(strings.Join(requestedScopes, " "), allowed) {
		return "", errInvalidScope("requested scope exceeds the client's granted scopes")
	}
	return strings.Join(requestedScopes, " "), nil
}

// validRedirectURI rejects obviously unsafe redirect targets even when they are
// in the client whitelist (https everywhere, http only for loopback).
func validRedirectURI(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Fragment != "" || parsed.User != nil {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return parsed.Host != ""
	case "http":
		host := parsed.Hostname()
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	default:
		return false
	}
}
