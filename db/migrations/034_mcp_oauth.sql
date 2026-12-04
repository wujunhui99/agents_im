-- 034_mcp_oauth.sql — MCP OAuth 2.1 授权服务器与无状态 MCP Gateway（issue #704 P1）。
--
-- 目标：
--   1. OAuth 2.1 AS（client_credentials / authorization_code + PKCE / refresh_token）
--      所需的 client、授权码、token、consent 表；
--   2. MCP Gateway 每次 tools/call 的审计表。
--
-- 刻意 **不** 建 mcp_sessions：MCP 2026-07-28 是无状态传输（server/discover +
-- 每请求自包含），没有 initialize 握手，也就没有可持久化的 session。
--
-- 令牌安全：
--   · oauth_tokens 只存 token 的 sha256（access JWT 与 refresh 不透明串都算 hash），
--     token 明文只在签发响应里出现一次；
--   · oauth_authorization_codes 只存 code 的 sha256；
--   · 明文 secret 仍只存在 agent_credentials.secret_hash（bcrypt，P0 已上线），本迁移
--     不新增任何 secret 列。
--
-- 在线 / 幂等：
--   · 全部 create table if not exists / create index if not exists；
--   · oauth_clients 从 agent_credentials 幂等回填（on conflict do nothing），已有
--     Agent 立刻具备 client_credentials 能力；redirect_uris 默认空数组，PKCE 客户端
--     需要运维显式写入白名单（P1 不提供 DCR）；
--   · 迁移不修改 032 的 agent_credentials / agent_profiles，也不改 accounts。
--
-- 回滚（应用回滚到 P0；先下线 mcp-gateway 与 oauth 服务）：
--   drop table if exists mcp_tool_calls;
--   drop table if exists oauth_consents;
--   drop table if exists oauth_tokens;
--   drop table if exists oauth_authorization_codes;
--   drop table if exists oauth_clients;
-- 回滚不触碰 agent_credentials（P0 数据保留）。

-- ---------------------------------------------------------------------------
-- 1. oauth_clients：每个 Agent 账号自己的 OAuth client（client_id = agt_ public_id，
--    与 agent_credentials.client_id 一致）。client_credentials 的 secret 在
--    agent_credentials；本表只放授权服务器的客户端元数据。
-- ---------------------------------------------------------------------------
create table if not exists oauth_clients (
  client_id text primary key references agent_credentials(client_id) on delete cascade,
  account_id text not null references accounts(account_id) on delete cascade,
  client_name text not null default '',
  -- redirect_uris 是 JSON 字符串数组；authorization_code 的 redirect_uri 必须与其中
  -- 某个值逐字节相等（严格白名单）。
  redirect_uris jsonb not null default '[]'::jsonb,
  -- grant_types 是 JSON 字符串数组，例如 ["client_credentials","authorization_code","refresh_token"]。
  grant_types jsonb not null default '["client_credentials"]'::jsonb,
  -- scopes 是空格分隔的允许 scope 集合（与 agent_credentials.scopes 同格式）。
  scopes text not null default '',
  token_endpoint_auth_method text not null default 'client_secret_basic',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  revoked_at timestamptz,
  constraint oauth_clients_client_id_not_blank check (client_id <> ''),
  constraint oauth_clients_redirect_uris_array_check check (jsonb_typeof(redirect_uris) = 'array'),
  constraint oauth_clients_grant_types_array_check check (jsonb_typeof(grant_types) = 'array'),
  constraint oauth_clients_auth_method_check check (
    token_endpoint_auth_method in ('client_secret_basic', 'client_secret_post')
  )
);

create index if not exists oauth_clients_account_idx
  on oauth_clients (account_id);

comment on table oauth_clients is
  'OAuth 2.1 client metadata for an Agent (client_id = agt_ public id). Client secrets live in agent_credentials.';

-- 幂等回填：已存在的 Agent 凭证自动成为 client_credentials 客户端。
-- redirect_uris 保持空数组，授权码/PKCE 客户端由运维显式补白名单。
insert into oauth_clients (client_id, account_id, grant_types, scopes)
select c.client_id, c.account_id, '["client_credentials"]'::jsonb, c.scopes
from agent_credentials c
where c.revoked_at is null
on conflict (client_id) do nothing;

-- ---------------------------------------------------------------------------
-- 2. oauth_authorization_codes：authorization_code + PKCE（S256 强制）的一次性授权码。
--    只存 code_hash；used_at 用于原子消费（单次使用）。
-- ---------------------------------------------------------------------------
create table if not exists oauth_authorization_codes (
  code_hash text primary key,
  client_id text not null references oauth_clients(client_id) on delete cascade,
  account_id text not null references accounts(account_id) on delete cascade,
  redirect_uri text not null,
  code_challenge text not null,
  code_challenge_method text not null default 'S256',
  scope text not null default '',
  expires_at timestamptz not null,
  used_at timestamptz,
  created_at timestamptz not null default now(),
  constraint oauth_authorization_codes_hash_not_blank check (code_hash <> ''),
  constraint oauth_authorization_codes_pkce_s256_check check (code_challenge_method = 'S256'),
  constraint oauth_authorization_codes_challenge_not_blank check (code_challenge <> ''),
  constraint oauth_authorization_codes_expiry_check check (expires_at > created_at)
);

create index if not exists oauth_authorization_codes_client_idx
  on oauth_authorization_codes (client_id);

create index if not exists oauth_authorization_codes_account_idx
  on oauth_authorization_codes (account_id);

create index if not exists oauth_authorization_codes_expires_idx
  on oauth_authorization_codes (expires_at);

comment on table oauth_authorization_codes is
  'One-time PKCE (S256) authorization codes. Only the SHA-256 hash of the code is stored.';

-- ---------------------------------------------------------------------------
-- 3. oauth_tokens：access / refresh token 的哈希台账。
--    access token 是 JWT（自包含），refresh token 是不透明随机串；两者都只存 hash。
--    revoked_at 支持 /oauth/revoke 与 refresh 轮换；replaced_by_hash 记录轮换链。
-- ---------------------------------------------------------------------------
create table if not exists oauth_tokens (
  token_hash text primary key,
  token_type text not null,
  account_id text not null references accounts(account_id) on delete cascade,
  client_id text not null references oauth_clients(client_id) on delete cascade,
  scope text not null default '',
  audience text not null default '',
  expires_at timestamptz not null,
  revoked_at timestamptz,
  replaced_by_hash text,
  created_at timestamptz not null default now(),
  constraint oauth_tokens_hash_not_blank check (token_hash <> ''),
  constraint oauth_tokens_type_check check (token_type in ('access', 'refresh')),
  constraint oauth_tokens_expiry_check check (expires_at > created_at)
);

-- token hash 是主键，天然有唯一索引（对应「索引：token hash」要求）；
-- 下面两条是 client / agent account 维度的运营查询索引。
create index if not exists oauth_tokens_client_idx
  on oauth_tokens (client_id);

create index if not exists oauth_tokens_account_idx
  on oauth_tokens (account_id);

create index if not exists oauth_tokens_expires_idx
  on oauth_tokens (expires_at);

comment on table oauth_tokens is
  'Hashed OAuth access/refresh tokens. Access tokens are HS256 JWTs; only their SHA-256 hash is stored.';

-- ---------------------------------------------------------------------------
-- 4. oauth_consents：Agent 对某个 client + scope 集合的同意（authorize 页勾选后写入）。
-- ---------------------------------------------------------------------------
create table if not exists oauth_consents (
  account_id text not null references accounts(account_id) on delete cascade,
  client_id text not null references oauth_clients(client_id) on delete cascade,
  scope text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (account_id, client_id)
);

comment on table oauth_consents is
  'Per (account, client) scope consent recorded by the /oauth/authorize consent screen.';

-- ---------------------------------------------------------------------------
-- 5. mcp_tool_calls：MCP Gateway 每次 tools/call 的审计（成功/失败/拒绝/限流都落库）。
--    account_id 存 Agent 的 agt_ public id（MCP token 只带 public id，内部 account_id
--    不写进 token，避免内部 id 外泄）；索引按 (account_id, tool, created_at)。
-- ---------------------------------------------------------------------------
create table if not exists mcp_tool_calls (
  call_id bigint generated always as identity primary key,
  account_id text not null,
  client_id text not null default '',
  tool text not null,
  scope text not null default '',
  args_digest text not null default '',
  status text not null,
  error_code text not null default '',
  duration_ms bigint not null default 0,
  trace_id text not null default '',
  created_at timestamptz not null default now(),
  constraint mcp_tool_calls_account_id_not_blank check (account_id <> ''),
  constraint mcp_tool_calls_tool_not_blank check (tool <> ''),
  constraint mcp_tool_calls_status_check check (
    status in ('ok', 'error', 'denied', 'rate_limited')
  ),
  constraint mcp_tool_calls_duration_check check (duration_ms >= 0)
);

create index if not exists mcp_tool_calls_account_tool_idx
  on mcp_tool_calls (account_id, tool, created_at desc);

create index if not exists mcp_tool_calls_created_idx
  on mcp_tool_calls (created_at desc);

comment on table mcp_tool_calls is
  'Audit row for every MCP tools/call. account_id is the agt_ public id carried by the OAuth token.';
