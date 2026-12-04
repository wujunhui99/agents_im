package ctxuser

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
)

// UserIDClaim is a custom (non-registered) claim. go-zero's jwt middleware strips
// the registered claims (sub/jti/iat/exp/...) from the request context, so the
// user id is mirrored here under a non-registered key to survive into handlers.
const UserIDClaim = "user_id"

// PublicUserIDClaim carries the external hum_... id next to the internal
// UserIDClaim. Tokens issued before issue #704 have no uid claim; PublicUserID
// then falls back to the internal id so handlers never see an empty value.
const PublicUserIDClaim = "public_user_id"

// AccountTypeClaim carries the logical account kind (human/agent) next to the
// JWT `typ` claim. Tokens issued before issue #704 have no typ; AccountType
// then falls back to human.
const AccountTypeClaim = "account_type"

const (
	AccountTypeHuman = string(sharemodel.AccountKindHuman)
	AccountTypeAgent = string(sharemodel.AccountKindAgent)
)

func UserID(ctx context.Context) (string, error) {
	return stringClaim(ctx, UserIDClaim)
}

// PublicUserID returns the external id for the authenticated account. When the
// token predates the uid claim it returns the internal id, which every service
// still accepts during the 180-day compatibility window.
func PublicUserID(ctx context.Context) (string, error) {
	if ctx != nil {
		if raw, ok := ctx.Value(PublicUserIDClaim).(string); ok && strings.TrimSpace(raw) != "" {
			return strings.TrimSpace(raw), nil
		}
	}
	return UserID(ctx)
}

// AccountType returns the authenticated account kind: "human" or "agent".
// Missing/empty claims (legacy tokens) default to human.
func AccountType(ctx context.Context) string {
	if ctx != nil {
		if raw, ok := ctx.Value(AccountTypeClaim).(string); ok {
			switch strings.TrimSpace(raw) {
			case AccountTypeAgent:
				return AccountTypeAgent
			case AccountTypeHuman:
				return AccountTypeHuman
			}
		}
	}
	return AccountTypeHuman
}

// IsAgent reports whether the authenticated account is an agent.
func IsAgent(ctx context.Context) bool {
	return AccountType(ctx) == AccountTypeAgent
}

func stringClaim(ctx context.Context, claim string) (string, error) {
	if ctx == nil {
		return "", apperror.Unauthenticated("authenticated user is required")
	}

	value := ctx.Value(claim)
	var raw string
	switch v := value.(type) {
	case string:
		raw = v
	case json.Number:
		raw = v.String()
	case float64:
		if math.Trunc(v) == v {
			raw = strconv.FormatInt(int64(v), 10)
		}
	}

	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", apperror.Unauthenticated("authenticated user is required")
	}
	return raw, nil
}
