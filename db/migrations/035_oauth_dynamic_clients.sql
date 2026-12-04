-- 035_oauth_dynamic_clients.sql — OAuth 动态客户端注册 DCR（RFC 7591）与
-- CIMD（Client ID Metadata Document）所需的 oauth_clients 扩展。
--
-- 背景：034 的 oauth_clients 只描述「某个 Agent 自己的 client」：client_id 外键到
-- agent_credentials（因此必然属于一个 Agent），account_id not null，且只允许
-- client_secret_basic / client_secret_post。Codex / Claude / Cursor 等标准 MCP
-- 客户端会先尝试 RFC 7591 动态注册（或在支持时使用 CIMD），它们在注册时还没有
-- 登录，也就不属于任何 Agent。
--
-- 本迁移做四件事：
--   1. 去掉 oauth_clients.client_id -> agent_credentials 的外键：DCR/CIMD 客户端
--      不是 Agent；
--   2. account_id 改为 nullable：动态客户端在注册时不属于任何 Agent，Agent 登录并
--      同意后，account 绑定记录在 oauth_authorization_codes / oauth_tokens /
--      oauth_consents 上；
--   3. 新增 DCR / CIMD 元数据列：client_secret_hash（DCR confidential client 的
--      bcrypt 哈希，明文只返回一次）、client_uri / logo_uri / software_id（RFC 7591
--      展示元数据）、registration_access_token_hash（RFC 7592 预留，本次不发）、
--      source（agent / dcr / cimd）；
--   4. token_endpoint_auth_method 允许 none（public client + PKCE S256）。
--
-- 保留存量数据：034 回填的 Agent 行原样保留，source 通过默认值 + 条件回填变成
-- 'agent'；不改写 account_id，也不删除任何行。
--
-- 在线 / 幂等：
--   · 全部 alter table ... if exists / add column if not exists / drop constraint
--     if exists；约束重建使用同一名称，重复执行结果一致；
--   · 只做 O(1) 的列默认值与条件回填（oauth_clients 是客户端登记表，量级很小）。
--
-- 回滚（先下线 oauth 服务，避免 DCR/CIMD 客户端继续写入）：
--   delete from oauth_clients where source in ('dcr', 'cimd');
--   alter table oauth_clients drop constraint if exists oauth_clients_source_check;
--   alter table oauth_clients drop column if exists source;
--   alter table oauth_clients drop column if exists registration_access_token_hash;
--   alter table oauth_clients drop column if exists software_id;
--   alter table oauth_clients drop column if exists logo_uri;
--   alter table oauth_clients drop column if exists client_uri;
--   alter table oauth_clients drop column if exists client_secret_hash;
--   alter table oauth_clients drop constraint if exists oauth_clients_auth_method_check;
--   alter table oauth_clients add constraint oauth_clients_auth_method_check
--     check (token_endpoint_auth_method in ('client_secret_basic', 'client_secret_post'));
--   -- 仅当已无 account_id 为 null 的行（上面的 delete 已清理 DCR/CIMD）：
--   alter table oauth_clients alter column account_id set not null;
--   alter table oauth_clients add constraint oauth_clients_client_id_fkey
--     foreign key (client_id) references agent_credentials(client_id) on delete cascade;
-- 回滚不触碰 agent_credentials / accounts（P0/P1 数据保留）。

-- ---------------------------------------------------------------------------
-- 1. DCR / CIMD 客户端不是 Agent：去掉 client_id -> agent_credentials 外键。
--    034 未显式命名，PostgreSQL 默认名为 oauth_clients_client_id_fkey。
-- ---------------------------------------------------------------------------
alter table if exists oauth_clients
  drop constraint if exists oauth_clients_client_id_fkey;

-- ---------------------------------------------------------------------------
-- 2. 动态客户端在注册时没有 account；登录授权后才在 code/token/consent 上记录
--    具体 Agent。存量 Agent 行仍然保留 account_id。
-- ---------------------------------------------------------------------------
alter table if exists oauth_clients
  alter column account_id drop not null;

-- ---------------------------------------------------------------------------
-- 3. DCR / CIMD 元数据列。
--    client_secret_hash 只存 bcrypt 哈希；public client（none）为 null。
-- ---------------------------------------------------------------------------
alter table if exists oauth_clients
  add column if not exists client_secret_hash text;

alter table if exists oauth_clients
  add column if not exists client_uri text;

alter table if exists oauth_clients
  add column if not exists logo_uri text;

alter table if exists oauth_clients
  add column if not exists software_id text;

-- RFC 7592 的 registration access token 本次不签发；列先留好，后续加管理端点时
-- 只存哈希，不存明文。
alter table if exists oauth_clients
  add column if not exists registration_access_token_hash text;

-- source 区分三类客户端；默认 'agent' 让 034 的存量行在加列时直接回填。
alter table if exists oauth_clients
  add column if not exists source text not null default 'agent';

-- 显式条件回填（对已有行是 no-op，重申 034 的 Agent 行语义）。
update oauth_clients
set source = 'agent'
where source is null or source = '';

-- ---------------------------------------------------------------------------
-- 4. 认证方式：public client 使用 none + PKCE S256（无 client_secret）。
-- ---------------------------------------------------------------------------
alter table if exists oauth_clients
  drop constraint if exists oauth_clients_auth_method_check;

alter table if exists oauth_clients
  add constraint oauth_clients_auth_method_check
  check (token_endpoint_auth_method in ('client_secret_basic', 'client_secret_post', 'none'));

-- ---------------------------------------------------------------------------
-- 5. source 取值约束 + 运营索引。
-- ---------------------------------------------------------------------------
alter table if exists oauth_clients
  drop constraint if exists oauth_clients_source_check;

alter table if exists oauth_clients
  add constraint oauth_clients_source_check
  check (source in ('agent', 'dcr', 'cimd'));

create index if not exists oauth_clients_source_idx
  on oauth_clients (source);

comment on table oauth_clients is
  'OAuth 2.1 client metadata: Agent clients (source=agent, account_id bound, secret in agent_credentials), DCR clients (source=dcr, secret hash in client_secret_hash) and CIMD clients (source=cimd, client_id is the HTTPS metadata document URL).';

comment on column oauth_clients.source is
  'Client origin: agent (pre-provisioned Agent), dcr (RFC 7591 dynamic registration) or cimd (client_id is a Client ID Metadata Document URL).';

comment on column oauth_clients.client_secret_hash is
  'bcrypt hash of a DCR confidential client secret. The plaintext secret is returned only once by POST /oauth/register.';

