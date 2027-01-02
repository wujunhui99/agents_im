package model

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// SignupAttributionModel persists the first-touch attribution of a new human
// account in the same transaction as the account row itself. The row is
// immutable: on conflict (a retried or raced insert) the existing first touch
// is kept.
type SignupAttributionModel interface {
	Insert(ctx context.Context, session sqlx.Session, accountID string, attr signupattr.Attribution) error
}

type signupAttributionModel struct{}

// NewSignupAttributionModel builds the attribution writer.
func NewSignupAttributionModel() SignupAttributionModel {
	return signupAttributionModel{}
}

func (signupAttributionModel) Insert(ctx context.Context, session sqlx.Session, accountID string, attr signupattr.Attribution) error {
	if session == nil {
		return errors.New("signup attribution requires an account transaction session")
	}
	attr = attr.Normalize()
	_, err := session.ExecCtx(ctx, `
insert into account_signup_attribution
  (account_id, signup_origin, utm_source, utm_medium, utm_campaign, utm_content, utm_term, referrer)
values ($1, $2, $3, $4, $5, $6, $7, $8)
on conflict (account_id) do nothing`,
		accountID,
		attr.SignupOrigin,
		attr.UTMSource,
		attr.UTMMedium,
		attr.UTMCampaign,
		attr.UTMContent,
		attr.UTMTerm,
		attr.Referrer,
	)
	return err
}
