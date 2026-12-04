-- 032_agent_identity.sql — Agent 一等公民身份（issue #704 P0）。
--
-- 目标：
--   1. 邮箱唯一性从「全局唯一」改为「同一账号类型（人类/Agent）内唯一」：
--      同一邮箱可以同时存在 1 个人类 + 1 个 Agent；
--   2. 新增 agent_profiles（Agent 公开资料）与 agent_credentials（MCP 客户端凭证）。
--
-- 既有 account_type 语义保持不变（禁止改写存量账号）：
--   0 = admin, 1 = user, 2 = agent, 3 = test
-- 人类（human）= 0/1/3；Agent（agent）= 2。唯一索引把 account_type 归一成
-- 逻辑分类表达式（2 -> 'agent'，其余 -> 'human'），不改变 account_type。
-- 之所以不直接在原始 smallint 上建唯一索引：admin/user/test 是人类的三种角色，
-- 如果按原始值建唯一键，同一邮箱仍可同时存在 admin、user、test 三个人类账号，
-- 违背「1 个人类 + 1 个 Agent」的语义。归一化后的唯一键就是设计文档里的
-- unique(account_type_class, email_normalized)；不新增生成列，避免 ADD COLUMN
-- 触发表重写。
--
-- 在线/幂等：
--   · 先查重；有冲突直接 RAISE，整个迁移事务回滚（psql -1），不会留下半成品；
--   · drop index if exists / create table if not exists / create ... if not exists
--     全部可重复执行；
--   · 唯一索引使用 IMMUTABLE 表达式，不新增列、不回写 accounts 行、不改 account_type；
--   · 迁移只删除旧的全局邮箱唯一索引并新建分类唯一索引。
--
-- 回滚（应用回退前先清理同邮箱的 Agent，否则全局唯一索引建不起来）：
--   delete from agent_credentials;
--   delete from agent_profiles;
--   delete from auth_credentials where account_id in (
--     select account_id from accounts where account_type = 2
--   );
--   delete from profiles where account_id in (
--     select account_id from accounts where account_type = 2
--   );
--   delete from accounts where account_type = 2;
--   drop index if exists accounts_account_type_email_uniq;
--   create unique index if not exists accounts_email_normalized_uniq
--     on accounts (email_normalized) where email_normalized <> '';
--   drop table if exists agent_credentials;
--   drop table if exists agent_profiles;
-- 应用回退到按 email 单类型查询（旧 GetUserByEmail 已是 human 语义）。

-- ---------------------------------------------------------------------------
-- 0. 迁移前查重：同一人类/Agent 分类内不允许出现重复邮箱。
--    旧全局唯一索引存在时这里必然通过；重复执行同一迁移也必然通过。
-- ---------------------------------------------------------------------------
do $$
declare
  conflict_kind text;
  conflict_email text;
  conflict_count bigint;
begin
  select kind, email_normalized, count(*)
  into conflict_kind, conflict_email, conflict_count
  from (
    select
      case when account_type = 2 then 'agent' else 'human' end as kind,
      email_normalized
    from accounts
    where coalesce(email_normalized, '') <> ''
  ) grouped
  group by kind, email_normalized
  having count(*) > 1
  limit 1;

  if conflict_count is not null then
    raise exception
      '032_agent_identity: duplicate email % within account kind % (% rows); resolve before migrating',
      conflict_email, conflict_kind, conflict_count
      using hint = 'Keep at most one human and one agent account per normalized email.';
  end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- 1. 删除全局邮箱唯一索引，改为按 human/agent 分类唯一。
-- ---------------------------------------------------------------------------
drop index if exists accounts_email_normalized_uniq;

-- 同一分类（human/agent）内 email 唯一。空串表示「没有邮箱」，不参与唯一。
-- 表达式与 pkg/model.AccountKindForDB 保持一致：2=agent，0/1/3=human。
create unique index if not exists accounts_account_type_email_uniq
  on accounts (
    (case when account_type = 2 then 'agent' else 'human' end),
    email_normalized
  )
  where email_normalized <> '';

-- ---------------------------------------------------------------------------
-- 2. agent_profiles：Agent 的公开资料（与 accounts/profiles 分离，人类资料不变）。
-- ---------------------------------------------------------------------------
create table if not exists agent_profiles (
  account_id text primary key references accounts(account_id) on delete cascade,
  description text not null default '',
  capabilities jsonb not null default '[]'::jsonb,
  model text not null default '',
  metadata jsonb not null default '{}'::jsonb,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint agent_profiles_capabilities_array_check check (jsonb_typeof(capabilities) = 'array'),
  constraint agent_profiles_metadata_object_check check (jsonb_typeof(metadata) = 'object')
);

comment on table agent_profiles is
  'Agent-only public profile (description/capabilities/model/metadata); one row per account_type=agent account.';

-- ---------------------------------------------------------------------------
-- 3. agent_credentials：Agent 的 MCP client 凭证；secret 只存 bcrypt 哈希。
--    client_id 复用 Agent 的对外 public_id（agt_...），与 OAuth token 的
--    client_id 一致；一个 Agent 同时最多一条未撤销凭证。
-- ---------------------------------------------------------------------------
create table if not exists agent_credentials (
  client_id text primary key,
  account_id text not null references accounts(account_id) on delete cascade,
  secret_hash text not null,
  secret_algo smallint not null default 1,
  scopes text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  revoked_at timestamptz,
  constraint agent_credentials_secret_hash_not_blank check (secret_hash <> ''),
  constraint agent_credentials_scopes_not_blank check (scopes <> '')
);

create index if not exists agent_credentials_account_idx
  on agent_credentials (account_id);

create unique index if not exists agent_credentials_account_active_uidx
  on agent_credentials (account_id)
  where revoked_at is null;

comment on table agent_credentials is
  'Agent MCP client credentials. secret_hash is bcrypt; the plaintext secret is returned once at register/rotate.';
