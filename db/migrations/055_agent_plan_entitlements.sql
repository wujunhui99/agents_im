-- 055_agent_plan_entitlements.sql — paid Agent seat entitlements per human
-- owner (issue #767).
--
-- Scope:
--   * agent_owner_entitlements: at most one paid-seat grant per human owner
--     (internal accounts.account_id). The subscription service is the source
--     of truth and syncs rows through the identity internal HTTP API
--     (POST /internal/entitlements/agents on the oauth service).
--   * agent_owners.suspended_at: when set, the owned Agent is over the
--     effective quota (AGENT_OWNER_FREE_QUOTA + active paid seats) and its
--     OAuth authorize / token validation / login paths reject it. Clearing the
--     column restores access; data is never deleted.
--
-- Idempotency:
--   * create table if not exists + create index if not exists;
--   * alter table ... add column if not exists;
--   * comment on ... is repeatable. Re-running the migration is a no-op.
--   * The whole file runs in one transaction (psql -1).
--
-- Rollback (roll back application code first; existing ownership, account,
-- OAuth and credential rows are untouched by rollback):
--   alter table agent_owners drop column if exists suspended_at;
--   drop table if exists agent_owner_entitlements;
create table if not exists agent_owner_entitlements (
  owner_account_id text primary key references accounts(account_id) on delete cascade,
  subscription_id text not null,
  agent_seats integer not null check (agent_seats >= 0 and agent_seats <= 10000),
  status text not null check (status in ('active', 'revoked')),
  starts_at timestamptz not null,
  expires_at timestamptz not null,
  idempotency_key text not null unique,
  updated_at timestamptz not null default now(),
  constraint agent_owner_entitlements_window_check check (expires_at > starts_at)
);

comment on table agent_owner_entitlements is
  'Paid Agent seat entitlement per human owner (issue #767); synced by the subscription service via the identity internal API. Effective seats apply only while status=active and now is in [starts_at, expires_at).';
comment on column agent_owner_entitlements.owner_account_id is
  'Internal human account id (accounts.account_id, account_type <> 2). One current entitlement row per owner; a new subscription replaces it.';
comment on column agent_owner_entitlements.subscription_id is
  'Subscription service subscription id that owns this entitlement snapshot.';
comment on column agent_owner_entitlements.agent_seats is
  'Paid Agent seats (0..10000) added on top of AGENT_OWNER_FREE_QUOTA while the entitlement is active and within its window.';
comment on column agent_owner_entitlements.status is
  'active or revoked; revoked rows contribute zero paid seats.';
comment on column agent_owner_entitlements.idempotency_key is
  'Unique idempotency key from the subscription sync; replaying the same key returns the current state.';
comment on column agent_owner_entitlements.starts_at is
  'Inclusive start of the entitlement window (UTC); seats apply when starts_at <= now.';
comment on column agent_owner_entitlements.expires_at is
  'Exclusive end of the entitlement window (UTC); seats stop applying when now >= expires_at.';
comment on column agent_owner_entitlements.updated_at is
  'Last time the subscription service replaced this entitlement snapshot.';

alter table agent_owners
  add column if not exists suspended_at timestamptz;

comment on column agent_owners.suspended_at is
  'When set, this owned Agent is over the effective quota (free + active paid seats) and is suspended from OAuth authorize, token validation and login; NULL means active. Preserved until reconciled.';
