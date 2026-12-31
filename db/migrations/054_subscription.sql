-- 054_subscription.sql — independent subscription service (service/subscription).
--
-- Scope: monthly subscription plans (starter/plus/pro/max) sold through Creem
-- for a human account (hum_...). The subscription service is the entitlement
-- source; it pushes agent and mailbox seats to the identity and mailbox
-- services through their internal APIs. No cross-schema foreign keys and no
-- dependency on search_path (all names are schema-qualified).
--
-- Idempotency: every DDL statement uses IF NOT EXISTS so the migration can be
-- re-run safely. The migration runner applies the file in one transaction.
--
-- Rollback (stop the subscription service first; only removes objects added
-- here): drop schema if exists subscription cascade;

create schema if not exists subscription;

comment on schema subscription is
  'Agents IM subscription billing bounded context (service/subscription): subscriptions, verified Creem webhook events, and entitlement grant sync state.';

-- ---------------------------------------------------------------------------
-- subscription.subscriptions — one row per checkout/subscription lifecycle.
-- At most one non-terminal (live) subscription per owner is enforced by a
-- partial unique index; pending checkouts do not occupy the slot.
-- ---------------------------------------------------------------------------
create table if not exists subscription.subscriptions (
  id text primary key,
  owner_account_id text not null,
  owner_email text not null default '',
  plan text not null,
  pending_plan text not null default '',
  status text not null default 'pending',
  provider text not null default 'creem',
  provider_session_id text not null default '',
  provider_subscription_id text not null default '',
  provider_customer_id text not null default '',
  provider_product_id text not null default '',
  checkout_url text not null default '',
  checkout_expires_at timestamptz,
  current_period_start timestamptz,
  current_period_end timestamptz,
  cancel_at_period_end boolean not null default false,
  pending_downgrade_applied boolean not null default false,
  revoked_at timestamptz,
  last_event_at timestamptz,
  last_event_id text not null default '',
  version bigint not null default 0,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint subscriptions_id_shape check (id ~ '^ssub_[0-9a-f]{32}$'),
  constraint subscriptions_owner_not_empty check (owner_account_id <> ''),
  constraint subscriptions_owner_hum check (owner_account_id like 'hum\_%'),
  constraint subscriptions_plan_check check (plan in ('starter', 'plus', 'pro', 'max')),
  constraint subscriptions_pending_plan_check check (pending_plan in ('', 'starter', 'plus', 'pro', 'max')),
  constraint subscriptions_status_check check (
    status in ('pending', 'active', 'scheduled_cancel', 'canceled', 'expired', 'past_due', 'unpaid', 'paused')
  ),
  constraint subscriptions_provider_check check (provider in ('creem')),
  constraint subscriptions_version_nonnegative check (version >= 0)
);

comment on table subscription.subscriptions is
  'One subscription lifecycle per row. plan is the currently served plan; pending_plan is a scheduled downgrade; provider_product_id reflects the Creem product.';
comment on column subscription.subscriptions.owner_email is
  'Checkout prefill email from the BFF. Never returned by internal APIs or written to logs.';
comment on column subscription.subscriptions.plan is
  'Served plan code (starter/plus/pro/max). On downgrade this stays on the current tier until renewal.';
comment on column subscription.subscriptions.pending_plan is
  'Pending downgrade target plan code, applied to Creem one hour before period end with proration-none. Empty when none.';
comment on column subscription.subscriptions.status is
  'pending checkout is not live; active/scheduled_cancel/past_due/unpaid/paused are live; canceled/expired are terminal.';
comment on column subscription.subscriptions.pending_downgrade_applied is
  'True after the reaper applied pending_plan to Creem (proration-none) for the upcoming cycle; served entitlement is kept until renewal.';
comment on column subscription.subscriptions.revoked_at is
  'Moment the entitlement was revoked (webhook event time or period end); drives the deterministic revoked sync state.';
comment on column subscription.subscriptions.last_event_at is
  'created_at of the newest applied webhook event; older events are ignored as stale.';
comment on column subscription.subscriptions.version is
  'Optimistic concurrency version incremented on every state mutation.';

create unique index if not exists subscriptions_one_live_per_owner
  on subscription.subscriptions (owner_account_id)
  where status in ('active', 'scheduled_cancel', 'past_due', 'unpaid', 'paused');
create index if not exists subscriptions_owner_created_idx
  on subscription.subscriptions (owner_account_id, created_at desc);
create unique index if not exists subscriptions_provider_subscription_idx
  on subscription.subscriptions (provider_subscription_id)
  where provider_subscription_id <> '';
create index if not exists subscriptions_status_period_end_idx
  on subscription.subscriptions (status, current_period_end);

-- ---------------------------------------------------------------------------
-- subscription.events — verified webhook event ledger (idempotency + retry).
-- No FK to subscriptions: events are recorded before subscription resolution so
-- unknown-subscription deliveries stay auditable.
-- ---------------------------------------------------------------------------
create table if not exists subscription.events (
  event_id text primary key,
  event_type text not null,
  subscription_id text not null default '',
  provider_subscription_id text not null default '',
  owner_account_id text not null default '',
  event_created_at timestamptz not null,
  status text not null default 'processing',
  attempts integer not null default 1,
  last_error text not null default '',
  payload jsonb,
  created_at timestamptz not null default now(),
  processed_at timestamptz,
  constraint events_status_check check (status in ('processing', 'processed', 'failed')),
  constraint events_attempts_positive check (attempts >= 0)
);

comment on table subscription.events is
  'Deduplicated, signature-verified Creem webhook events. A row becomes processed only after state is durable and required entitlement pushes succeeded.';
comment on column subscription.events.payload is
  'Sanitized normalized event (no buyer email, no raw provider payload, no secrets).';
comment on column subscription.events.last_error is
  'Bounded failure code/message for operator reconciliation; never returned by the HTTP API.';

create index if not exists events_subscription_id_idx
  on subscription.events (subscription_id);
create index if not exists events_status_idx
  on subscription.events (status);
create index if not exists events_created_at_idx
  on subscription.events (event_created_at);

-- ---------------------------------------------------------------------------
-- subscription.grant_sync — entitlement push state for identity and mailbox.
-- One deterministic idempotency_key per subscription+target+served state.
-- Pending rows are retried by the reaper; stale pending rows are superseded.
-- ---------------------------------------------------------------------------
create table if not exists subscription.grant_sync (
  id bigserial primary key,
  subscription_id text not null,
  target text not null,
  owner_account_id text not null,
  plan text not null,
  seats integer not null,
  status text not null,
  starts_at timestamptz not null,
  expires_at timestamptz not null,
  idempotency_key text not null unique,
  sync_status text not null default 'pending',
  attempts integer not null default 0,
  last_error text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  synced_at timestamptz,
  constraint grant_sync_target_check check (target in ('identity', 'mailbox')),
  constraint grant_sync_status_check check (status in ('active', 'revoked')),
  constraint grant_sync_sync_status_check check (sync_status in ('pending', 'synced', 'superseded')),
  constraint grant_sync_seats_nonnegative check (seats >= 0),
  constraint grant_sync_attempts_nonnegative check (attempts >= 0)
);

comment on table subscription.grant_sync is
  'Desired entitlement pushes to identity and mailbox with deterministic idempotency keys and retry state.';
comment on column subscription.grant_sync.idempotency_key is
  'Deterministic key: sha256 of target + subscription + owner + plan + seats + status + period, used as the downstream idempotency_key.';
comment on column subscription.grant_sync.last_error is
  'Bounded sync failure reason; never contains tokens or response bodies.';

create index if not exists grant_sync_subscription_target_idx
  on subscription.grant_sync (subscription_id, target, id);
create index if not exists grant_sync_pending_idx
  on subscription.grant_sync (id)
  where sync_status = 'pending';
