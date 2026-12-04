// Package oauthmeta builds the RFC 8414 / RFC 9728 discovery documents.
//
// The authorization server publishes both; the MCP gateway serves the protected
// resource document on its own origin (RFC 9728 §3), so a tiny helper keeps the
// two surfaces byte-identical.
package oauthmeta

import "github.com/wujunhui99/agents_im/pkg/mcp/scope"

// AuthorizationServerMetadata is the RFC 8414 document served at
// /.well-known/oauth-authorization-server.
func AuthorizationServerMetadata(issuer, resource string) map[string]any {
	return map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/oauth/authorize",
		"token_endpoint":                        issuer + "/oauth/token",
		"registration_endpoint":                 issuer + "/oauth/register",
		"revocation_endpoint":                   issuer + "/oauth/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"client_credentials", "authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256"},
		"scopes_supported":                      scope.Sorted(),
		"resource":                              resource,
		// CIMD: a client may use an HTTPS URL as its client_id and publish its
		// metadata document there instead of registering dynamically.
		"client_id_metadata_document_supported": true,
	}
}

// ProtectedResourceMetadata is the RFC 9728 document served at
// /.well-known/oauth-protected-resource on the MCP gateway origin.
func ProtectedResourceMetadata(resource, issuer string) map[string]any {
	return map[string]any{
		"resource":                 resource,
		"authorization_servers":    []string{issuer},
		"scopes_supported":         scope.Sorted(),
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "agents_im MCP gateway",
	}
}
