// Package auth validates OAuth access tokens on the MCP gateway.
//
// The token is a self-contained HS256 JWT signed by the identity OAuth server.
// The gateway additionally checks the oauth_tokens row so /oauth/revoke takes
// effect immediately; MCP sessions themselves stay stateless.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// Session is the authenticated Agent behind one MCP request.
type Session struct {
	AgentID string // agt_ public id (JWT sub)
	// ActAccountID is the hum_ public id of the authorizing human (JWT
	// act.sub). Audit/attribution only: it never changes scope checks.
	ActAccountID string
	ClientID     string
	Scope        string
	TokenHash    string
}

type sessionContextKey struct{}

// WithSession stores the authenticated session in ctx for tool handlers.
func WithSession(ctx context.Context, session Session) context.Context {
	return context.WithValue(ctx, sessionContextKey{}, session)
}

// SessionFrom returns the session injected by Middleware.
func SessionFrom(ctx context.Context) (Session, bool) {
	if ctx == nil {
		return Session{}, false
	}
	session, ok := ctx.Value(sessionContextKey{}).(Session)
	return session, ok
}

// ScopeError reports an authenticated token whose granted MCP scopes are
// insufficient for the request. The HTTP middleware maps it to 403 with an
// RFC 6750 insufficient_scope challenge; it must never surface as a 401.
type ScopeError struct {
	// Required holds the scopes needed for the request, when the transport
	// layer knows them (tools/call). It may be empty for a token that grants no
	// MCP scope at all.
	Required []string
	Message  string
}

func (e *ScopeError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return "token does not grant the required MCP scope"
}

// RevocationChecker reports whether an access token hash is still active
// (not revoked, not expired). *store.Postgres implements it.
type RevocationChecker interface {
	IsAccessTokenActive(ctx context.Context, tokenHash string) (bool, error)
}

// Validator validates Bearer access tokens for the MCP endpoint.
type Validator struct {
	tokens              *token.HMACTokenManager
	audience            string
	issuer              string
	resourceMetadataURL string
	revocation          RevocationChecker
}

// New builds a Validator. revocation may be nil in unit tests; production wires
// the Postgres checker so revoked tokens fail closed.
func New(tokens *token.HMACTokenManager, audience, issuer, resourceMetadataURL string, revocation RevocationChecker) *Validator {
	return &Validator{
		tokens:              tokens,
		audience:            strings.TrimRight(audience, "/"),
		issuer:              strings.TrimRight(issuer, "/"),
		resourceMetadataURL: resourceMetadataURL,
		revocation:          revocation,
	}
}

// WithResourceMetadataURL returns a copy of v whose WWW-Authenticate challenges
// advertise resourceMetadataURL. The token audience and issuer stay the same:
// an additional public origin of the same resource (the mail-only MCP surface)
// identifies itself with its own RFC 9728 document without minting a new
// audience. A nil validator stays nil.
func (v *Validator) WithResourceMetadataURL(resourceMetadataURL string) *Validator {
	if v == nil {
		return nil
	}
	clone := *v
	clone.resourceMetadataURL = resourceMetadataURL
	return &clone
}

// Middleware authenticates POST /mcp requests. It rejects requests before the
// MCP handler sees them, so an unauthenticated client never reaches a tool.
func (v *Validator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := v.Authenticate(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			var scopeErr *ScopeError
			if errors.As(err, &scopeErr) {
				// The token is valid but cannot do what was asked: RFC 6750
				// says 403 + insufficient_scope, never a 401 invalid_token.
				w.Header().Set("WWW-Authenticate", v.scopeChallenge(scopeErr.Required))
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":             "insufficient_scope",
					"error_description": err.Error(),
				})
				return
			}
			status := http.StatusUnauthorized
			if appErr := apperror.From(err); appErr != nil && appErr.Code == apperror.CodeServiceUnavailable {
				status = http.StatusServiceUnavailable
			}
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+v.resourceMetadataURL+`"`)
			w.WriteHeader(status)
			body, _ := json.Marshal(map[string]string{
				"error":             "invalid_token",
				"error_description": err.Error(),
			})
			_, _ = w.Write(body)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithSession(r.Context(), session)))
	})
}

// ScopeChallenge renders the RFC 6750 insufficient_scope challenge for a
// missing-scope response. Exported so the MCP transport-layer guard (which knows
// the tool's required scope) emits exactly the same header.
func (v *Validator) ScopeChallenge(required []string) string {
	return v.scopeChallenge(required)
}

func (v *Validator) scopeChallenge(required []string) string {
	challenge := `Bearer error="insufficient_scope"`
	if scopes := normalizeScopes(required); scopes != "" {
		challenge += `, scope="` + scopes + `"`
	}
	return challenge + `, resource_metadata="` + v.resourceMetadataURL + `"`
}

func normalizeScopes(scopes []string) string {
	seen := make(map[string]bool, len(scopes))
	normalized := make([]string, 0, len(scopes))
	for _, value := range scopes {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		normalized = append(normalized, value)
	}
	return strings.Join(normalized, " ")
}

// Authenticate validates the bearer token end to end.
func (v *Validator) Authenticate(r *http.Request) (Session, error) {
	raw := bearerToken(r.Header.Get("Authorization"))
	if raw == "" {
		return Session{}, apperror.Unauthenticated("bearer token is required")
	}
	claims, err := v.tokens.Validate(raw)
	if err != nil {
		return Session{}, err
	}
	if claims.Kind() != "agent" {
		return Session{}, apperror.Unauthenticated("token is not an agent token")
	}
	if !publicid.IsPublicID(claims.UserID) || !strings.HasPrefix(claims.UserID, "agt_") {
		return Session{}, apperror.Unauthenticated("token subject is not an agent public id")
	}
	if strings.TrimSpace(claims.ClientID) == "" {
		return Session{}, apperror.Unauthenticated("token is missing client_id")
	}
	if v.audience != "" && claims.Audience != v.audience {
		return Session{}, apperror.Unauthenticated("token audience does not match this MCP resource")
	}
	if v.issuer != "" && claims.Issuer != "" && claims.Issuer != v.issuer {
		return Session{}, apperror.Unauthenticated("token issuer is not trusted")
	}
	if len(scope.Parse(claims.Scope)) == 0 {
		return Session{}, &ScopeError{Message: "token grants no MCP scope"}
	}
	hash := hashToken(raw)
	if v.revocation != nil {
		active, err := v.revocation.IsAccessTokenActive(r.Context(), hash)
		if err != nil {
			return Session{}, apperror.ServiceUnavailable("token revocation check is unavailable")
		}
		if !active {
			return Session{}, apperror.Unauthenticated("token is revoked or expired")
		}
	}
	return Session{
		AgentID:      claims.UserID,
		ActAccountID: claims.ActSubject,
		ClientID:     claims.ClientID,
		Scope:        claims.Scope,
		TokenHash:    hash,
	}, nil
}

// ScopeFor reports whether the session grants scopeValue.
func (s Session) HasScope(scopeValue string) bool {
	return scope.Contains(s.Scope, scopeValue)
}

// hashToken is the lookup key of oauth_tokens (SHA-256, base64url).
func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func bearerToken(header string) string {
	parts := strings.Fields(strings.TrimSpace(header))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return strings.TrimSpace(parts[1])
	}
	return ""
}
