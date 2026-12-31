// Package domainhttp hosts a domain service's own HTTP adapter. Domain
// services compose their moved BFF handlers behind a static route table and
// trust identity headers injected by the edge gateway (the only public ingress).
package domainhttp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	gatewayauth "github.com/wujunhui99/agents_im/pkg/gateway/auth"
	httproute "github.com/wujunhui99/agents_im/pkg/httproute"
	"github.com/wujunhui99/agents_im/pkg/auth/token"
)

// Trusted identity headers set by api-gateway after it validates the caller.
const (
	HeaderUserID       = "X-Agents-User-Id"
	HeaderPublicUserID = "X-Agents-Public-User-Id"
	HeaderAccountType  = "X-Agents-Account-Type"
	HeaderSessionID    = "X-Agents-Session-Id"
	HeaderDeviceType   = "X-Agents-Device-Type"
)

// HeadersToStrip lists every gateway-owned header a client must not spoof.
var HeadersToStrip = []string{
	HeaderUserID,
	HeaderPublicUserID,
	HeaderAccountType,
	HeaderSessionID,
	HeaderDeviceType,
}

// NewHandler compiles embedded domain route YAML and returns an HTTP handler
// that restores gateway-authenticated identity claims into the request context.
// All routes in a domain table are treated as public at this layer; the edge
// gateway enforces authentication/roles/rate limits before proxying.
func NewHandler(name string, routeYAML []byte, handlers map[string]http.HandlerFunc) (http.Handler, error) {
	cfg, err := httproute.Parse(routeYAML)
	if err != nil {
		return nil, fmt.Errorf("%s domain routes: %w", name, err)
	}
	registry := httproute.NewHandlers()
	for handlerName, fn := range handlers {
		if fn == nil {
			return nil, fmt.Errorf("%s domain handler %q is nil", name, handlerName)
		}
		if err := registry.Register(handlerName, fn); err != nil {
			return nil, fmt.Errorf("%s domain routes: %w", name, err)
		}
	}
	table, err := httproute.NewStaticTable(cfg, httproute.Options{
		Handlers: registry,
		Catalog:  httproute.NewCatalog(),
	})
	if err != nil {
		return nil, fmt.Errorf("%s domain routes: %w", name, err)
	}
	return TrustedIdentity(table), nil
}

// TrustedIdentity restores the gateway-injected claims into the request
// context so moved handlers can use ctxuser/pkginfo without re-validating the
// JWT. Missing headers simply leave the request anonymous.
func TrustedIdentity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := strings.TrimSpace(r.Header.Get(HeaderUserID))
		if userID != "" {
			claims := token.Claims{
				UserID:       userID,
				PublicUserID: strings.TrimSpace(r.Header.Get(HeaderPublicUserID)),
				AccountType:  strings.TrimSpace(r.Header.Get(HeaderAccountType)),
				JTI:          strings.TrimSpace(r.Header.Get(HeaderSessionID)),
				Device:       strings.TrimSpace(r.Header.Get(HeaderDeviceType)),
			}
			for _, header := range HeadersToStrip {
				r.Header.Del(header)
			}
			r = r.WithContext(gatewayauth.WithClaims(r.Context(), claims))
		} else {
			for _, header := range HeadersToStrip {
				r.Header.Del(header)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// StripTrustedHeaders removes gateway-owned identity headers from an incoming
// client request before routing. api-gateway runs this before authentication so
// a caller can never spoof claims by sending these headers itself.
func StripTrustedHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, header := range HeadersToStrip {
			r.Header.Del(header)
		}
		next.ServeHTTP(w, r)
	})
}

// ApplyTrustedHeaders writes the authenticated request context as the headers
// understood by domainhttp.TrustedIdentity. The edge gateway calls it when
// proxying to a domain service; it overwrites any header the client supplied.
func ApplyTrustedHeaders(header http.Header, ctx context.Context) {
	for _, name := range HeadersToStrip {
		header.Del(name)
	}
	if ctx == nil {
		return
	}
	userID, err := ctxuser.UserID(ctx)
	if err != nil || strings.TrimSpace(userID) == "" {
		return
	}
	header.Set(HeaderUserID, userID)
	if publicID, err := ctxuser.PublicUserID(ctx); err == nil && strings.TrimSpace(publicID) != "" {
		header.Set(HeaderPublicUserID, publicID)
	}
	header.Set(HeaderAccountType, ctxuser.AccountType(ctx))
	if sessionID, ok := ctx.Value("session_id").(string); ok && sessionID != "" {
		header.Set(HeaderSessionID, sessionID)
	}
	if device, ok := ctx.Value("device_type").(string); ok && device != "" {
		header.Set(HeaderDeviceType, device)
	}
}
