package server

import (
	"github.com/wujunhui99/agents_im/pkg/mcp/oauthmeta"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/config"
)

// OAuthPaths are the mounted paths of the OAuth protocol endpoints. The merged
// auth service serves them under /c/auth/oauth/* while issuer/resource stay
// https://agtim.io, so the RFC 8414 metadata must advertise the new paths.
const (
	oauthAuthorizePath = "/c/auth/oauth/authorize"
	oauthTokenPath     = "/c/auth/oauth/token"
	oauthRegisterPath  = "/c/auth/oauth/register"
	oauthRevokePath    = "/c/auth/oauth/revoke"
)

// authorizationServerMetadata is the RFC 8414 document for this issuer with
// endpoint fields rewritten to the merged /c/auth/oauth/* routes.
func authorizationServerMetadata(cfg config.Config) map[string]any {
	meta := oauthmeta.AuthorizationServerMetadata(cfg.IssuerURL, cfg.ResourceURL)
	meta["authorization_endpoint"] = cfg.IssuerURL + oauthAuthorizePath
	meta["token_endpoint"] = cfg.IssuerURL + oauthTokenPath
	meta["registration_endpoint"] = cfg.IssuerURL + oauthRegisterPath
	meta["revocation_endpoint"] = cfg.IssuerURL + oauthRevokePath
	return meta
}

// protectedResourceMetadata is the RFC 9728 document for the MCP resource.
func protectedResourceMetadata(cfg config.Config) map[string]any {
	return oauthmeta.ProtectedResourceMetadata(cfg.ResourceURL, cfg.IssuerURL)
}
