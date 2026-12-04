-- 038_credit_service.sql — 独立 credit 微服务（issue #704）。
--
-- 语义：预付积分/额度，不是授信、不是账期。Admin 发放的每一笔额度都是一条
-- credit_grant；grant 分两类：
--   · expiring：有 expires_at，按「最早到期优先」（FEFO）消费；
--   · permanent：expires_at 为 NULL，永不进入过期扫描，消费时排在所有 expiring 之后。
-- 账户余额是实时字段（credit_account），每次变动同时写一条不可变流水
-- （credit_ledger）。
--
-- 设计约束（详见 docs/design-docs/credit-service.md）：
--   · 表放在独立 schema credit，与现有 public 表物理隔离；应用只通过全限定名
--     credit.* 访问，不依赖 search_path。
--   · account.owner_id 是对外公共 id（hum_/agt_/org_），与账户表不做外键：credit
--     服务独立演进，且 org 在 public schema 是 organizations 而不是 accounts。
--   · grant/ledger 对 account 有外键，account 删除时级联清理（本服务不主动删除）。
--   · 不变式 total = available + frozen + used 由 CHECK 强制；同时
--     available = permanent_available + expiring_available。过期/回收会同时减少
--     available 与 total（额度离开系统），消费只把 available 搬到 used，total 不变。
--   · 幂等：ledger 的 (biz_type, biz_id, grant_id) 唯一 + grant 的
--     (account_id, source_type, source_biz_id) 唯一（source_biz_id 非空）。
--   · 懒过期：不建 ticker/cron；account.next_expiry_at 只由 expiring grant 计算，
--     只有 <= now() 时才进入过期事务，快路径 O(1)。
--
-- 在线/幂等：整个文件可重复执行（create schema/table/index if not exists；新增列
-- 用 add column if not exists；约束用 pg_constraint 判重）。迁移在单个事务里执行
-- （scripts/migrate-postgres.sh 的 psql -1），失败整体回滚。
--
-- 回滚（先停 credit 服务，再执行；只删除 038 新增的对象）：
--   drop schema if exists credit cascade;
--   回滚后 public schema 的现有表完全不受影响。

create schema if not exists credit;

comment on schema credit is
  'Prepaid credit (service/credit): accounts, expiring/permanent grants and immutable ledger. Not a credit line / billing period.';

-- ---------------------------------------------------------------------------
-- 1. credit.credit_account：按 (owner_type, owner_id, currency) 唯一的余额账户。
--    金额统一 numeric(20,4)，API 只收/发 decimal 字符串。
-- ---------------------------------------------------------------------------
create table if not exists credit.credit_account (
  account_id text primary key,
  owner_type text not null,
  owner_id text not null,
  currency char(3) not null,
  total_amount numeric(20,4) not null default 0,
  available_amount numeric(20,4) not null default 0,
  permanent_available numeric(20,4) not null default 0,
  expiring_available numeric(20,4) not null default 0,
  frozen_amount numeric(20,4) not null default 0,
  used_amount numeric(20,4) not null default 0,
  version bigint not null default 0,
  -- 最近一笔 active expiring grant 的 expires_at；null = 没有待过期 grant。
  -- 读/写入口先看这个字段，只有 <= now() 才进入过期事务（O(1) 快速路径）。
  next_expiry_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint credit_account_owner_uniq unique (owner_type, owner_id, currency),
  constraint credit_account_owner_type_valid check (owner_type in ('user', 'agent', 'org')),
  constraint credit_account_owner_prefix check (
    (owner_type = 'user' and left(owner_id, 4) = 'hum_')
    or (owner_type = 'agent' and left(owner_id, 4) = 'agt_')
    or (owner_type = 'org' and left(owner_id, 4) = 'org_')
  ),
  constraint credit_account_owner_id_shape check (owner_id ~ '^(hum|agt|org)_[0-9A-Za-z]{1,64}$'),
  constraint credit_account_currency_valid check (currency ~ '^[A-Z]{3}$'),
  constraint credit_account_amounts_nonnegative check (
    total_amount >= 0 and available_amount >= 0 and frozen_amount >= 0 and used_amount >= 0
  ),
  constraint credit_account_split_nonnegative check (
    permanent_available >= 0 and expiring_available >= 0
  ),
  constraint credit_account_available_nonnegative check (available_amount >= 0),
  constraint credit_account_balance_invariant check (
    total_amount = available_amount + frozen_amount + used_amount
  ),
  constraint credit_account_available_split check (
    available_amount = permanent_available + expiring_available
  )
);

comment on table credit.credit_account is
  'Real-time prepaid balance per (owner_type, owner_id, currency); total = available + frozen + used and available = permanent + expiring are enforced by CHECK.';
comment on column credit.credit_account.owner_type is
  'user | agent | org. user maps to the JWT human account kind.';
comment on column credit.credit_account.owner_id is
  'Public id only (hum_/agt_/org_); internal account ids never leave their owner service.';
comment on column credit.credit_account.version is
  'Optimistic-lock/audit counter, incremented by every balance mutation (including lazy expiry).';
-- 兼容已经创建过 credit.credit_account 的库：新列可空性由 not null default 0 保证，
-- 重复执行 no-op。
alter table credit.credit_account
  add column if not exists permanent_available numeric(20,4) not null default 0;
alter table credit.credit_account
  add column if not exists expiring_available numeric(20,4) not null default 0;
alter table credit.credit_account add column if not exists next_expiry_at timestamptz;
comment on column credit.credit_account.next_expiry_at is
  'Earliest active expiring grant expires_at. The lazy-expiry gate only enters the expiry transaction when this is <= now(); permanent grants never contribute.';
comment on column credit.credit_account.permanent_available is
  'Snapshot of available credit backed by permanent grants (never expires).';
comment on column credit.credit_account.expiring_available is
  'Snapshot of available credit backed by expiring grants.';

-- 旧版本 038 创建的账户只有 available；它们全部来自 expiring grant（还没有
-- permanent 概念），因此把 expiring_available 回填为 available。条件保证重跑不
-- 覆盖已经维护过的拆分。
update credit.credit_account
set expiring_available = available_amount
where expiring_available = 0 and permanent_available = 0 and available_amount > 0;

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'credit.credit_account'::regclass and conname = 'credit_account_split_nonnegative'
  ) then
    alter table credit.credit_account add constraint credit_account_split_nonnegative
      check (permanent_available >= 0 and expiring_available >= 0);
  end if;
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'credit.credit_account'::regclass and conname = 'credit_account_available_split'
  ) then
    alter table credit.credit_account add constraint credit_account_available_split
      check (available_amount = permanent_available + expiring_available);
  end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- 2. credit.credit_grant：每一笔发放（expiring 或 permanent）。
--    expiring：expires_at 非空；permanent：expires_at 为 NULL。
--    消费/过期在 available/used/expired 三个桶之间搬移；revoke 只减 available。
-- ---------------------------------------------------------------------------
create table if not exists credit.credit_grant (
  grant_id text primary key,
  account_id text not null references credit.credit_account(account_id) on delete cascade,
  source_type text not null,
  source_biz_id text not null default '',
  grant_kind text not null default 'expiring',
  initial_amount numeric(20,4) not null,
  available_amount numeric(20,4) not null,
  used_amount numeric(20,4) not null default 0,
  expired_amount numeric(20,4) not null default 0,
  frozen_amount numeric(20,4) not null default 0,
  -- permanent 时为 NULL；expiring 时非空。
  expires_at timestamptz,
  status text not null,
  operator_id text not null default '',
  reason text not null default '',
  created_at timestamptz not null default now(),
  constraint credit_grant_source_type_valid check (source_type in ('admin_grant', 'refund', 'promo')),
  constraint credit_grant_kind_valid check (grant_kind in ('permanent', 'expiring')),
  constraint credit_grant_kind_expiry check (
    (grant_kind = 'permanent' and expires_at is null)
    or (grant_kind = 'expiring' and expires_at is not null)
  ),
  constraint credit_grant_status_valid check (status in ('active', 'exhausted', 'expired', 'revoked')),
  constraint credit_grant_amounts_nonnegative check (
    initial_amount > 0 and available_amount >= 0 and used_amount >= 0
    and expired_amount >= 0 and frozen_amount >= 0
  ),
  constraint credit_grant_amounts_within_initial check (
    available_amount + used_amount + expired_amount + frozen_amount <= initial_amount
  )
);

comment on table credit.credit_grant is
  'One grant. expiring grants have expires_at and are consumed FEFO; permanent grants have NULL expires_at and are consumed last.';
comment on column credit.credit_grant.source_biz_id is
  'Admin idempotency key (or future refund/promo business id); unique per account/source when non-empty.';
comment on column credit.credit_grant.status is
  'active -> exhausted/expired/revoked. expired is set by lazy/force expiry; revoked when a full revoke empties the grant.';

-- 兼容旧版本 038：把 expires_at 放开为可空，并补 grant_kind（旧行全部是 expiring）。
alter table credit.credit_grant alter column expires_at drop not null;
alter table credit.credit_grant add column if not exists grant_kind text not null default 'expiring';
comment on column credit.credit_grant.grant_kind is
  'permanent (expires_at NULL, never expired) or expiring (expires_at NOT NULL).';

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'credit.credit_grant'::regclass and conname = 'credit_grant_kind_valid'
  ) then
    alter table credit.credit_grant add constraint credit_grant_kind_valid
      check (grant_kind in ('permanent', 'expiring'));
  end if;
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'credit.credit_grant'::regclass and conname = 'credit_grant_kind_expiry'
  ) then
    alter table credit.credit_grant add constraint credit_grant_kind_expiry
      check (
        (grant_kind = 'permanent' and expires_at is null)
        or (grant_kind = 'expiring' and expires_at is not null)
      );
  end if;
end;
$$;

-- FEFO 主索引：包含 active 的 expiring 与 permanent。expires_at ASC 时 PostgreSQL
-- 默认 NULLS LAST，permanent（NULL）自然排在 expiring 之后。
create index if not exists credit_grant_account_active_expires_idx
  on credit.credit_grant (account_id, expires_at, created_at, grant_id)
  where status = 'active';

-- 懒过期扫描索引：只包含 expiring，permanent 永不进入过期扫描。
-- 旧版本 038 的索引没有 grant_kind 谓词，因此先 drop 再创建，保证存量库升级后
-- 索引定义一致。
drop index if exists credit.credit_grant_account_expiring_idx;
create index if not exists credit_grant_account_expiring_idx
  on credit.credit_grant (account_id, expires_at, created_at, grant_id)
  where status in ('active', 'exhausted') and grant_kind = 'expiring';

-- 发放幂等的数据库兜底：同一账户同一 source_type 下 source_biz_id 唯一。
create unique index if not exists credit_grant_source_biz_uidx
  on credit.credit_grant (account_id, source_type, source_biz_id)
  where source_biz_id <> '';

-- 回填 next_expiry_at：只处理 next_expiry_at is null 的账户，重跑不覆盖已维护的值。
-- 只取 expiring active grant；permanent 不参与。
update credit.credit_account a
set next_expiry_at = active.next_expiry
from (
  select account_id, min(expires_at) as next_expiry
  from credit.credit_grant
  where status = 'active' and grant_kind = 'expiring'
  group by account_id
) active
where a.account_id = active.account_id and a.next_expiry_at is null;

-- ---------------------------------------------------------------------------
-- 3. credit.credit_ledger：不可变流水。每次 grant/consume/expire/revoke 都写。
--    biz_id 对 spend 是调用方的业务幂等键；对 grant/revoke 是 admin 幂等键；
--    对 expire 是 grant_id（懒过期）或 "force:<key>"（强制过期）。
-- ---------------------------------------------------------------------------
create table if not exists credit.credit_ledger (
  tx_id text primary key,
  account_id text not null references credit.credit_account(account_id) on delete cascade,
  grant_id text references credit.credit_grant(grant_id),
  biz_type text not null,
  biz_id text not null,
  direction smallint not null,
  amount numeric(20,4) not null,
  balance_after numeric(20,4) not null,
  available_after numeric(20,4) not null,
  operator_id text not null default '',
  reason text not null default '',
  created_at timestamptz not null default now(),
  constraint credit_ledger_biz_uniq unique (biz_type, biz_id, grant_id),
  constraint credit_ledger_direction_valid check (direction in (1, -1)),
  constraint credit_ledger_amount_positive check (amount > 0),
  constraint credit_ledger_balances_nonnegative check (balance_after >= 0 and available_after >= 0)
);

comment on table credit.credit_ledger is
  'Append-only credit ledger. (biz_type, biz_id, grant_id) is the idempotency key; no updates/deletes in application code.';
comment on column credit.credit_ledger.direction is
  '1 = credit increase, -1 = credit decrease.';
comment on column credit.credit_ledger.biz_type is
  'grant/revoke/expire for admin/lifecycle ops; a caller-supplied business type (e.g. mcp_call) for spend.';
comment on column credit.credit_ledger.balance_after is
  'Account total_amount after this row (per-row for multi-grant operations).';
comment on column credit.credit_ledger.available_after is
  'Account available_amount after this row (per-row for multi-grant operations).';

-- 流水分页：按 (created_at, tx_id) 倒序 keyset。
create index if not exists credit_ledger_account_created_idx
  on credit.credit_ledger (account_id, created_at desc, tx_id desc);
