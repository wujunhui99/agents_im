package handler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
)

// AuthConfig wires the credit service auth surfaces.
type AuthConfig struct {
	// JWTSecret is the shared HS256 secret used by identity-rpc/api-gateway.
	JWTSecret string
	// JWTAccessExpire is the expected token TTL; only non-positive values are
	// normalized by the shared authenticator.
	JWTAccessExpire int64
	// AdminToken is checked as X-Admin-Token on /admin/credit/*.
	AdminToken string
	// InternalToken is checked as X-Internal-Token on business endpoints.
	InternalToken string
}

type principalKey struct{}

type principal struct {
	internal    bool
	accountType string
	publicID    string
}

// Authenticator validates admin shared secrets and business JWTs/internal
// tokens. It deliberately does not touch Redis: jti revocation stays at the
// edge (api-gateway), while this service validates signature and expiry.
type Authenticator struct {
	jwt          *gatewayauth.Authenticator
	adminHash    [32]byte
	adminSet     bool
	internalHash [32]byte
	internalSet  bool
}

// NewAuthenticator builds the middleware helper.
func NewAuthenticator(cfg AuthConfig) *Authenticator {
	auth := gatewayauth.New(appconfig.JWTAuthConfig{
		AccessSecret: strings.TrimSpace(cfg.JWTSecret),
		AccessExpire: cfg.JWTAccessExpire,
	}, nil)

	authenticator := &Authenticator{jwt: auth}
	if token := strings.TrimSpace(cfg.AdminToken); token != "" {
		authenticator.adminHash = sha256.Sum256([]byte(token))
		authenticator.adminSet = true
	}
	if token := strings.TrimSpace(cfg.InternalToken); token != "" {
		authenticator.internalHash = sha256.Sum256([]byte(token))
		authenticator.internalSet = true
	}
	return authenticator
}

// Admin wraps an admin endpoint with the X-Admin-Token check.
func (a *Authenticator) Admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a == nil || !a.adminSet {
			writeError(w, r, apperror.ServiceUnavailable("admin auth is not configured"))
			return
		}
		provided := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
		if provided == "" {
			writeError(w, r, apperror.Unauthenticated("X-Admin-Token is required"))
			return
		}
		if !tokenMatches(provided, a.adminHash) {
			writeError(w, r, apperror.Unauthenticated("invalid admin token"))
			return
		}
		next(w, r)
	}
}

// Business wraps a business endpoint. X-Internal-Token is for trusted
// service-to-service callers; otherwise a Bearer JWT issued by identity-rpc is
// validated with the shared secret.
func (a *Authenticator) Business(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if internalToken := strings.TrimSpace(r.Header.Get("X-Internal-Token")); internalToken != "" {
			if a == nil || !a.internalSet || !tokenMatches(internalToken, a.internalHash) {
				writeError(w, r, apperror.Unauthenticated("invalid internal token"))
				return
			}
			ctx := context.WithValue(r.Context(), principalKey{}, principal{internal: true})
			next(w, r.WithContext(ctx))
			return
		}

		if a == nil || a.jwt == nil {
			writeError(w, r, apperror.ServiceUnavailable("business auth is not configured"))
			return
		}
		claims, err := a.jwt.AuthenticateRequest(r, false)
		if err != nil {
			writeError(w, r, err)
			return
		}
		publicID := strings.TrimSpace(claims.PublicUserID)
		if publicID == "" {
			publicID = strings.TrimSpace(claims.UserID)
		}
		ctx := gatewayauth.WithClaims(r.Context(), claims)
		ctx = context.WithValue(ctx, principalKey{}, principal{
			accountType: claims.Kind(),
			publicID:    publicID,
		})
		next(w, r.WithContext(ctx))
	}
}

// AuthorizeOwner enforces that a JWT caller only touches its own credit.
// Internal-token callers may act for any owner (user/agent/org).
func (a *Authenticator) AuthorizeOwner(ctx context.Context, ownerType, ownerID string) error {
	p, ok := ctx.Value(principalKey{}).(principal)
	if !ok {
		return apperror.Unauthenticated("authenticated user is required")
	}
	if p.internal {
		return nil
	}
	expectedType := "user"
	if p.accountType == ctxuser.AccountTypeAgent {
		expectedType = "agent"
	}
	if strings.ToLower(strings.TrimSpace(ownerType)) != expectedType ||
		strings.TrimSpace(ownerID) != p.publicID {
		return apperror.Forbidden("cannot access another owner's credit")
	}
	return nil
}

// OperatorID returns the audit operator for the request. A JWT caller is
// always attributed to its own public id (the header cannot spoof it); an
// internal-token caller or an admin call may use X-Operator-Id explicitly.
func OperatorID(r *http.Request, fallback string) string {
	headerOperator := strings.TrimSpace(r.Header.Get("X-Operator-Id"))
	if p, ok := r.Context().Value(principalKey{}).(principal); ok {
		if p.internal {
			if headerOperator != "" {
				return headerOperator
			}
			return "internal"
		}
		if p.publicID != "" {
			return p.publicID
		}
	}
	if headerOperator != "" {
		return headerOperator
	}
	return fallback
}

func tokenMatches(provided string, expected [32]byte) bool {
	providedHash := sha256.Sum256([]byte(provided))
	return subtle.ConstantTimeCompare(providedHash[:], expected[:]) == 1
}
