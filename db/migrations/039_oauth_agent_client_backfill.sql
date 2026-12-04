-- 039_oauth_agent_client_backfill.sql — 回填注册/轮换后缺失的 Agent OAuth client。
--
-- 背景：034 只在迁移当时从 agent_credentials 回填了一次 oauth_clients；此后
-- POST /agent/auth/register 与 POST /agent/credentials/rotate 只写
-- agent_credentials。oauth_tokens.client_id 外键到 oauth_clients(client_id)，
-- 于是新注册 / 轮换后的 Agent 用 client_credentials 换 token 时落库失败：
--
--   insert or update on table "oauth_tokens" violates foreign key constraint
--   "oauth_tokens_client_id_fkey" (SQLSTATE 23503)
--
-- 应用侧修复让注册 / 轮换在同一个事务里 upsert source='agent' 的 oauth_clients
-- 行；本迁移负责补齐修复上线前已经缺失的存量行。
--
-- 回填规则：
--   · 只回填未撤销的 agent_credentials（与 034 的 active 语义一致）；已撤销凭证
--     不再签发 token，后续 rotate 时由应用侧 upsert 重建 client；
--   · 只处理 accounts.account_type = 2 的 Agent 账号；
--   · client_id = agent_credentials.client_id（agt_ public id）；
--   · account_id = agent_credentials.account_id；
--   · client_name = profiles.display_name（没有 profiles 行时为空串）；
--   · grant_types = ["client_credentials"]，scopes = agent_credentials.scopes；
--   · token_endpoint_auth_method = 'client_secret_post'（与现有
--     client_credentials 校验一致），source = 'agent'，revoked_at = null。
--
-- 幂等 / 不破坏存量：
--   · on conflict (client_id) do nothing：已存在的 Agent client（034 回填或应用侧
--     已补齐）以及 DCR / CIMD client 一律不覆盖；
--   · 迁移只做 INSERT ... SELECT，不改列、不删行，可重复执行；
--   · 单文件事务（scripts/migrate-postgres.sh 以 psql -1 执行），失败整体回滚。
--
-- 回滚（先下线 identity / oauth 服务，避免新的注册 / 轮换继续写入）：
--   delete from oauth_clients oc
--   using agent_credentials c
--   where oc.client_id = c.client_id and oc.source = 'agent';
-- 说明：该语句会同时删除 034 回填的 Agent client（039 无法区分哪些行由本次
-- 迁移插入），只有确认要回到「Agent 没有 oauth_clients 行」的旧行为时才执行；
-- source 为 dcr / cimd 的客户端不受影响。

insert into oauth_clients (
  client_id,
  account_id,
  client_name,
  redirect_uris,
  grant_types,
  scopes,
  token_endpoint_auth_method,
  source,
  revoked_at
)
select
  c.client_id,
  c.account_id,
  coalesce(p.display_name, ''),
  '[]'::jsonb,
  '["client_credentials"]'::jsonb,
  c.scopes,
  'client_secret_post',
  'agent',
  null
from agent_credentials c
join accounts a
  on a.account_id = c.account_id
 and a.account_type = 2
left join profiles p
  on p.account_id = c.account_id
where c.revoked_at is null
on conflict (client_id) do nothing;
