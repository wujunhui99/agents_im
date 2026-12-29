-- 046_mailpay.sql — independent mailpay service (service/mailpay).
--
-- Scope: paid extra Agent mailbox seats. Each row is one annual one-time order
-- priced in integer USD cents (default $0.20/seat/year, minimum 20 seats). Free
-- mailboxes are managed by the mailbox service and are not modeled here.
-- Payer accounts (hum_...) are stored as opaque ids; authorization is the BFF's
-- responsibility, not mailpay's. There are no cross-schema foreign keys.
--
-- Isolation: all objects live in the dedicated "mailpay" schema. The service
-- uses fully qualified names (mailpay.orders, mailpay.events, ...) and never
-- relies on search_path, so these tables do not share state with the monolith or
-- other services.
--
-- Idempotency: every DDL statement below is CREATE ... IF NOT EXISTS, so this
-- file can be re-run safely. The migration runner applies the whole file in one
-- transaction; any failure rolls the entire migration back.
--
-- Rollback (stop the mailpay service first; only removes objects added here):
--   drop schema if exists mailpay cascade;
-- No other schema is touched. Rolling back destroys order and webhook-event
-- history, so export/backup the schema first if the orders must be retained.
--
-- Webhook idempotency: mailpay.events.dedupe_key is the primary key. An event
-- row becomes 'processed' only after the mailbox grant succeeds and the order is
-- 'granted'; failures stay retryable for provider redelivery/reconciliation.

create schema if not exists mailpay;

comment on schema mailpay is
  'Agents IM paid mailbox-seat bounded context (service/mailpay): orders and verified provider webhook events.';

-- ---------------------------------------------------------------------------
-- mailpay.orders — one hosted checkout / one annual grant per order.
-- ---------------------------------------------------------------------------
create table if not exists mailpay.orders (
  id text primary key,
  buyer_account_id text not null,
  buyer_email text not null default '',
  agent_id text not null,
  quantity integer not null,
  unit_price_cents integer not null,
  amount_cents integer not null,
  currency char(3) not null,
  term_months integer not null,
  provider text not null,
  provider_session_id text not null default '',
  checkout_url text not null default '',
  expires_at timestamptz,
  status text not null default 'pending',
  provider_order_id text not null default '',
  provider_payment_id text not null default '',
  grant_idempotency_key text not null default '',
  failure_reason text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  paid_at timestamptz,
  granted_at timestamptz,
  constraint mailpay_orders_id_shape check (id ~ '^mord_[0-9a-f]{32}$'),
  constraint mailpay_orders_buyer_account_not_empty check (buyer_account_id <> ''),
  constraint mailpay_orders_agent_not_empty check (agent_id <> ''),
  constraint mailpay_orders_quantity_positive check (quantity > 0),
  constraint mailpay_orders_unit_price_positive check (unit_price_cents > 0),
  constraint mailpay_orders_amount_positive check (amount_cents > 0),
  constraint mailpay_orders_amount_matches check (amount_cents = quantity::bigint * unit_price_cents),
  constraint mailpay_orders_currency_usd check (currency = 'USD'),
  constraint mailpay_orders_term_positive check (term_months > 0),
  constraint mailpay_orders_provider_check check (provider in ('waffo', 'creem')),
  constraint mailpay_orders_status_check check (
    status in ('pending', 'paid', 'granted', 'failed', 'expired', 'refunded')
  )
);

comment on table mailpay.orders is
  'One annual extra-mailbox order per hosted checkout. price/quantity/amount/term are snapshotted at creation.';
comment on column mailpay.orders.id is
  'Public order id: mord_ + 32 lowercase hex chars.';
comment on column mailpay.orders.buyer_account_id is
  'Payer human account id (hum_...), stored opaquely; the BFF enforces ownership.';
comment on column mailpay.orders.buyer_email is
  'Optional checkout prefill email. Never returned by the HTTP API or written to logs.';
comment on column mailpay.orders.agent_id is
  'Agent that owns the granted extra mailbox seats (agt_...).';
comment on column mailpay.orders.unit_price_cents is
  'Server-side snapshot of the unit price in integer cents.';
comment on column mailpay.orders.amount_cents is
  'Server-computed amount in integer cents; must equal quantity * unit_price_cents.';
comment on column mailpay.orders.status is
  'pending -> paid (verified webhook) -> granted (mailbox grant succeeded). failed/expired/refunded are reserved.';
comment on column mailpay.orders.grant_idempotency_key is
  'Mailbox grant idempotency key of the first verified completion event (provider:event_id, hashed if unsafe). All fulfillment retries for this order reuse it so a different event id cannot grant twice.';
comment on column mailpay.orders.failure_reason is
  'Bounded internal failure code/message; never contains secrets or provider raw payloads.';

create index if not exists mailpay_orders_buyer_account_idx
  on mailpay.orders (buyer_account_id);
create index if not exists mailpay_orders_agent_idx
  on mailpay.orders (agent_id);
create index if not exists mailpay_orders_status_idx
  on mailpay.orders (status);
create index if not exists mailpay_orders_provider_session_idx
  on mailpay.orders (provider_session_id);
-- Reconciliation helper for provider order ids; not part of the HTTP contract.
create index if not exists mailpay_orders_provider_order_idx
  on mailpay.orders (provider, provider_order_id)
  where provider_order_id <> '';

-- ---------------------------------------------------------------------------
-- mailpay.events — verified webhook event ledger and retry state.
-- No FK to orders: events are recorded before the order lookup so unknown-order
-- deliveries are auditable, and the bounded context must not depend on another
-- service's delete/retention behaviour.
-- ---------------------------------------------------------------------------
create table if not exists mailpay.events (
  dedupe_key text primary key,
  provider text not null,
  event_type text not null,
  event_id text not null,
  order_id text not null,
  status text not null default 'processing',
  attempts integer not null default 0,
  last_error text not null default '',
  payload jsonb,
  created_at timestamptz not null default now(),
  processed_at timestamptz,
  constraint mailpay_events_provider_check check (provider in ('waffo', 'creem')),
  constraint mailpay_events_status_check check (status in ('processing', 'processed', 'failed')),
  constraint mailpay_events_attempts_nonnegative check (attempts >= 0)
);

comment on table mailpay.events is
  'Deduplicated, signature-verified provider webhook events. processed only after the mailbox grant and order transition succeed.';
comment on column mailpay.events.dedupe_key is
  'provider:event_type:event_id — primary key used for idempotent redelivery.';
comment on column mailpay.events.event_id is
  'Provider business event id. Mailbox grant idempotency key is provider:event_id (hashed if unsafe), not this column verbatim.';
comment on column mailpay.events.payload is
  'Sanitized normalized event (no buyer email, no secrets, no raw provider payload).';
comment on column mailpay.events.last_error is
  'Bounded failure code/message for operator reconciliation; never returned by the HTTP API.';
comment on column mailpay.events.processed_at is
  'Set only after mailpay.orders.status becomes granted.';

create index if not exists mailpay_events_order_id_idx
  on mailpay.events (order_id);
