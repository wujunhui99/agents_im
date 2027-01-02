-- 062_signup_attribution.sql — first-touch signup attribution and explicit
-- signup origin for human accounts (issue #897, first-user sprint).
--
-- Scope:
--   * account_signup_attribution is one immutable first-touch row per human
--     account, written in the same transaction as the account/profiles rows
--     by user.v1.CreateUser when the auth/register BFF (email code) or a
--     first-time Google/GitHub login carries attribution.
--   * Columns contain only sanitized campaign parameters (utm_source,
--     utm_medium, utm_campaign, utm_content, utm_term), a stripped referrer
--     (scheme/host/path only) and signup_origin. No email, IP, cookie, token
--     or free-form user data is stored here.
--   * signup_origin is the explicit product source of the signup:
--     'agtim.io' or 'mail.agtim.io'. Empty means unknown; it is never guessed.
--
-- Backfill (user directive 2027-01-02):
--   * ONLY the owner-specified public user id
--     hum_1HgtRZx8ix4YaN8PeuWXHf is marked signup_origin='mail.agtim.io'.
--     This is conditional on the row existing as a real human user
--     (account_type=1) and is idempotent; no email appears in this file.
--   * Every other existing account stays unset/unknown. No other row is
--     touched by the backfill.
--   * Read-only production verification before writing this file:
--     public_id=hum_1HgtRZx8ix4YaN8PeuWXHf, account_type=1,
--     created_at=2026-11-28 06:28:11.702803+00.
--
-- Internal/test marker (user directive 2027-01-02):
--   * The owner confirmed the five account_type=1 accounts visible in the
--     admin console are internal test accounts they created. All five were
--     verified read-only in production as account_type=1 with external,
--     non-@test.local email domains. They are recorded by public id in
--     account_internal_flags so activation metrics exclude them explicitly
--     instead of guessing from email domains.
--   * The marker table is additive and id-only. Future legitimate users are
--     not affected: only rows explicitly inserted here are excluded.
--
-- Idempotency: create table/index if not exists; the target backfill uses
-- INSERT ... ON CONFLICT and only fills an empty origin, so re-running changes
-- nothing.
--
-- Rollback (code rollback first; the tables are additive and old binaries
-- ignore them):
--   drop index if exists account_signup_attribution_origin_idx;
--   drop table if exists account_signup_attribution;
--   drop table if exists account_internal_flags;
-- No account, profile, message, mailbox or mail row is modified or deleted by
-- this migration other than the documented attribution backfill row and the
-- marker rows.

create table if not exists account_signup_attribution (
  account_id text primary key references accounts(account_id) on delete cascade,
  signup_origin text not null default '',
  utm_source text not null default '',
  utm_medium text not null default '',
  utm_campaign text not null default '',
  utm_content text not null default '',
  utm_term text not null default '',
  referrer text not null default '',
  created_at timestamptz not null default now(),
  constraint account_signup_attribution_origin_valid
    check (signup_origin in ('', 'agtim.io', 'mail.agtim.io'))
);

comment on table account_signup_attribution is
  'Immutable first-touch signup attribution for human accounts (issue #897). Analytics parameters only; no email/IP/cookies.';
comment on column account_signup_attribution.signup_origin is
  'Explicit signup product source: agtim.io or mail.agtim.io; empty means unknown and is never guessed.';
comment on column account_signup_attribution.referrer is
  'Referrer stripped to scheme://host/path; query, fragment and userinfo are discarded.';
comment on column account_signup_attribution.utm_source is
  'Sanitized, lowercase UTM tokens (a-z0-9._-, max 64 chars); written by service/auth signupattr.';

create index if not exists account_signup_attribution_origin_idx
  on account_signup_attribution (signup_origin);

-- Backfill the single owner-specified account only. The public user id is the
-- sole selector; unknown accounts remain empty/unknown.
insert into account_signup_attribution (account_id, signup_origin)
select a.account_id, 'mail.agtim.io'
from accounts a
where a.public_id = 'hum_1HgtRZx8ix4YaN8PeuWXHf'
  and a.account_type = 1
on conflict (account_id) do update
  set signup_origin = excluded.signup_origin
  where account_signup_attribution.signup_origin = '';

-- Explicit internal/test marker for accounts that are real human accounts at
-- the database level but must not count as real activation users. Only the
-- five owner-confirmed public ids are inserted; no email/domain is stored.
create table if not exists account_internal_flags (
  account_id text primary key references accounts(account_id) on delete cascade,
  reason text not null default '',
  created_at timestamptz not null default now()
);

comment on table account_internal_flags is
  'Explicit internal/test exclusions for activation metrics (issue #897); only owner-confirmed account ids.';
comment on column account_internal_flags.reason is
  'Free-form internal note; must not contain account email addresses or other PII.';

insert into account_internal_flags (account_id, reason)
select a.account_id, 'owner-confirmed internal test account'
from accounts a
where a.public_id in (
    'hum_2OSTgJAGlr1dPe0e943n9G',
    'hum_79Z4afVn9e33bDhriAbssv',
    'hum_6NNt34wlL3OZy1nk92pvxM',
    'hum_5uobrlYmy9A6eW1yVKO33U',
    'hum_1HgtRZx8ix4YaN8PeuWXHf'
  )
  and a.account_type <> 2
on conflict (account_id) do nothing;
