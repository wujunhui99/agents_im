package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

// secureEqualString compares fixed-size digests in constant time so the token
// comparison neither short-circuits nor exposes the expected token length.
func secureEqualString(got, want string) bool {
	gotDigest := sha256.Sum256([]byte(got))
	wantDigest := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gotDigest[:], wantDigest[:]) == 1
}

// requireInternalToken enforces Authorization: Bearer <internal token> with a
// constant-time comparison. Missing or malformed credentials are 401.
func (a *API) requireInternalToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="subscription-internal"`)
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		token = strings.TrimSpace(token)
		if token == "" || a.internalToken == "" || !secureEqualString(token, a.internalToken) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="subscription-internal"`)
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		next(w, r)
	}
}
