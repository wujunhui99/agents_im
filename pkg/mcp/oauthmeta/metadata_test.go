package oauthmeta

import "testing"

func TestAuthorizationServerMetadataAdvertisesDynamicClients(t *testing.T) {
	meta := AuthorizationServerMetadata("https://issuer.example", "https://mcp.example")

	if meta["registration_endpoint"] != "https://issuer.example/oauth/register" {
		t.Fatalf("registration_endpoint = %v", meta["registration_endpoint"])
	}
	if supported, _ := meta["client_id_metadata_document_supported"].(bool); !supported {
		t.Fatalf("client_id_metadata_document_supported = %v", meta["client_id_metadata_document_supported"])
	}
	methods, ok := meta["token_endpoint_auth_methods_supported"].([]string)
	if !ok {
		t.Fatalf("token_endpoint_auth_methods_supported = %T", meta["token_endpoint_auth_methods_supported"])
	}
	foundNone := false
	for _, method := range methods {
		if method == "none" {
			foundNone = true
		}
	}
	if !foundNone {
		t.Fatalf("token_endpoint_auth_methods_supported = %v, want none", methods)
	}
	if meta["issuer"] != "https://issuer.example" || meta["resource"] != "https://mcp.example" {
		t.Fatalf("issuer/resource = %v/%v", meta["issuer"], meta["resource"])
	}
}

func TestProtectedResourceMetadataKeepsIssuerList(t *testing.T) {
	meta := ProtectedResourceMetadata("https://mcp.example", "https://issuer.example")
	servers, ok := meta["authorization_servers"].([]string)
	if !ok || len(servers) != 1 || servers[0] != "https://issuer.example" {
		t.Fatalf("authorization_servers = %v", meta["authorization_servers"])
	}
	if meta["resource"] != "https://mcp.example" {
		t.Fatalf("resource = %v", meta["resource"])
	}
}
