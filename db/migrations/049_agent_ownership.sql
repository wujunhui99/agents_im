-- 049_agent_ownership.sql — explicit human ownership of Agent identities
-- (issue #737 P0).
--
-- Scope:
--   * Add agent_owners: one explicit human owner per owned Agent account. This
--     relation is independent from OAuth consent/authorization
--     (oauth_consents.act_account_id): several humans may remain authorized to
--     act for an Agent, but only one human owns it.
--   * Backfill existing Agents from existing human OAuth authorizations: the
--     earliest human who authorized wins when several humans exist.
--     oauth_consents keeps only the latest act_account_id per (agent, client),
--     so oauth_authorization_codes is the authoritative first-consent history
--     (earliest created_at, ties by human account_id). Consent rows are only a
--     fallback when an Agent has no human authorization code; otherwise an
--     overwritten consent row could misattribute ownership on a timestamp tie.
--     Agents without any human consent (standalone registered Agents,
--     self-authorized P1 tokens with act_account_id NULL) stay ownerless.
--   * Existing owned Agents above the free quota are grandfathered: the
--     migration enforces no limit. New provisioning/granting checks the quota
--     atomically in the application transaction.
--   * Non-destructive: no account, consent, token, credential, profile or
--     mailbox row is modified or deleted.
--
-- Idempotency:
--   * create table / index if not exists; INSERT uses
--     on conflict (agent_account_id) do nothing so re-running changes nothing.
--   * The whole file runs in one transaction (psql -1).
--
-- Rollback (code rollback first; ownership is additive and old binaries ignore
-- the table):
--   drop table if exists agent_owners;
-- Existing oauth_* / accounts / agent_profiles data is untouched by rollback.

create table if not exists agent_owners (
  agent_account_id text primary key references accounts(account_id) on delete cascade,
  owner_account_id text not null references accounts(account_id) on delete cascade,
  created_at timestamptz not null default now(),
  constraint agent_owners_not_self check (agent_account_id <> owner_account_id)
);

create index if not exists agent_owners_owner_idx
  on agent_owners (owner_account_id, created_at, agent_account_id);

comment on table agent_owners is
  'Explicit human owner of an Agent identity (account_type=2); separate from OAuth consent/act claims. At most one owner per Agent.';
comment on column agent_owners.created_at is
  'When ownership was recorded; for backfilled rows this is the earliest human authorization/consent timestamp.';

-- Backfill from existing human OAuth authorization history. Only
-- accounts.account_type = 2 (agent) can be owned and only non-agent accounts
-- (human/admin/test) can own an Agent.
--
-- Authorization codes are the authoritative first-consent history: a consent
-- row is keyed by (agent, client), so when a second human later authorizes the
-- same client the upsert overwrites act_account_id while created_at keeps the
-- first timestamp; relying on consent rows alone could therefore attribute
-- ownership to the later human on a timestamp tie. When no human authorization
-- code exists for an Agent, the earliest consent row is used as the fallback.
with code_events as (
  select
    ac.account_id as agent_account_id,
    ac.act_account_id as owner_account_id,
    ac.created_at as consented_at
  from oauth_authorization_codes ac
  where coalesce(ac.act_account_id, '') <> ''
),
ranked_codes as (
  select
    e.agent_account_id,
    e.owner_account_id,
    e.consented_at,
    row_number() over (
      partition by e.agent_account_id
      order by e.consented_at asc, e.owner_account_id asc
    ) as rank
  from code_events e
  join accounts agent on agent.account_id = e.agent_account_id and agent.account_type = 2
  join accounts human on human.account_id = e.owner_account_id and human.account_type <> 2
),
consent_events as (
  select
    c.account_id as agent_account_id,
    c.act_account_id as owner_account_id,
    c.created_at as consented_at
  from oauth_consents c
  where coalesce(c.act_account_id, '') <> ''
),
ranked_consents as (
  select
    e.agent_account_id,
    e.owner_account_id,
    e.consented_at,
    row_number() over (
      partition by e.agent_account_id
      order by e.consented_at asc, e.owner_account_id asc
    ) as rank
  from consent_events e
  join accounts agent on agent.account_id = e.agent_account_id and agent.account_type = 2
  join accounts human on human.account_id = e.owner_account_id and human.account_type <> 2
)
insert into agent_owners (agent_account_id, owner_account_id, created_at)
select agent_account_id, owner_account_id, consented_at
from ranked_codes
where rank = 1
union all
select c.agent_account_id, c.owner_account_id, c.consented_at
from ranked_consents c
where c.rank = 1
  and not exists (
    select 1 from ranked_codes rc
    where rc.agent_account_id = c.agent_account_id and rc.rank = 1
  )
on conflict (agent_account_id) do nothing;
