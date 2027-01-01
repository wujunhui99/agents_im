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
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/github"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/google"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
)

// Server is the OAuth 2.1 authorization server HTTP face.
type Server struct {
	cfg    config.Config
	store  store.Store
	tokens *token.HMACTokenManager
	logger *log.Logger

	now           func() time.Time
	random        io.Reader
	cimd          *cimdResolver
	consentSigner *consentTokenSigner

	// Human social login (optional). All of these are nil unless the service is
	// configured for it; handlers then answer 503 without affecting MCP OAuth.
	loginTokens  *token.HMACTokenManager
	sessions     middleware.SessionStore
	users        userclient.User
	accounts     userclient.AccountDirectory
	google       *google.Provider
	googleStates google.StateStore
	github       *github.Provider
	githubStates github.StateStore
}

// Option configures the optional human login surface.
type Option func(*Server)

// WithGoogle enables the /c/auth/google/* endpoints.
func WithGoogle(provider *google.Provider, states google.StateStore) Option {
	return func(s *Server) {
		s.google = provider
		s.googleStates = states
	}
}

// WithGitHub enables the /c/auth/github/* endpoints. GitHub and Google share the
// account-linking rules but keep separate one-time state stores.
func WithGitHub(provider *github.Provider, states github.StateStore) Option {
	return func(s *Server) {
		s.github = provider
		s.githubStates = states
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

// WithUsers supplies the auth user client used for typed account lookup,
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
		cfg:           cfg.Normalize(),
		store:         st,
		tokens:        tokens,
		logger:        logger,
		now:           time.Now,
		random:        rand.Reader,
		cimd:          newCIMDResolver(),
		consentSigner: newConsentTokenSigner(cfg.TokenAuth.AccessSecret),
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
	mux.HandleFunc("POST /c/auth/oauth/token", s.handleToken)
	mux.HandleFunc("POST /c/auth/oauth/register", s.handleRegister)
	mux.HandleFunc("GET /c/auth/oauth/authorize", s.handleAuthorizeGet)
	mux.HandleFunc("POST /c/auth/oauth/authorize", s.handleAuthorizePost)
	mux.HandleFunc("POST /c/auth/oauth/revoke", s.handleRevoke)
	// Internal identity entitlement API (subscription service -> identity).
	// /internal is not routed by the public ingress; requires the distinct
	// IDENTITY_INTERNAL_TOKEN bearer secret.
	mux.HandleFunc("POST /internal/entitlements/agents", s.handleInternalPutAgentEntitlement)
	mux.HandleFunc("GET /internal/entitlements/agents", s.handleInternalGetAgentEntitlement)
	// Human social login (issue #704, clink-style SPA exchange flow). The
	// provider redirects the browser to the SPA completion page
	// (/c/auth/<provider>/complete) which POSTs the provider code to exchange.
	// There is no backend provider callback route.
	mux.HandleFunc("GET /c/auth/google/start", s.handleGoogleStart)
	mux.HandleFunc("POST /c/auth/google/exchange", s.handleGoogleExchange)
	mux.HandleFunc("GET /c/auth/github/start", s.handleGitHubStart)
	mux.HandleFunc("POST /c/auth/github/exchange", s.handleGitHubExchange)
	if metrics != nil {
		mux.HandleFunc("GET /metrics", metrics)
	}
	return mux
}

// handleAuthorizationServerMetadata serves RFC 8414 metadata.
func (s *Server) handleAuthorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	metadata := authorizationServerMetadata(s.cfg)
	// CIMD support is implemented but advertised only when explicitly enabled:
	// fetching client metadata documents from some origins (e.g. chatgpt.com)
	// is unreachable from mainland egress, and advertising it makes clients
	// prefer CIMD over DCR and fail before registration.
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("OAUTH_CIMD_ENABLED")), "true") {
		delete(metadata, "client_id_metadata_document_supported")
	}
	writeOAuthJSON(w, http.StatusOK, metadata)
}

// handleProtectedResourceMetadata serves RFC 9728 metadata. The MCP gateway
// serves the same document on its own origin; keeping it here too makes the
// authorization server self-describing for local testing.
func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	writeOAuthJSON(w, http.StatusOK, protectedResourceMetadataForHost(s.cfg, r.Host))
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

// loadClient resolves a client_id to its metadata. CIMD client_ids are HTTPS
// URLs: the document is fetched (and cached), then the resolved metadata is
// upserted so the FK-bearing code/token/consent rows can reference it.
func (s *Server) loadClient(ctx context.Context, clientID string) (*store.Client, error) {
	if isCIMDClientID(clientID) {
		client, err := s.cimd.Resolve(ctx, clientID)
		if err != nil {
			return nil, err
		}
		if err := s.store.UpsertClientMetadata(ctx, client); err != nil {
			return nil, err
		}
		return &client, nil
	}
	return s.store.FindClient(ctx, clientID)
}

// authenticateOAuthClient authenticates the client for the authorization_code
// and refresh_token grants. Public clients (DCR/CIMD with
// token_endpoint_auth_method=none) present no secret: PKCE and the code/token
// binding are the authentication. Confidential clients must present a valid
// secret (agent_credentials for source=agent, oauth_clients.client_secret_hash
// for source=dcr).
func (s *Server) authenticateOAuthClient(ctx context.Context, r *http.Request) (*store.Client, *oauthError) {
	clientID, clientSecret := readClientAuth(r)
	if clientID == "" {
		return nil, errInvalidClient()
	}
	client, err := s.loadClient(ctx, clientID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			// CIMD failures are deliberately opaque: invalid_client must not
			// reveal whether the URL exists or why it was rejected.
			s.logger.Printf("oauth: resolve client %q: %v", clientID, err)
		}
		return nil, errInvalidClient()
	}
	if client.Revoked {
		return nil, errInvalidClient()
	}
	if client.IsPublic() {
		return client, nil
	}
	if clientSecret == "" {
		return nil, errInvalidClient()
	}
	secretHash := client.ClientSecretHash
	if client.Source == store.ClientSourceAgent || secretHash == "" {
		credential, err := s.store.FindCredential(ctx, clientID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.logger.Printf("oauth: find credential %q: %v", clientID, err)
			}
			return nil, errInvalidClient()
		}
		if credential.Revoked {
			return nil, errInvalidClient()
		}
		secretHash = credential.SecretHash
	}
	if secretHash == "" || bcrypt.CompareHashAndPassword([]byte(secretHash), []byte(clientSecret)) != nil {
		return nil, errInvalidClient()
	}
	return client, nil
}

// authenticateAgentClient authenticates a pre-provisioned Agent client for the
// client_credentials grant: the secret lives in agent_credentials and
// client_credentials is only allowed for source=agent clients.
//
// Registration and rotation upsert the oauth_clients row in the same transaction
// as agent_credentials, and migration 039 backfills rows created before that.
// If an older row is still missing, it is provisioned here from the already
// authenticated credential before the client is read again: oauth_tokens.client_id
// is a foreign key, so continuing without a client would fail when the token is
// persisted. A row with source=dcr/cimd is always rejected.
func (s *Server) authenticateAgentClient(ctx context.Context, r *http.Request) (*store.Credential, *oauthError) {
	credential, oauthErr := s.authenticateClient(ctx, r)
	if oauthErr != nil {
		return nil, oauthErr
	}
	client, err := s.store.FindClient(ctx, credential.ClientID)
	if errors.Is(err, store.ErrNotFound) {
		if ensureErr := s.store.EnsureAgentClient(ctx, *credential); ensureErr != nil {
			s.logger.Printf("oauth: provision missing client %q: %v", credential.ClientID, ensureErr)
			return nil, errServerError()
		}
		client, err = s.store.FindClient(ctx, credential.ClientID)
	}
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logger.Printf("oauth: find client %q: %v", credential.ClientID, err)
		}
		return nil, errInvalidClient()
	}
	if client.Revoked || client.Source != store.ClientSourceAgent {
		return nil, errInvalidClient()
	}
	return credential, nil
}

// issueAccessToken signs one OAuth access token and returns its storage row. The
// caller persists the row atomically with the grant that produced it.
func (s *Server) issueAccessToken(ctx context.Context, account *store.Account, clientID, scopes, actAccountID string) (string, store.Token, int64, *oauthError) {
	ttl := time.Duration(s.cfg.AccessTokenTTL) * time.Second
	accountType := "agent"
	if !account.IsAgent() {
		accountType = "human"
	}
	raw, claims, err := s.tokens.IssueOAuthAccessToken(token.OAuthAccessTokenParams{
		Subject:     account.PublicID,
		ClientID:    clientID,
		Audience:    s.cfg.ResourceURL,
		Scope:       scopes,
		Issuer:      s.cfg.IssuerURL,
		Email:       account.Email,
		AccountType: accountType,
		ActSubject:  s.actPublicID(ctx, actAccountID),
		TTL:         ttl,
	})
	if err != nil {
		s.logger.Printf("oauth: issue access token for %q: %v", account.PublicID, err)
		return "", store.Token{}, 0, errServerError()
	}
	row := store.Token{
		TokenHash:    hashOpaqueToken(raw),
		TokenType:    store.TokenTypeAccess,
		AccountID:    account.AccountID,
		ActAccountID: actAccountID,
		ClientID:     clientID,
		Scope:        scopes,
		Audience:     s.cfg.ResourceURL,
		ExpiresAt:    claims.ExpiresAt,
	}
	return raw, row, int64(ttl / time.Second), nil
}

// actPublicID projects the acting human's internal account id to its hum_
// public id for the RFC 8693 `act` claim. A missing/deleted human degrades to a
// token without `act` (audit attribution is best-effort; permissions unchanged).
func (s *Server) actPublicID(ctx context.Context, actAccountID string) string {
	actAccountID = strings.TrimSpace(actAccountID)
	if actAccountID == "" {
		return ""
	}
	account, err := s.store.FindAccount(ctx, actAccountID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logger.Printf("oauth: resolve acting human %q: %v", actAccountID, err)
		}
		return ""
	}
	if !strings.HasPrefix(account.PublicID, "hum_") {
		return ""
	}
	return account.PublicID
}

// newRefreshToken mints an opaque refresh token and its storage row.
func (s *Server) newRefreshToken(account *store.Account, clientID, scopes, actAccountID string) (string, store.Token, *oauthError) {
	raw, err := s.newOpaqueToken("agtr_")
	if err != nil {
		s.logger.Printf("oauth: generate refresh token: %v", err)
		return "", store.Token{}, errServerError()
	}
	expiresAt := s.now().UTC().Add(time.Duration(s.cfg.RefreshTokenTTL) * time.Second)
	return raw, store.Token{
		TokenHash:    hashOpaqueToken(raw),
		TokenType:    store.TokenTypeRefresh,
		AccountID:    account.AccountID,
		ActAccountID: actAccountID,
		ClientID:     clientID,
		Scope:        scopes,
		Audience:     s.cfg.ResourceURL,
		ExpiresAt:    expiresAt,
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
