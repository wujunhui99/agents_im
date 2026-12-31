-- 058_payment_consolidation.sql — Go payment BFF PostgreSQL ledger (Creem/Waffo/Alipay).
--
-- Renumbered from the payment-go branch's 044_payment_go.sql (044 is already
-- taken on main by 044_mailbox.sql). The legacy credit-subscription product is
-- retired; the service only creates and serves kind='topup' rows, while the
-- historic 'subscription' value stays allowed for pre-existing rows/rollback.
--
-- Replaces the Node BFF's JSON files (topups.json / events.json) with two
-- PostgreSQL tables. Table names are deliberately unqualified: UAT connects
-- with role agents_im_uat (search_path=uat) and production with role
-- agents_im (public), so the same migration lands in the environment schema
-- chosen by the existing search_path. Do not schema-qualify these tables.
--
--   payment_topups : one row per checkout (provider, session, currency,
--                    amounts, points, status, provider metadata).
--   payment_events : webhook/notification dedupe + in-flight claims. The
--                    dedupe_key primary key and row lock make replay safe;
--                    FinishEvent updates both tables in one transaction.
--
-- The credit ledger grant itself is still performed by CreditService.Grant
-- over gRPC (idempotency_key = provider:eventId), so a retry after a crash
-- between the grant and the local finish remains a credit-side replay.
--
-- 在线/幂等：全部 create table/index if not exists，可重复执行；脚本由
-- scripts/migrate-postgres.sh 在单事务中执行，失败整体回滚。只新增对象，
-- 不修改既有表/数据，不删除旧 Node PVC 里的 JSON 文件（回滚后仍可读取）。
--
-- 回滚（先停 Go payment 并切回 Node BFF，确认没有新写入后执行）：
--   drop table if exists payment_events;
--   drop table if exists payment_topups;
-- 回滚只删除 058 新增对象，credit/payment 既有表不受影响。应用回滚即把
-- Deployment 镜像/Ingress 切回 payment-bff-uat；Node 的 JSON PVC 在迁移
-- 期间保持原样、不被本迁移修改。
--
-- UAT 上/下迁移顺序：先应用 058 → 部署 Go payment → 验证 → 如需回滚则切
-- 回 Node（058 可保留，表不被 Node 读写）→ 需要彻底回退时再执行两条 drop。

create table if not exists payment_topups (
  id text primary key,
  kind text not null,
  plan text not null default '',
  buyer_identity text not null,
  buyer_email text not null default '',
  amount_usd numeric(12,2) not null,
  amount_cny numeric(12,2) not null default 0,
  currency char(3) not null,
  points_per_usd bigint not null,
  usd_to_cny text not null default '6.70',
  credit_amount bigint not null,
  environment text not null,
  status text not null default 'pending',
  checkout_url text not null default '',
  expires_at timestamptz,
  order_id text not null default '',
  payment_id text not null default '',
  provider text not null,
  provider_session_id text not null default '',
  provider_metadata jsonb not null default '{}'::jsonb,
  created_at timestamptz not null default now(),
  completed_at timestamptz,
  updated_at timestamptz not null default now(),
  constraint payment_topups_kind_valid check (kind in ('topup', 'subscription')),
  constraint payment_topups_status_valid check (status in ('pending', 'completed')),
  constraint payment_topups_environment_valid check (environment in ('uat', 'prod')),
  constraint payment_topups_provider_valid check (provider in ('creem', 'waffo', 'alipay')),
  constraint payment_topups_currency_valid check (currency in ('USD', 'CNY')),
  constraint payment_topups_amounts_valid check (amount_usd > 0 and amount_cny >= 0),
  constraint payment_topups_points_valid check (points_per_usd > 0 and credit_amount >= 0),
  constraint payment_topups_usd_to_cny_not_empty check (usd_to_cny <> ''),
  constraint payment_topups_buyer_identity_not_empty check (buyer_identity <> '')
);

comment on table payment_topups is
  'Go payment BFF top-up/subscription checkouts. Replaces topups.json; amounts are numeric, points are bigint, provider metadata is non-secret JSON.';
comment on column payment_topups.amount_usd is
  'USD charged amount, canonical two-decimal numeric (1 USD = 200 points by default).';
comment on column payment_topups.amount_cny is
  'CNY amount computed from USD cents * usd_to_cny rounded half-up to two decimals (Alipay charged amount).';
comment on column payment_topups.credit_amount is
  'Points to grant; the credit ledger amount is USD = credit_amount / points_per_usd.';
comment on column payment_topups.points_per_usd is
  'Snapshot of the configured points_per_usd used for this checkout.';
comment on column payment_topups.usd_to_cny is
  'Snapshot of the configured usd_to_cny (default 6.70; never hardcoded in logic).';
comment on column payment_topups.provider_session_id is
  'Provider-side session id: Waffo sessionId, Creem checkout id, Alipay out_trade_no.';
comment on column payment_topups.status is
  'pending | completed. A completed row is never credited twice (webhook dedupe + status check + credit idempotency key).';

create index if not exists payment_topups_provider_status_created_idx
  on payment_topups (provider, status, created_at);
create index if not exists payment_topups_buyer_identity_idx
  on payment_topups (buyer_identity, created_at desc);

create table if not exists payment_events (
  dedupe_key text primary key,
  provider text not null,
  event_type text not null,
  event_id text not null,
  topup_id text not null default '',
  status text not null default 'processing',
  attempts integer not null default 1,
  last_error text not null default '',
  claimed_at timestamptz not null default now(),
  processed_at timestamptz,
  first_seen_at timestamptz not null default now(),
  constraint payment_events_status_valid check (status in ('processing', 'processed')),
  constraint payment_events_provider_valid check (provider in ('creem', 'waffo', 'alipay')),
  constraint payment_events_attempts_positive check (attempts > 0)
);

comment on table payment_events is
  'Persistent webhook/notification dedupe. dedupe_key is the historic Node key for Waffo (eventType:eventId) or creem:<eventId>; Alipay uses alipay:notify:<notify_id>. processing rows are in-flight claims (stale after 2 minutes for takeover).';
comment on column payment_events.status is
  'processing | processed. Inserted with ON CONFLICT DO NOTHING so only one worker can claim an event.';

create index if not exists payment_events_topup_idx
  on payment_events (topup_id) where topup_id <> '';
create index if not exists payment_events_provider_event_idx
  on payment_events (provider, event_id);

-- 运行态角色授权：迁移以 postgres 执行，应用以 agents_im_uat / agents_im
-- 连接；create table 不会自动给运行态角色 DML 权限。表在 search_path 对应
-- 的 schema 中（UAT 为 uat，生产为 public），因此这里使用未限定表名。
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'agents_im_uat') then
    execute 'grant select, insert, update, delete on payment_topups, payment_events to agents_im_uat';
  end if;
  if exists (select 1 from pg_roles where rolname = 'agents_im') then
    execute 'grant select, insert, update, delete on payment_topups, payment_events to agents_im';
  end if;
end;
$$;
