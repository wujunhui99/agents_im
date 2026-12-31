package auth

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// HumanSessionCookieName is the browser session cookie shared by the web login
// (/auth/login) and the OAuth authorization server (/oauth/authorize).
//
// In production SSO_COOKIE_DOMAIN=agtim.io makes this an HttpOnly cookie scoped
// to the whole agtim.io site, so agtim.io and mail.agtim.io receive the same
// browser session (issue #730). When SSO_COOKIE_DOMAIN is empty (local dev,
// UAT) it remains a host-only cookie, preserving the pre-SSO behavior.
const HumanSessionCookieName = "agents_im_session"

// HumanSessionHintCookieName is a non-secret, JavaScript-readable marker set
// alongside the HttpOnly session cookie. The SPAs read it to decide whether a
// shared-session probe (/auth/session) or cross-subdomain logout sync is
// meaningful; it carries no credential.
const HumanSessionHintCookieName = "agents_im_sso"

const envSessionCookieDomain = "SSO_COOKIE_DOMAIN"

// SessionCookieDomain returns the configured shared cookie domain, normalized
// (lowercase, no leading/trailing dot). Empty means host-only.
func SessionCookieDomain() string {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(envSessionCookieDomain)))
	return strings.Trim(raw, ".")
}

// ValidateSessionCookieConfig fails fast on an invalid SSO_COOKIE_DOMAIN so a
// typo cannot silently disable shared login across subdomains.
func ValidateSessionCookieConfig() error {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(envSessionCookieDomain)))
	if raw == "" {
		return nil
	}
	domain := strings.Trim(raw, ".")
	if domain == "" || strings.ContainsAny(domain, "/: @") || strings.Contains(domain, "..") {
		return fmt.Errorf("%s=%q is not a valid cookie domain", envSessionCookieDomain, raw)
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("%s=%q is not a valid cookie domain", envSessionCookieDomain, raw)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return fmt.Errorf("%s=%q is not a valid cookie domain", envSessionCookieDomain, raw)
			}
		}
	}
	return nil
}

// SetSessionToken writes the HttpOnly human session cookie.
//
// Attributes are fixed by design (issue #704 human consent):
//   - HttpOnly: browser JS must never read the login token;
//   - Secure: the cookie is only sent over HTTPS;
//   - SameSite=Lax: top-level GET navigation to /oauth/authorize carries it,
//     cross-site subrequests/POSTs do not;
//   - Path=/ and Domain from SSO_COOKIE_DOMAIN (agtim.io in production), so the
//     same cookie is shared by /auth on agtim.io and mail.agtim.io (both route
//     to the same api-gateway) and by /oauth/authorize. Without the env var it
//     stays host-only. mcp-gateway only accepts Bearer tokens and ignores it.
//
// expiresAt is the JWT expiry. A zero value falls back to a browser-session
// cookie (the token itself still expires server-side).
func SetSessionToken(w http.ResponseWriter, token string, expiresAt time.Time) {
	token = strings.TrimSpace(token)
	if token == "" || w == nil {
		return
	}
	domain := SessionCookieDomain()
	if domain != "" {
		// Drop any legacy host-only cookie with the same name so r.Cookie() and
		// the browser cannot end up sending two different tokens.
		expireCookie(w, HumanSessionCookieName, "", false)
		expireCookie(w, HumanSessionHintCookieName, "", false)
	}
	cookie := &http.Cookie{
		Name:     HumanSessionCookieName,
		Value:    token,
		Path:     "/",
		Domain:   domain,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
	hint := &http.Cookie{
		Name:     HumanSessionHintCookieName,
		Value:    "1",
		Path:     "/",
		Domain:   domain,
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
	if !expiresAt.IsZero() {
		cookie.Expires = expiresAt.UTC()
		hint.Expires = expiresAt.UTC()
		if maxAge := int(time.Until(expiresAt).Seconds()); maxAge > 0 {
			cookie.MaxAge = maxAge
			hint.MaxAge = maxAge
		}
	}
	http.SetCookie(w, cookie)
	http.SetCookie(w, hint)
}

// ClearSessionToken expires the human session cookie and its SSO hint, for
// both the shared-domain and legacy host-only variants.
func ClearSessionToken(w http.ResponseWriter) {
	if w == nil {
		return
	}
	domain := SessionCookieDomain()
	// Always drop the legacy host-only variant.
	expireCookie(w, HumanSessionCookieName, "", true)
	expireCookie(w, HumanSessionHintCookieName, "", false)
	if domain != "" {
		expireCookie(w, HumanSessionCookieName, domain, true)
		expireCookie(w, HumanSessionHintCookieName, domain, false)
	}
}

func expireCookie(w http.ResponseWriter, name, domain string, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		Domain:   domain,
		HttpOnly: httpOnly,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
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
