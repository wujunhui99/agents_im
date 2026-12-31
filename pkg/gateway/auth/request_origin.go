package auth

import (
	"net/http"
	"net/url"
	"strings"
)

// SameOriginRequest rejects browser requests whose Origin or Fetch Metadata
// identifies a cross-origin caller. Cookie-authenticated state changes such as
// POST /auth/logout rely on it in addition to SameSite=Lax cookies. Requests
// without either header (server-to-server, curl, tests) are allowed; SameSite
// already prevents browsers from attaching the cookie to cross-site POSTs.
func SameOriginRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if strings.EqualFold(origin, "null") {
			return false
		}
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Host == "" || parsed.User != nil {
			return false
		}
		if !strings.EqualFold(parsed.Host, r.Host) {
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}
