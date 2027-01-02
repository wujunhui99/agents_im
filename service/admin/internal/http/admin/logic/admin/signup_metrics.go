package admin

import (
	"context"
	"errors"
	"time"

	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/types"
	"github.com/wujunhui99/agents_im/service/admin/internal/signupmetrics"
)

// defaultFunnelWindowDays matches the admin dashboard's existing 30-day daily
// signup chart. The funnel cohort is the set of real human accounts created in
// the window; later stages are cumulative for that same cohort.
const (
	defaultFunnelWindowDays = 30
	maxFunnelWindowDays     = 365
)

var errSignupMetricsNotConfigured = errors.New("signup metrics store is not configured")

// normalizeFunnelWindow applies the default and cap to the optional days query.
func normalizeFunnelWindow(days int64) int64 {
	if days <= 0 {
		return defaultFunnelWindowDays
	}
	if days > maxFunnelWindowDays {
		return maxFunnelWindowDays
	}
	return days
}

// loadUserAttributions resolves first-touch attribution for the admin user rows
// in view. It fails loudly when the read store is not wired or the query fails:
// the console must not show an account as unattributed because of a DB error.
func loadUserAttributions(ctx context.Context, svcCtx *svc.ServiceContext, users []types.AdminUser) (map[string]signupmetrics.Attribution, error) {
	if svcCtx == nil || svcCtx.SignupMetrics == nil {
		return nil, errSignupMetricsNotConfigured
	}
	refs := make([]string, 0, len(users)*2)
	seen := make(map[string]struct{}, len(users)*2)
	add := func(ref string) {
		if ref == "" {
			return
		}
		if _, ok := seen[ref]; ok {
			return
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}
	for _, user := range users {
		add(user.AccountID)
		add(user.UserID)
	}
	return svcCtx.SignupMetrics.Attributions(ctx, refs)
}

// applyUserAttributions copies the first match by public or internal id onto
// each admin user row. Unknown accounts keep empty fields (omitted in JSON).
func applyUserAttributions(users []types.AdminUser, attrs map[string]signupmetrics.Attribution) {
	for i := range users {
		attr, ok := attrs[users[i].AccountID]
		if !ok {
			attr, ok = attrs[users[i].UserID]
		}
		if !ok {
			continue
		}
		users[i].SignupOrigin = attr.SignupOrigin
		users[i].UTMSource = attr.UTMSource
		users[i].UTMMedium = attr.UTMMedium
		users[i].UTMCampaign = attr.UTMCampaign
		users[i].UTMContent = attr.UTMContent
		users[i].UTMTerm = attr.UTMTerm
		users[i].Referrer = attr.Referrer
		users[i].Internal = attr.Internal
	}
}

// adminActivationFunnel converts store rows into the dashboard contract. The
// total stages are the sum of every channel row of the same signup cohort.
func adminActivationFunnel(days int64, since time.Time, rows []signupmetrics.ChannelFunnel) types.AdminActivationFunnel {
	var signups, ownsAgent, firstMessage, mailboxClaimed, firstInbound, activated int64
	channels := make([]types.AdminActivationChannel, 0, len(rows))
	for _, row := range rows {
		signups += row.Signups
		ownsAgent += row.OwnsAgent
		firstMessage += row.FirstMessage
		mailboxClaimed += row.MailboxClaimed
		firstInbound += row.FirstInboundEmail
		activated += row.Activated
		channels = append(channels, types.AdminActivationChannel{
			SignupOrigin:      row.SignupOrigin,
			UTMSource:         row.UTMSource,
			UTMMedium:         row.UTMMedium,
			UTMCampaign:       row.UTMCampaign,
			Signups:           row.Signups,
			OwnsAgent:         row.OwnsAgent,
			FirstMessage:      row.FirstMessage,
			MailboxClaimed:    row.MailboxClaimed,
			FirstInboundEmail: row.FirstInboundEmail,
			Activated:         row.Activated,
		})
	}
	return types.AdminActivationFunnel{
		WindowDays: days,
		Since:      since.UTC().Format(time.RFC3339),
		Stages: []types.AdminActivationStage{
			{Key: "signup", Count: signups},
			{Key: "owns_agent", Count: ownsAgent},
			{Key: "first_message", Count: firstMessage},
			{Key: "mailbox_claimed", Count: mailboxClaimed},
			{Key: "first_inbound_email", Count: firstInbound},
			{Key: "activated", Count: activated},
		},
		Channels: channels,
	}
}
