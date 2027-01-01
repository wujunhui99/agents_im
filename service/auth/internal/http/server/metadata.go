package server

import (
	"net/url"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/mcp/oauthmeta"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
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
	return protectedResourceMetadataForHost(cfg, "")
}

// protectedResourceMetadataForHost serves the mail-only document when the
// request host or configured resource is a mail-only MCP resource host. The
// mail-only document advertises only the mail scopes and its own resource name;
// the full document is unchanged.
func protectedResourceMetadataForHost(cfg config.Config, host string) map[string]any {
	if normalized := hostnameOnly(host); normalized != "" && cfg.MailOnlyHost(normalized) {
		return mailOnlyProtectedResourceMetadata("https://"+normalized, cfg.IssuerURL)
	}
	if cfg.MailOnlyResource(cfg.ResourceURL) {
		return mailOnlyProtectedResourceMetadata(cfg.ResourceURL, cfg.IssuerURL)
	}
	return oauthmeta.ProtectedResourceMetadata(cfg.ResourceURL, cfg.IssuerURL)
}

func mailOnlyProtectedResourceMetadata(resource, issuer string) map[string]any {
	return map[string]any{
		"resource":                 resource,
		"authorization_servers":    []string{issuer},
		"scopes_supported":         append([]string(nil), scope.MailScopes...),
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Agent Mail MCP gateway",
	}
}

func hostnameOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse("//" + raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}
