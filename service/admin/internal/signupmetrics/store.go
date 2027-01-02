// Package signupmetrics is the admin console's read-only view of signup
// attribution and the human activation funnel. It reads the shared PostgreSQL
// database directly (the admin domain's same-database operational read model);
// writes belong to service/auth's signup path only.
package signupmetrics

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Attribution is the admin projection of one account's first-touch signup data.
type Attribution struct {
	SignupOrigin string
	UTMSource    string
	UTMMedium    string
	UTMCampaign  string
	UTMContent   string
	UTMTerm      string
	Referrer     string
	Internal     bool
}

// ChannelFunnel is one (origin, source, medium, campaign) cohort row.
type ChannelFunnel struct {
	SignupOrigin      string
	UTMSource         string
	UTMMedium         string
	UTMCampaign       string
	Signups           int64
	OwnsAgent         int64
	FirstMessage      int64
	MailboxClaimed    int64
	FirstInboundEmail int64
	Activated         int64
}

// Store reads signup attribution and funnel counts.
type Store struct {
	conn sqlx.SqlConn
}

// New builds the read store over the admin service's database DSN.
func New(dsn string) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("signup metrics store: DataSource is required")
	}
	return &Store{conn: postgres.New(dsn)}, nil
}

// Attributions returns attribution for accounts matching internal ids or public
// ids. Missing accounts are absent from the map; found accounts without a row
// are returned with empty attribution. The map is keyed by both ids.
func (s *Store) Attributions(ctx context.Context, refs []string) (map[string]Attribution, error) {
	if s == nil || s.conn == nil {
		return nil, errors.New("signup metrics store is not configured")
	}
	unique := make([]string, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		unique = append(unique, ref)
	}
	out := map[string]Attribution{}
	if len(unique) == 0 {
		return out, nil
	}
	var rows []struct {
		AccountID    string `db:"account_id"`
		PublicID     string `db:"public_id"`
		SignupOrigin string `db:"signup_origin"`
		UTMSource    string `db:"utm_source"`
		UTMMedium    string `db:"utm_medium"`
		UTMCampaign  string `db:"utm_campaign"`
		UTMContent   string `db:"utm_content"`
		UTMTerm      string `db:"utm_term"`
		Referrer     string `db:"referrer"`
		Internal     bool   `db:"internal"`
	}
	if err := s.conn.QueryRowsCtx(ctx, &rows, `
select a.account_id, coalesce(a.public_id, '') as public_id,
       coalesce(sa.signup_origin, '') as signup_origin,
       coalesce(sa.utm_source, '') as utm_source,
       coalesce(sa.utm_medium, '') as utm_medium,
       coalesce(sa.utm_campaign, '') as utm_campaign,
       coalesce(sa.utm_content, '') as utm_content,
       coalesce(sa.utm_term, '') as utm_term,
       coalesce(sa.referrer, '') as referrer,
       (f.account_id is not null) as internal
from accounts a
left join account_signup_attribution sa on sa.account_id = a.account_id
left join account_internal_flags f on f.account_id = a.account_id
where a.account_id = any($1::text[]) or a.public_id = any($1::text[])`, unique); err != nil {
		return nil, err
	}
	for _, row := range rows {
		value := Attribution{
			SignupOrigin: row.SignupOrigin,
			UTMSource:    row.UTMSource,
			UTMMedium:    row.UTMMedium,
			UTMCampaign:  row.UTMCampaign,
			UTMContent:   row.UTMContent,
			UTMTerm:      row.UTMTerm,
			Referrer:     row.Referrer,
			Internal:     row.Internal,
		}
		out[row.AccountID] = value
		if row.PublicID != "" {
			out[row.PublicID] = value
		}
	}
	return out, nil
}

// ActivationFunnel returns cohort funnel counts for real human accounts created
// in [since, until), grouped by attribution channel. Only account_type=1
// (user) is counted; admin (0), agent (2) and test (3) accounts, synthetic
// @test.local emails and accounts explicitly marked in account_internal_flags
// are excluded. The explicit marker is how owner-confirmed internal test
// accounts with normal-looking external emails are kept out without guessing
// from domains.
//
// Stage definitions (all cumulative for the same signup cohort):
//   - signups: human account exists in the window
//   - owns_agent: at least one agent_owners row names the account as owner
//   - first_message: at least one messages row has the account as sender
//   - mailbox_claimed: a mail.mailboxes row has the account as owner_account_id
//     (migration 059 keys mailbox ownership by the human internal account id)
//   - first_inbound_email: one of the account's mailboxes has an inbound
//     mail.mail_messages row
//   - activated: owns_agent AND (first_message OR first_inbound_email)
func (s *Store) ActivationFunnel(ctx context.Context, since, until time.Time) ([]ChannelFunnel, error) {
	if s == nil || s.conn == nil {
		return nil, errors.New("signup metrics store is not configured")
	}
	var rows []struct {
		SignupOrigin      string `db:"signup_origin"`
		UTMSource         string `db:"utm_source"`
		UTMMedium         string `db:"utm_medium"`
		UTMCampaign       string `db:"utm_campaign"`
		Signups           int64  `db:"signups"`
		OwnsAgent         int64  `db:"owns_agent"`
		FirstMessage      int64  `db:"first_message"`
		MailboxClaimed    int64  `db:"mailbox_claimed"`
		FirstInboundEmail int64  `db:"first_inbound_email"`
		Activated         int64  `db:"activated"`
	}
	if err := s.conn.QueryRowsCtx(ctx, &rows, `
with cohort as (
  select a.account_id,
         coalesce(sa.signup_origin, '') as signup_origin,
         coalesce(sa.utm_source, '') as utm_source,
         coalesce(sa.utm_medium, '') as utm_medium,
         coalesce(sa.utm_campaign, '') as utm_campaign
  from accounts a
  left join account_signup_attribution sa on sa.account_id = a.account_id
  where a.account_type = 1
    and a.email_normalized not like '%@test.local'
    and not exists (
      select 1 from account_internal_flags f
      where f.account_id = a.account_id
    )
    and a.created_at >= $1
    and a.created_at < $2
),
flags as (
  select c.*,
         exists (
           select 1 from agent_owners o
           where o.owner_account_id = c.account_id
         ) as owns_agent,
         exists (
           select 1 from messages m
           where m.sender_account_id = c.account_id
         ) as first_message,
         exists (
           select 1
           from mail.mailboxes mb
           where mb.owner_account_id = c.account_id
         ) as mailbox_claimed,
         exists (
           select 1
           from mail.mailboxes mb
           join mail.mail_messages mm on mm.mailbox_id = mb.id
           where mb.owner_account_id = c.account_id
             and mm.direction = 'inbound'
         ) as first_inbound_email
  from cohort c
)
select signup_origin, utm_source, utm_medium, utm_campaign,
       count(*) as signups,
       count(*) filter (where owns_agent) as owns_agent,
       count(*) filter (where first_message) as first_message,
       count(*) filter (where mailbox_claimed) as mailbox_claimed,
       count(*) filter (where first_inbound_email) as first_inbound_email,
       count(*) filter (where owns_agent and (first_message or first_inbound_email)) as activated
from flags
group by signup_origin, utm_source, utm_medium, utm_campaign
order by signups desc, signup_origin, utm_source, utm_medium, utm_campaign`, since.UTC(), until.UTC()); err != nil {
		return nil, err
	}
	out := make([]ChannelFunnel, 0, len(rows))
	for _, row := range rows {
		out = append(out, ChannelFunnel{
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
	return out, nil
}
