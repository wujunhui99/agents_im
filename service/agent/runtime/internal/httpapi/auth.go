package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
)

// ServiceAuthorizer validates an internal service_agent token for
// /internal/* endpoints. The token must be minted for this exact Agent; a
// human JWT or another Agent's service token is rejected.
type ServiceAuthorizer struct {
	Manager   *token.HMACTokenManager
	AccountID string
	PublicID  string
}

// Authorize checks the Bearer token on r.
func (a *ServiceAuthorizer) Authorize(r *http.Request) error {
	if a == nil || a.Manager == nil {
		return errors.New("agent-runtime: service token auth is not configured")
	}
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return errors.New("agent-runtime: Bearer service token is required")
	}
	claims, err := a.Manager.Validate(parts[1])
	if err != nil {
		return err
	}
	if !claims.IsServiceAgent() {
		return errors.New("agent-runtime: service_agent token is required")
	}
	if a.AccountID != "" && claims.UserID != a.AccountID {
		return errors.New("agent-runtime: service token subject mismatch")
	}
	if a.PublicID != "" && claims.PublicUserID != "" && claims.PublicUserID != a.PublicID {
		return errors.New("agent-runtime: service token public id mismatch")
	}
	return nil
}
