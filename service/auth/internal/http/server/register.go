package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/auth/internal/http/store"
)

// Dynamic Client Registration (RFC 7591) at POST /c/auth/oauth/register.
//
// Codex / Claude / Cursor and other standard MCP clients register themselves
// before the user logs in, so a DCR client has no account_id and no Agent
// credential. Public clients (token_endpoint_auth_method=none) authenticate at
// the token endpoint with PKCE only; confidential clients receive a secret that
// is shown once and stored as a bcrypt hash in oauth_clients.client_secret_hash.
const (
	registrationClientIDPrefix     = "mcp_"
	registrationClientSecretPrefix = "mcps_"
	maxRegisteredRedirectURIs      = 10
	maxClientMetadataLength        = 512
	maxRegistrationBodyBytes       = 64 << 10
)

// registerRequest is the RFC 7591 §2 client metadata document. Unknown fields
// are ignored so clients can send extension metadata.
type registerRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
	ClientURI               string   `json:"client_uri"`
	LogoURI                 string   `json:"logo_uri"`
	SoftwareID              string   `json:"software_id"`
}

// registerResponse is the RFC 7591 §3.2.1 success body.
type registerResponse struct {
	ClientID                string   `json:"client_id"`
	ClientSecret            string   `json:"client_secret,omitempty"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientSecretExpiresAt   *int64   `json:"client_secret_expires_at,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
	ClientName              string   `json:"client_name,omitempty"`
	ClientURI               string   `json:"client_uri,omitempty"`
	LogoURI                 string   `json:"logo_uri,omitempty"`
	SoftwareID              string   `json:"software_id,omitempty"`
}

// handleRegister implements POST /c/auth/oauth/register.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRegistrationBodyBytes)
	var request registerRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeRegistrationError(w, http.StatusBadRequest, "invalid_client_metadata",
			"request body must be a JSON client metadata document")
		return
	}
	client, responseTypes, clientSecret, oauthErr := s.buildRegisteredClient(request)
	if oauthErr != nil {
		writeRegistrationError(w, oauthErr.Status, oauthErr.Code, oauthErr.Description)
		return
	}
	if err := s.store.CreateClient(r.Context(), client); err != nil {
		s.logger.Printf("oauth: create dynamic client: %v", err)
		writeRegistrationError(w, http.StatusInternalServerError, "server_error",
			"the authorization server could not persist the client registration")
		return
	}
	response := registerResponse{
		ClientID:                client.ClientID,
		ClientSecret:            clientSecret,
		ClientIDIssuedAt:        s.now().UTC().Unix(),
		RedirectURIs:            client.RedirectURIs,
		GrantTypes:              client.GrantTypes,
		ResponseTypes:           responseTypes,
		TokenEndpointAuthMethod: client.TokenEndpointAuthMethod,
		Scope:                   client.Scopes,
		ClientName:              client.ClientName,
		ClientURI:               client.ClientURI,
		LogoURI:                 client.LogoURI,
		SoftwareID:              client.SoftwareID,
	}
	if clientSecret != "" {
		// 0 means "does not expire"; the secret itself is valid until revoked.
		neverExpires := int64(0)
		response.ClientSecretExpiresAt = &neverExpires
	}
	writeOAuthJSON(w, http.StatusCreated, response)
}

// buildRegisteredClient validates the registration request and mints the
// client_id (and, for confidential clients, the one-time client_secret).
func (s *Server) buildRegisteredClient(request registerRequest) (store.Client, []string, string, *oauthError) {
	redirectURIs, oauthErr := validateRegisteredRedirectURIs(request.RedirectURIs)
	if oauthErr != nil {
		return store.Client{}, nil, "", oauthErr
	}
	if oauthErr := validateClientMetadataText(request); oauthErr != nil {
		return store.Client{}, nil, "", oauthErr
	}

	grantTypes, oauthErr := normalizeRegisteredGrantTypes(request.GrantTypes)
	if oauthErr != nil {
		return store.Client{}, nil, "", oauthErr
	}
	responseTypes, oauthErr := normalizeRegisteredResponseTypes(request.ResponseTypes)
	if oauthErr != nil {
		return store.Client{}, nil, "", oauthErr
	}
	authMethod := strings.TrimSpace(request.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = store.AuthMethodNone
	}
	switch authMethod {
	case store.AuthMethodNone, store.AuthMethodClientSecretBasic, store.AuthMethodClientSecretPost:
	default:
		return store.Client{}, nil, "", newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
			"token_endpoint_auth_method must be none, client_secret_basic or client_secret_post")
	}
	scopes, err := normalizeClientScopes(request.Scope, scope.All)
	if err != nil {
		return store.Client{}, nil, "", newOAuthError(http.StatusBadRequest, "invalid_client_metadata", err.Error())
	}

	clientID, err := s.newOpaqueToken(registrationClientIDPrefix)
	if err != nil {
		s.logger.Printf("oauth: generate dynamic client id: %v", err)
		return store.Client{}, nil, "", errServerError()
	}
	client := store.Client{
		ClientID:                clientID,
		ClientName:              strings.TrimSpace(request.ClientName),
		RedirectURIs:            redirectURIs,
		GrantTypes:              grantTypes,
		Scopes:                  scopes,
		TokenEndpointAuthMethod: authMethod,
		ClientURI:               strings.TrimSpace(request.ClientURI),
		LogoURI:                 strings.TrimSpace(request.LogoURI),
		SoftwareID:              strings.TrimSpace(request.SoftwareID),
		Source:                  store.ClientSourceDCR,
	}
	if authMethod == store.AuthMethodNone {
		return client, responseTypes, "", nil
	}
	clientSecret, err := s.newOpaqueToken(registrationClientSecretPrefix)
	if err != nil {
		s.logger.Printf("oauth: generate dynamic client secret: %v", err)
		return store.Client{}, nil, "", errServerError()
	}
	secretHash, err := bcrypt.GenerateFromPassword([]byte(clientSecret), bcrypt.DefaultCost)
	if err != nil {
		s.logger.Printf("oauth: hash dynamic client secret: %v", err)
		return store.Client{}, nil, "", errServerError()
	}
	client.ClientSecretHash = string(secretHash)
	return client, responseTypes, clientSecret, nil
}

func validateRegisteredRedirectURIs(raw []string) ([]string, *oauthError) {
	if len(raw) == 0 {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris is required")
	}
	if len(raw) > maxRegisteredRedirectURIs {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_redirect_uri",
			fmt.Sprintf("at most %d redirect_uris may be registered", maxRegisteredRedirectURIs))
	}
	redirectURIs := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, redirectURI := range raw {
		redirectURI = strings.TrimSpace(redirectURI)
		if !validRedirectURI(redirectURI) {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_redirect_uri",
				fmt.Sprintf("redirect_uri %q must use https, or http on a loopback host", redirectURI))
		}
		if _, duplicate := seen[redirectURI]; duplicate {
			continue
		}
		seen[redirectURI] = struct{}{}
		redirectURIs = append(redirectURIs, redirectURI)
	}
	return redirectURIs, nil
}

func normalizeRegisteredGrantTypes(raw []string) ([]string, *oauthError) {
	if len(raw) == 0 {
		return []string{"authorization_code"}, nil
	}
	grantTypes := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	hasAuthorizationCode := false
	for _, grantType := range raw {
		grantType = strings.TrimSpace(grantType)
		switch grantType {
		case "authorization_code":
			hasAuthorizationCode = true
		case "refresh_token":
		default:
			return nil, newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
				fmt.Sprintf("grant_type %q is not supported", grantType))
		}
		if _, duplicate := seen[grantType]; duplicate {
			continue
		}
		seen[grantType] = struct{}{}
		grantTypes = append(grantTypes, grantType)
	}
	if !hasAuthorizationCode {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
			"grant_types must include authorization_code")
	}
	return grantTypes, nil
}

func normalizeRegisteredResponseTypes(raw []string) ([]string, *oauthError) {
	if len(raw) == 0 {
		return []string{"code"}, nil
	}
	responseTypes := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, responseType := range raw {
		responseType = strings.TrimSpace(responseType)
		if responseType != "code" {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
				fmt.Sprintf("response_type %q is not supported", responseType))
		}
		if _, duplicate := seen[responseType]; duplicate {
			continue
		}
		seen[responseType] = struct{}{}
		responseTypes = append(responseTypes, responseType)
	}
	return responseTypes, nil
}

// validateClientMetadataText bounds and validates the display-only metadata.
func validateClientMetadataText(request registerRequest) *oauthError {
	for field, value := range map[string]string{
		"client_name": request.ClientName,
		"client_uri":  request.ClientURI,
		"logo_uri":    request.LogoURI,
		"software_id": request.SoftwareID,
	} {
		if len(strings.TrimSpace(value)) > maxClientMetadataLength {
			return newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
				fmt.Sprintf("%s exceeds %d characters", field, maxClientMetadataLength))
		}
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"client_uri", request.ClientURI},
		{"logo_uri", request.LogoURI},
	} {
		if !validClientMetadataURI(strings.TrimSpace(field.value)) {
			return newOAuthError(http.StatusBadRequest, "invalid_client_metadata",
				fmt.Sprintf("%s must be an absolute http(s) URI", field.name))
		}
	}
	return nil
}

func validClientMetadataURI(raw string) bool {
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}

// writeRegistrationError emits an RFC 7591 §3.2.2 error body.
func writeRegistrationError(w http.ResponseWriter, status int, code, description string) {
	body := map[string]string{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	writeOAuthJSON(w, status, body)
}
