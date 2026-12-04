-- 036_account_identities.sql — 人类账号的第三方身份绑定（Google 登录，issue #704）。
--
-- 目标：
--   · 一张 account_identities 表记录「账号 ↔ 外部 OIDC 身份」的绑定：
--     provider（当前只有 'google'）、subject（Google ID token 的 sub）、
--     account_id（FK accounts）、email/email_verified/picture 快照、时间戳；
--   · unique (provider, subject)：一个 Google 身份只能绑定一个账号；
--   · unique (account_id, provider)：一个账号在同一 provider 下只能有一个身份；
--   · 索引 (provider, email)：按 Google 返回邮箱排查绑定关系。
--
-- 边界（与 032/034 一致）：
--   · Agent（account_type=2）不参与 Google 登录，本表只允许指向人类账号；
--     应用层在绑定前校验 account kind，不把 Google 身份绑到 Agent；
--   · 同一邮箱可以同时存在 1 个人类 + 1 个 Agent（032 的分类唯一索引），
--     本表通过 account_id 区分，不会跨类型串号；
--   · 不修改 accounts/profiles/auth_credentials，也不回写存量账号。
--
-- 在线 / 幂等：
--   · create table if not exists / create ... index if not exists，可重复执行；
--   · 没有数据回填，不扫描业务表；重跑只做 no-op；
--   · 先建表再建索引；索引名唯一，冲突时即失败回滚（psql -1 单事务）。
--
-- 回滚（应用回滚到无 Google 登录的版本后）：
--   drop index if exists account_identities_provider_email_idx;
--   drop index if exists account_identities_account_provider_uidx;
--   drop table if exists account_identities;
--   回滚不触碰 accounts/profiles/auth_credentials/agent_*；已创建的人类账号保留
--   （仍可用密码登录，只是失去 Google 绑定）。

-- ---------------------------------------------------------------------------
-- 1. account_identities：外部 OIDC 身份 → 账号。
--    email_verified 记录 Google 返回的 email_verified 快照（必须是 true 才允许
--    自动绑定/建号）；last_login_at 供安全审计与运营查询。
-- ---------------------------------------------------------------------------
create table if not exists account_identities (
  provider text not null,
  -- subject 是提供方稳定用户 id；Google 为 ID token 的 sub，不做邮箱派生。
  subject text not null,
  account_id text not null references accounts(account_id) on delete cascade,
  -- email 是提供方返回并已规范化的邮箱快照；不放真名等 PII 之外的资料。
  email text not null default '',
  email_verified boolean not null default false,
  picture text not null default '',
  created_at timestamptz not null default now(),
  last_login_at timestamptz,
  -- (provider, subject) 天然唯一，主键即满足 unique(provider, subject)。
  primary key (provider, subject),
  constraint account_identities_provider_not_blank check (provider <> ''),
  constraint account_identities_subject_not_blank check (subject <> ''),
  constraint account_identities_account_id_not_blank check (account_id <> '')
);

comment on table account_identities is
  'Bound external OIDC identities (currently Google) for human accounts. Agent accounts never have rows here.';
comment on column account_identities.subject is
  'Provider-stable subject (Google ID token sub). Never derived from email.';
comment on column account_identities.email_verified is
  'Snapshot of the provider email_verified claim at the last login; must be true before binding/creating.';

-- 一个账号在同一 provider 下最多一个身份（unique (account_id, provider)）。
create unique index if not exists account_identities_account_provider_uidx
  on account_identities (account_id, provider);

-- 运营/安全排查：按 provider + email 找绑定。
create index if not exists account_identities_provider_email_idx
  on account_identities (provider, email);
