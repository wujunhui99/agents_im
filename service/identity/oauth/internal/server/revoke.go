package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/service/identity/oauth/internal/store"
)

// handleRevoke implements RFC 7009 token revocation. Unknown tokens and tokens
// owned by another client both return 200 so the endpoint cannot be used to
// probe token existence.
func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, errInvalidRequest("malformed form body"))
		return
	}
	credential, oauthErr := s.authenticateClient(r.Context(), r)
	if oauthErr != nil {
		writeOAuthError(w, oauthErr)
		return
	}
	raw := strings.TrimSpace(r.PostForm.Get("token"))
	if raw == "" {
		writeOAuthError(w, errInvalidRequest("token is required"))
		return
	}
	hash := hashOpaqueToken(raw)
	stored, err := s.store.FindToken(r.Context(), hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			w.WriteHeader(http.StatusOK)
			return
		}
		s.logger.Printf("oauth: find token for revoke: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	if stored.ClientID != credential.ClientID {
		w.WriteHeader(http.StatusOK)
		return
	}
	if _, err := s.store.RevokeToken(r.Context(), hash, s.now().UTC()); err != nil {
		s.logger.Printf("oauth: revoke token: %v", err)
		writeOAuthError(w, errServerError())
		return
	}
	// P1 revokes exactly the presented token (access tokens stay valid until exp;
	// refresh tokens can no longer rotate). See the design doc's "未做项".
	w.WriteHeader(http.StatusOK)
}
