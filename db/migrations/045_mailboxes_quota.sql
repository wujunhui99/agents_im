-- 045_mailboxes_quota.sql — multi-mailbox, free/paid mailbox quota and
-- service-to-service quota grants for service/mailbox.
--
-- Scope:
--   * mail.mailboxes drops the one-mailbox-per-Agent rule. An Agent may own
--     several addresses; addresses remain globally unique (full prefix@domain).
--     is_primary marks the original (and first) mailbox per Agent; a partial
--     unique index keeps at most one primary mailbox per Agent.
--   * mail.quota_subjects stores the free (base) quantity fixed when an Agent
--     first claims a mailbox or receives a grant. Existing Agents are
--     backfilled with the historical base quantity of 2.
--   * mail.quota_grants stores paid mailbox capacity added by payment grants.
--     Each grant has its own validity window (starts_at/expires_at) and no
--     renewal. No mutable "used" counter is stored: capacity, used, available
--     and over-quota are derived at read time from these tables.
--
-- Isolation: all objects live in the dedicated "mail" schema. There are no
-- cross-service foreign keys; agent_id/order ids are opaque public ids.
--
-- Idempotency: every statement below is guarded by IF NOT EXISTS / IF EXISTS or
-- an existence check, so re-running the file is safe. The migration runner
-- applies the whole file in one transaction (psql -1); any failure rolls the
-- entire migration back, including the column, backfill and tables.
--
-- Rollback (stop the mailbox service first):
--   * Full rollback, only removes the mail bounded context and destroys all
--     mailboxes, messages and quota data:
--       drop schema if exists mail cascade;
--   * Keeps data: leave the new schema and tables in place and keep using a
--     version of the service that understands them (the previous service
--     binary does not). 044's one-mailbox-per-Agent constraint is not
--     restored automatically because Agents may already own multiple
--     mailboxes and that unique constraint could not be re-created without
--     deleting data. A code-only rollback therefore requires confirming every
--     Agent still has at most one mailbox before re-adding 044's constraint;
--     otherwise the old service will not behave correctly.
--   The public schema and other services' tables are unaffected.

create schema if not exists mail;

comment on schema mail is
  'Agents IM mailbox bounded context (service/mailbox): claimed mailboxes, inbound mime messages, quota subjects and paid quota grants.';

-- ---------------------------------------------------------------------------
-- mail.mailboxes — multi-mailbox per Agent; one owner per full address.
-- ---------------------------------------------------------------------------
alter table mail.mailboxes
  add column if not exists is_primary boolean not null default false;

-- Backfill: every Agent that existed before 045 had exactly one mailbox. Make
-- it the primary mailbox. The existence check makes a re-run a no-op and
-- leaves Agents that already have a primary (or more than one mailbox) alone.
update mail.mailboxes m
set is_primary = true
where not exists (
  select 1 from mail.mailboxes p
  where p.agent_id = m.agent_id and p.is_primary
)
and (
  select count(*) from mail.mailboxes c where c.agent_id = m.agent_id
) = 1;

comment on column mail.mailboxes.is_primary is
  'Primary mailbox of an Agent. Exactly one per Agent once the Agent owns a mailbox; the primary mailbox is permanent and cannot be deleted or transferred.';

-- At most one primary mailbox per Agent. Partial unique indexes cannot be
-- expressed with a table constraint, so this is the database-level guarantee.
create unique index if not exists mailboxes_primary_per_agent_unique
  on mail.mailboxes (agent_id) where is_primary;

-- Retention/listing order: primary first, then created_at, id from oldest.
create index if not exists mailboxes_agent_order_idx
  on mail.mailboxes (agent_id, created_at, id);

-- 044 made agent_id unique. Multi-mailbox Agents must be allowed now; the
-- address unique constraint (mailboxes_address_unique) and address=prefix@domain
-- check remain the global uniqueness guarantee.
alter table mail.mailboxes drop constraint if exists mailboxes_agent_id_unique;

comment on table mail.mailboxes is
  'Claimed inbound mailboxes. An Agent may own several; address is globally unique; is_primary marks the permanent primary mailbox.';

comment on column mail.mailboxes.agent_id is
  'Opaque public Agent id (agt_...). No FK: identity-owned storage is outside this bounded context.';

comment on column mail.mailboxes.address is
  'Lowercase prefix@domain; globally unique (not just the prefix).';

comment on column mail.mailboxes.prefix is
  'Lowercase local part, 3-32 chars; reserved and punctuation rules enforced here and in the service.';

comment on column mail.mailboxes.domain is
  'Mailbox domain at claim time. New claims must use a currently allowed domain; existing rows stay deliverable even after a domain is disabled.';

-- ---------------------------------------------------------------------------
-- mail.quota_subjects — per-Agent base (free) mailbox capacity.
-- Row is created lazily on the Agent's first claim or grant, freezing the
-- MAILBOX_FREE_QUOTA value in effect at that time. GET endpoints never create
-- rows. base_quantity is immutable once written.
-- ---------------------------------------------------------------------------
create table if not exists mail.quota_subjects (
  agent_id text primary key,
  base_quantity integer not null default 2,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint quota_subjects_agent_id_shape check (
    agent_id ~ '^agt_[A-Za-z0-9_-]{1,64}$'
  ),
  constraint quota_subjects_base_positive check (base_quantity > 0)
);

comment on table mail.quota_subjects is
  'Per-Agent free (base) mailbox capacity. Created lazily; base_quantity freezes MAILBOX_FREE_QUOTA at first claim/grant.';
comment on column mail.quota_subjects.base_quantity is
  'Permanent free mailbox slots for this Agent. Default 2; must be a positive integer.';
comment on column mail.quota_subjects.updated_at is
  'Last metadata update; mailbox usage is never stored here (derived at read time).';

-- Backfill existing Agents (all of them have at least one mailbox) with the
-- historical free quota of 2. Agents without mailboxes get a row on their first
-- claim/grant instead. on conflict keeps an existing value.
insert into mail.quota_subjects (agent_id, base_quantity)
select distinct agent_id, 2 from mail.mailboxes
on conflict (agent_id) do nothing;

-- ---------------------------------------------------------------------------
-- mail.quota_grants — paid mailbox capacity granted by the payment service.
-- One grant per payment order line; each grant has its own validity window.
-- ---------------------------------------------------------------------------
create table if not exists mail.quota_grants (
  grant_id uuid primary key default gen_random_uuid(),
  agent_id text not null,
  quantity integer not null,
  source text not null,
  order_id text not null,
  order_line_id text not null,
  buyer_account_id text,
  starts_at timestamptz not null,
  expires_at timestamptz not null,
  revoked_at timestamptz,
  reason text,
  idempotency_key text not null,
  created_at timestamptz not null default now(),
  constraint quota_grants_quantity_positive check (quantity > 0),
  constraint quota_grants_period_valid check (expires_at > starts_at),
  constraint quota_grants_source_not_empty check (length(btrim(source)) > 0),
  constraint quota_grants_order_id_not_empty check (length(btrim(order_id)) > 0),
  constraint quota_grants_order_line_id_not_empty check (length(btrim(order_line_id)) > 0),
  constraint quota_grants_idempotency_key_not_empty check (length(btrim(idempotency_key)) > 0),
  constraint quota_grants_agent_id_shape check (
    agent_id ~ '^agt_[A-Za-z0-9_-]{1,64}$'
  ),
  constraint quota_grants_idempotency_key_unique unique (idempotency_key),
  constraint quota_grants_order_line_unique unique (source, order_id, order_line_id)
);

comment on table mail.quota_grants is
  'Paid mailbox slots granted by payment; one row per source/order_id/order_line_id. Capacity is derived from non-revoked grants whose [starts_at, expires_at) contains now.';
comment on column mail.quota_grants.quantity is
  'Positive number of mailbox slots bought. Minimum quantity/price is validated by the payment service, not here.';
comment on column mail.quota_grants.starts_at is
  'Start of validity; capacity counts when starts_at <= now < expires_at.';
comment on column mail.quota_grants.expires_at is
  'End of validity (exclusive). No automatic renewal; expired capacity stops counting and excess mailboxes become read-only.';
comment on column mail.quota_grants.revoked_at is
  'When set, the grant no longer contributes capacity (and is reported as revoked).';
comment on column mail.quota_grants.idempotency_key is
  'Payment idempotency key; retrying the same key returns the same grant.';
comment on column mail.quota_grants.buyer_account_id is
  'Optional opaque human account id (hum_...). No FK into identity-owned storage.';

create index if not exists quota_grants_agent_period_idx
  on mail.quota_grants (agent_id, starts_at, expires_at);

create index if not exists quota_grants_agent_created_idx
  on mail.quota_grants (agent_id, created_at, grant_id);

-- ---------------------------------------------------------------------------
-- mail.mail_messages is unchanged by 045: its mailbox_id FK already supports
-- several mailboxes per Agent. Retention/read-only state is derived at read
-- time and never stored on mailboxes or messages.
-- ---------------------------------------------------------------------------
