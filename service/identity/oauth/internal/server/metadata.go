package server

import (
	"github.com/wujunhui99/agents_im/pkg/mcp/oauthmeta"
	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/config"
)

// authorizationServerMetadata is the RFC 8414 document for this issuer.
func authorizationServerMetadata(cfg config.Config) map[string]any {
	return oauthmeta.AuthorizationServerMetadata(cfg.IssuerURL, cfg.ResourceURL)
}

// protectedResourceMetadata is the RFC 9728 document for the MCP resource.
func protectedResourceMetadata(cfg config.Config) map[string]any {
	return oauthmeta.ProtectedResourceMetadata(cfg.ResourceURL, cfg.IssuerURL)
}
