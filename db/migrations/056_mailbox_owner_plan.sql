-- 056_mailbox_owner_plan.sql — human-owner mailbox subscription seats
-- (issue #767).
--
-- Scope:
--   * mail.owner_plan_entitlements stores the mailbox-seat entitlement written
--     by service/subscription through POST /internal/owner-plan. One row per
--     human owner (owner_account_id is the internal public.accounts.account_id,
--     resolved from the public hum_... id by the service; deliberately no
--     cross-schema foreign key so the mail schema stays a leaf).
--   * mailbox_seats is the number of paid mailbox seats granted by the active
--     subscription tier (starter 12 / plus 27 / pro 60 / max 200; the table
--     accepts any integer 0..100000 so a revoked/canceled entitlement can be
--     stored as 0 and future tiers need no migration).
--   * status is active|revoked. Effective seats count only while status =
--     'active' and starts_at <= now < expires_at. Expired/revoked/future rows
--     derive zero seats; no mailbox row is ever rewritten or deleted by this
--     feature (overflow mailboxes are derived read_only at read time).
--   * idempotency_key is unique so subscription webhook/retry replays are
--     idempotent; the service returns the stored row for the same key+payload
--     and rejects conflicting reuse with 409 ALREADY_EXISTS.
--   * upsert semantics: the subscription service is the source of truth and
--     writes the latest entitlement for an owner (one active subscription per
--     human owner); a newer idempotency_key replaces the owner's row.
--
-- Isolation: the table lives in the dedicated "mail" schema and is only
-- accessed with fully qualified names (mail.owner_plan_entitlements). No cross-
-- service foreign keys are added.
--
-- Idempotency: CREATE TABLE/INDEX IF NOT EXISTS plus guarded comments; the
-- migration is safe to re-run. The migration runner applies the whole file in
-- one transaction (psql -1), so any failure rolls the whole file back.
--
-- Rollback (stop the mailbox service first; no mailbox/message data is
-- deleted by this file):
--   drop table if exists mail.owner_plan_entitlements;
-- Rolling back the table with an upgraded service running is not safe because
-- the service reads it on every quota/list/claim snapshot (missing table fails
-- visibly instead of silently falling back). Rolling back only the service
-- binary while keeping the table is safe: the previous binary ignores it.

create table if not exists mail.owner_plan_entitlements (
  owner_account_id text primary key,
  subscription_id text not null,
  mailbox_seats integer not null,
  status text not null,
  starts_at timestamptz not null,
  expires_at timestamptz not null,
  idempotency_key text not null,
  updated_at timestamptz not null default now(),
  constraint owner_plan_entitlements_owner_not_empty check (
    length(btrim(owner_account_id)) > 0
  ),
  constraint owner_plan_entitlements_subscription_not_empty check (
    length(btrim(subscription_id)) > 0
  ),
  constraint owner_plan_entitlements_seats_range check (
    mailbox_seats >= 0 and mailbox_seats <= 100000
  ),
  constraint owner_plan_entitlements_status_valid check (
    status in ('active', 'revoked')
  ),
  constraint owner_plan_entitlements_period_valid check (
    expires_at > starts_at
  ),
  constraint owner_plan_entitlements_idempotency_not_empty check (
    length(btrim(idempotency_key)) > 0
  ),
  constraint owner_plan_entitlements_idempotency_key_unique unique (idempotency_key)
);

comment on table mail.owner_plan_entitlements is
  'Human-owner mailbox subscription seats (issue #767) written by service/subscription. One row per internal human owner account id. Effective seats count only while status = active and starts_at <= now < expires_at; overflow mailboxes are derived read_only at read time and never deleted.';
comment on column mail.owner_plan_entitlements.owner_account_id is
  'Internal public.accounts.account_id of the human owner (resolved from the public hum_... id). Primary key; no cross-schema FK.';
comment on column mail.owner_plan_entitlements.subscription_id is
  'Subscription service internal subscription id that owns this entitlement. Opaque; no cross-service FK.';
comment on column mail.owner_plan_entitlements.mailbox_seats is
  'Paid mailbox seats granted by the subscription tier, 0..100000 inclusive (0 for revoked/canceled). Stacked on top of free/base and per-Agent grant capacity.';
comment on column mail.owner_plan_entitlements.status is
  'Entitlement status: active or revoked. A revoked row contributes zero seats even inside its time window.';
comment on column mail.owner_plan_entitlements.starts_at is
  'Start of validity; seats count when status = active and starts_at <= now < expires_at.';
comment on column mail.owner_plan_entitlements.expires_at is
  'End of validity (exclusive), normally the Creem current_period_end_date. After expiry seats derive to 0 and overflow mailboxes become read_only.';
comment on column mail.owner_plan_entitlements.idempotency_key is
  'Subscription sync idempotency key; unique. Reusing a key for a different owner/payload is rejected as a conflict.';
comment on column mail.owner_plan_entitlements.updated_at is
  'Last upsert time; mailbox usage/capacity is always derived at read time and never stored here.';

create index if not exists owner_plan_entitlements_subscription_idx
  on mail.owner_plan_entitlements (subscription_id);
