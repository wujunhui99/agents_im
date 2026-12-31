package server

import (
	"encoding/json"
	"html"
	"net/http"
)

// oauthError is one RFC 6749 §5.2 error response.
type oauthError struct {
	Status      int
	Code        string
	Description string
}

func (e *oauthError) Error() string { return e.Code + ": " + e.Description }

func newOAuthError(status int, code, description string) *oauthError {
	return &oauthError{Status: status, Code: code, Description: description}
}

// Invalid-client responses must not reveal whether the client id exists.
func errInvalidClient() *oauthError {
	return newOAuthError(http.StatusUnauthorized, "invalid_client", "client authentication failed")
}

func errInvalidRequest(description string) *oauthError {
	return newOAuthError(http.StatusBadRequest, "invalid_request", description)
}

func errInvalidGrant(description string) *oauthError {
	return newOAuthError(http.StatusBadRequest, "invalid_grant", description)
}

func errInvalidScope(description string) *oauthError {
	return newOAuthError(http.StatusBadRequest, "invalid_scope", description)
}

func errUnsupportedGrant() *oauthError {
	return newOAuthError(http.StatusBadRequest, "unsupported_grant_type", "unsupported grant_type")
}

func errUnauthorizedClient(description string) *oauthError {
	return newOAuthError(http.StatusBadRequest, "unauthorized_client", description)
}

func errServerError() *oauthError {
	return newOAuthError(http.StatusInternalServerError, "server_error", "the authorization server failed to process the request")
}

// errAgentSuspended rejects token issuance for an owned Agent whose owner quota
// reconciliation set agent_owners.suspended_at.
func errAgentSuspended() *oauthError {
	return newOAuthError(http.StatusForbidden, "access_denied", "AGENT_SUSPENDED")
}

// writeOAuthJSON writes a token/error response with the RFC 6749 cache headers.
func writeOAuthJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOAuthError(w http.ResponseWriter, err *oauthError) {
	if err == nil {
		err = errServerError()
	}
	if err.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="oauth", charset="UTF-8"`)
	}
	body := map[string]string{"error": err.Code}
	if err.Description != "" {
		body["error_description"] = err.Description
	}
	writeOAuthJSON(w, err.Status, body)
}

// writeAuthorizePageError renders a plain HTML error for /c/auth/oauth/authorize. The
// endpoint must never redirect to an unvalidated redirect_uri, so validation
// failures are shown here instead of being sent back to the client.
func writeAuthorizePageError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>Authorization error</title></head>" +
		"<body><h1>Authorization error</h1><p>" + html.EscapeString(message) + "</p></body></html>"))
}
