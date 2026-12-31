// Package auth 是边缘网关共享的鉴权实现，由 api-gateway 与 msg-gateway 同时使用。
//
// 拆分后两个进程仍保持同一套会话语义：同一份 JWT 配置（各服务顶层 Auth）、
// 同一个 Redis 会话存储（pkg/middleware.SessionStore）、同一条
// 「验签 → 校验 jti 活跃会话」路径。因此一次登录换 jti 会同时让旧 token 的
// HTTP 请求（api-gateway）与 WS 连接（msg-gateway）失效。
//
// 两个入口：
//   - HTTPMiddleware：api-gateway 的 REST 中间件，替代原先 go-zero
//     rest.WithJwt + pkg/middleware.DeviceAuth 的组合；校验通过后把
//     user_id / session_id / device_type 注入 context，handler 行为不变；
//   - AuthenticateRequest：msg-gateway 的 WS 握手鉴权（Authorization header，
//     或按配置允许的 query token）。
package auth

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/middleware"
)

// Context claim keys. These are NON-registered JWT claims: the shared middleware
// mirrors the values handlers and middlewares need under the same keys the old
// go-zero jwt middleware used, so downstream code (pkg/ctxuser,
// pkg/middleware.DeviceAuthMiddleware semantics) is unchanged.
const (
	UserIDClaim       = ctxuser.UserIDClaim
	PublicUserIDClaim = ctxuser.PublicUserIDClaim
	AccountTypeClaim  = ctxuser.AccountTypeClaim
	SessionIDClaim    = "session_id"
	DeviceClaim       = "device_type"
)

// Authenticator validates JWT tokens and their active (jti) sessions.
type Authenticator struct {
	tokens   token.Manager
	sessions middleware.SessionStore
}

// New builds an Authenticator from the shared JWT config and session store.
// A nil session store disables the jti check (test/standalone wiring only).
func New(cfg config.JWTAuthConfig, sessions middleware.SessionStore) *Authenticator {
	cfg = normalizeConfig(cfg)
	return &Authenticator{
		tokens:   token.NewHMACTokenManager(cfg.AccessSecret, time.Duration(cfg.AccessExpire)*time.Second),
		sessions: sessions,
	}
}

// WithSessionStore returns a copy sharing the token manager but using store for
// jti validation. Used by the WS server option path so tests can inject a fake.
func (a *Authenticator) WithSessionStore(store middleware.SessionStore) *Authenticator {
	if a == nil {
		return New(config.DefaultJWTAuthConfig(), store)
	}
	return &Authenticator{tokens: a.tokens, sessions: store}
}

// ValidateToken verifies the token signature and expiry.
func (a *Authenticator) ValidateToken(raw string) (token.Claims, error) {
	if a == nil || a.tokens == nil {
		return token.Claims{}, apperror.Unauthenticated("token is required")
	}
	return a.tokens.Validate(raw)
}

// ValidateSession checks that jti is still the active session for (user, device).
func (a *Authenticator) ValidateSession(ctx context.Context, userID, device, jti string) error {
	if a == nil || a.sessions == nil {
		return nil
	}
	return a.sessions.Validate(ctx, userID, device, jti)
}

// Logout revokes the active browser session carried by rawToken. Only the
// currently-active token for its (user, device) can revoke that session: an
// already-stale or malformed token is a no-op so it cannot sign out a newer
// login. The jti is overwritten with a fresh random value, which invalidates
// the token everywhere (HTTP and WebSocket) through the shared session store.
func (a *Authenticator) Logout(ctx context.Context, rawToken string) error {
	if a == nil || a.sessions == nil {
		return nil
	}
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	claims, err := a.ValidateToken(rawToken)
	if err != nil {
		return nil
	}
	if err := a.ValidateSession(ctx, claims.UserID, claims.Device, claims.JTI); err != nil {
		return nil
	}
	ttl := time.Until(claims.ExpiresAt)
	if ttl <= 0 {
		ttl = time.Hour
	}
	return a.sessions.SetActive(ctx, claims.UserID, claims.Device, "revoked-"+uuid.NewString(), ttl)
}

// Authenticate validates the raw token end to end: signature/expiry, required
// user id, then the active jti session.
func (a *Authenticator) Authenticate(ctx context.Context, rawToken string) (token.Claims, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return token.Claims{}, apperror.Unauthenticated("token is required")
	}
	claims, err := a.ValidateToken(rawToken)
	if err != nil {
		return token.Claims{}, err
	}
	if strings.TrimSpace(claims.UserID) == "" {
		return token.Claims{}, apperror.Unauthenticated("authenticated user is required")
	}
	if err := a.ValidateSession(ctx, claims.UserID, claims.Device, claims.JTI); err != nil {
		return token.Claims{}, err
	}
	return claims, nil
}

// AuthenticateRequest extracts the bearer token from the Authorization header
// (and, when allowQueryToken is set, the ?token= query parameter used by
// browser-native WebSocket clients) and validates it.
func (a *Authenticator) AuthenticateRequest(r *http.Request, allowQueryToken bool) (token.Claims, error) {
	if r == nil {
		return token.Claims{}, apperror.Unauthenticated("token is required")
	}
	rawToken := BearerToken(r.Header.Get("Authorization"))
	if rawToken == "" && allowQueryToken {
		rawToken = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	return a.Authenticate(r.Context(), rawToken)
}

// HTTPMiddleware authenticates the request, then injects the claim values the
// handlers and domain middlewares read into the request context.
func (a *Authenticator) HTTPMiddleware() rest.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			claims, err := a.AuthenticateRequest(r, false)
			if err != nil {
				httpx.ErrorCtx(r.Context(), w, err)
				return
			}
			next(w, r.WithContext(WithClaims(r.Context(), claims)))
		}
	}
}

// WithClaims injects the user/device/session claims into ctx.
func WithClaims(ctx context.Context, claims token.Claims) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, UserIDClaim, claims.UserID)
	publicUserID := claims.PublicUserID
	if strings.TrimSpace(publicUserID) == "" {
		publicUserID = claims.UserID
	}
	ctx = context.WithValue(ctx, PublicUserIDClaim, publicUserID)
	ctx = context.WithValue(ctx, AccountTypeClaim, claims.Kind())
	ctx = context.WithValue(ctx, SessionIDClaim, claims.JTI)
	ctx = context.WithValue(ctx, DeviceClaim, claims.Device)
	return ctx
}

// BearerToken extracts the token from an Authorization header value.
func BearerToken(headerValue string) string {
	headerValue = strings.TrimSpace(headerValue)
	if headerValue == "" {
		return ""
	}
	parts := strings.Fields(headerValue)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return strings.TrimSpace(parts[1])
	}
	return ""
}

func normalizeConfig(auth config.JWTAuthConfig) config.JWTAuthConfig {
	defaults := config.DefaultJWTAuthConfig()
	if strings.TrimSpace(auth.AccessSecret) == "" {
		auth.AccessSecret = defaults.AccessSecret
	}
	if auth.AccessExpire <= 0 {
		auth.AccessExpire = defaults.AccessExpire
	}
	return auth
}
