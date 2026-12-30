package auth

import (
	"net/http"
	"strings"
	"time"
)

// HumanSessionCookieName is the browser session cookie shared by the web login
// (/auth/login) and the OAuth authorization server (/oauth/authorize).
//
// It is deliberately a host-only cookie (no Domain attribute) on the canonical
// web origin (agtim.io), where both the api-gateway /auth routes and the oauth
// /oauth routes are served. Google login and any future browser login surface
// must set the same cookie through SetSessionToken so /oauth/authorize can read
// it without a second login.
const HumanSessionCookieName = "agents_im_session"

// SetSessionToken writes the HttpOnly human session cookie.
//
// Attributes are fixed by design (issue #704 human consent):
//   - HttpOnly: browser JS must never read the login token;
//   - Secure: the cookie is only sent over HTTPS;
//   - SameSite=Lax: top-level GET navigation to /oauth/authorize carries it,
//     cross-site subrequests/POSTs do not;
//   - Path=/ and no Domain: host-only, shared by /auth and /oauth on the same
//     canonical origin (issue #719 moved MCP/OAuth onto https://agtim.io;
//     mcp-gateway only accepts Bearer tokens and ignores this browser cookie).
//
// expiresAt is the JWT expiry. A zero value falls back to a browser-session
// cookie (the token itself still expires server-side).
func SetSessionToken(w http.ResponseWriter, token string, expiresAt time.Time) {
	token = strings.TrimSpace(token)
	if token == "" || w == nil {
		return
	}
	cookie := &http.Cookie{
		Name:     HumanSessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
	if !expiresAt.IsZero() {
		cookie.Expires = expiresAt.UTC()
		if maxAge := int(time.Until(expiresAt).Seconds()); maxAge > 0 {
			cookie.MaxAge = maxAge
		}
	}
	http.SetCookie(w, cookie)
}

// ClearSessionToken expires the human session cookie.
func ClearSessionToken(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     HumanSessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// SessionTokenFromRequest returns the raw human session JWT, or "" when the
// cookie is absent.
func SessionTokenFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	cookie, err := r.Cookie(HumanSessionCookieName)
	if err != nil || cookie == nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}
