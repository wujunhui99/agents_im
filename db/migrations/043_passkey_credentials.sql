-- 043_passkey_credentials.sql — Passkey / WebAuthn 登录凭证。
--
-- 目标：在 auth 域增加 RP 自有的通行密钥能力，复用现有 JWT + 活跃会话签发，
-- 不新建会话体系、不引入身份 SaaS、不做「匿名 Passkey 即创建账号」。
--
-- 设计要点：
--   · passkey_accounts 保存每个 (account_id, rp_id) 的稳定 userHandle。handle 是
--     32 字节 CSPRNG，不含邮箱/PII，多条 credential 复用同一个 handle；登录只按
--     credential_id -> account 解析，客户端传来的邮箱/账号一律不采信。
--   · passkey_credentials 每条 credential 一行。credential_id 全局唯一（bytea 原始
--     值，不做字符串大小写/编码归一）；撤销是软删 revoked_at，保留审计。
--   · rp_id 冗余在两张表：UAT 与 production 必须使用不同 RP ID，后端在验证时还会
--     比较当前配置的 RP ID，避免把另一环境的 credential 混用。
--   · sign_count 用 bigint 存 uint32 认证器计数器（0 合法）；回退检测由应用层做，
--     异常时拒绝登录并记录告警，不在这里静默修正。
--   · 不保存私钥、指纹/人脸、PIN 或 assertion/challenge 原文；challenge 只存在
--     Redis 的短期 ceremony 记录里（TTL、一次性消费）。
--   · fallback 登录方式（密码 / 已验证邮箱）仍由 accounts + auth_credentials 决定，
--     删除最后一个 credential 的保护在应用层检查，本迁移不复制账号主数据。
--
-- 在线 / 幂等：全部 create table if not exists / create index if not exists；
-- 不修改既有表，可重复执行。scripts/migrate-postgres.sh 在单事务里跑，失败整体回滚。
--
-- 回滚（先关闭 PASSKEY_ENABLED 并回滚应用，再执行）：
--   drop table if exists passkey_credentials;
--   drop table if exists passkey_accounts;
-- 回滚只删除 043 新增对象，accounts/auth_credentials/会话数据不受影响；已签发的
-- JWT 仍按既有 TTL/单设备会话合同处理。

-- ---------------------------------------------------------------------------
-- 1. passkey_accounts：每个账号在每个 RP 上的稳定 userHandle。
-- ---------------------------------------------------------------------------
create table if not exists passkey_accounts (
  account_id text not null references accounts (account_id) on delete cascade,
  rp_id text not null,
  user_handle bytea not null,
  created_at timestamptz not null default now(),
  primary key (account_id, rp_id),
  constraint passkey_accounts_rp_id_not_empty check (rp_id <> ''),
  constraint passkey_accounts_user_handle_uniq unique (user_handle),
  constraint passkey_accounts_user_handle_len check (octet_length(user_handle) between 16 and 64)
);

comment on table passkey_accounts is
  'Passkey 账号句柄：account_id + rp_id -> 稳定随机 userHandle（不含 PII）。';
comment on column passkey_accounts.user_handle is
  'WebAuthn user.id：32 字节 CSPRNG，同一账号多条 credential 复用；不能是邮箱或邮箱 hash。';

-- ---------------------------------------------------------------------------
-- 2. passkey_credentials：公钥凭证（无私钥、无生物特征）。
-- ---------------------------------------------------------------------------
create table if not exists passkey_credentials (
  id uuid primary key default gen_random_uuid(),
  account_id text not null references accounts (account_id) on delete cascade,
  rp_id text not null,
  credential_id bytea not null,
  public_key bytea not null,
  sign_count bigint not null default 0,
  transports jsonb not null default '[]'::jsonb,
  aaguid bytea not null default ''::bytea,
  backup_eligible boolean not null default false,
  backup_state boolean not null default false,
  name text not null default '',
  created_at timestamptz not null default now(),
  last_used_at timestamptz,
  revoked_at timestamptz,
  constraint passkey_credentials_credential_id_uniq unique (credential_id),
  constraint passkey_credentials_rp_id_not_empty check (rp_id <> ''),
  constraint passkey_credentials_sign_count_nonneg check (sign_count >= 0),
  constraint passkey_credentials_name_len check (char_length(name) <= 120)
);

comment on table passkey_credentials is
  'WebAuthn 公钥凭证；撤销用 revoked_at 软删，不保存私钥或生物特征。';
comment on column passkey_credentials.credential_id is
  'WebAuthn credential ID 原始字节；全局唯一，避免跨账号覆盖。';
comment on column passkey_credentials.public_key is
  'COSE 公钥字节，仅用于验签；不参与展示。';
comment on column passkey_credentials.sign_count is
  '认证器签名计数器（uint32 范围，0 合法）；回退由应用层判定为克隆风险。';
comment on column passkey_credentials.transports is
  '认证器声明的 transport 列表（JSON 数组：usb/nfc/ble/internal/hybrid），仅用于展示。';
comment on column passkey_credentials.aaguid is
  '认证器 AAGUID（16 字节）；未知/老认证器可为空。';

-- 管理列表 / 登录前查重：只关心未撤销的 credential。
create index if not exists passkey_credentials_account_active_idx
  on passkey_credentials (account_id, created_at desc)
  where revoked_at is null;


-- ---------------------------------------------------------------------------
-- 3. 运行态角色授权：迁移以 postgres 执行，应用以 agents_im_uat / agents_im
--    连接；create table 不会自动给运行态角色 DML 权限。
-- ---------------------------------------------------------------------------
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'agents_im_uat') then
    execute 'grant select, insert, update, delete on passkey_accounts, passkey_credentials to agents_im_uat';
  end if;
  if exists (select 1 from pg_roles where rolname = 'agents_im') then
    execute 'grant select, insert, update, delete on passkey_accounts, passkey_credentials to agents_im';
  end if;
end;
$$;
