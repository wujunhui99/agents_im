-- 042_llm_admin.sql — Admin 端 LLM 供应商管理 + Token 统计的数据地基。
--
-- 背景：041 的 agent_runs 已记录 prompt_tokens/completion_tokens，但无法区分
-- provider，也没有 cached_tokens（DeepSeek prompt cache 命中量）。Admin 需要
-- 新增/编辑/禁用供应商并统计按 provider/model/agent 的 token 与积分消耗。
--
-- 安全边界（与 API/UI 一致）：
--   * API Key 永远不落库：只写 per-provider K8s Secret
--     `llm-<provider-id>-api-key`（key 名 `api-key`）；
--   * llm_providers 只保存 secret_name 与 key_last4，接口只返回 `****<last4>`；
--   * 任何日志/trace/错误/HTTP 响应都不得包含完整 key。
--
-- 本迁移只做加法：agent_runs 加列（默认值安全回填），新建 llm_providers。
-- 不删除、不修改任何既有行。可重复执行（if not exists / 幂等回填）。
--
-- 回滚（先停用 Admin 写路径，再执行）：
--   drop table if exists llm_providers;
--   alter table if exists agent_runs
--     drop column if exists cached_tokens,
--     drop column if exists provider;
--   delete from schema_migrations where version = '042_llm_admin.sql';
-- 说明：agent_runs 新列默认值安全，旧 runtime 不读写它们，可独立回滚。

-- ---------------------------------------------------------------------------
-- 1. agent_runs：provider（模型供应商 id）与 cached_tokens（prompt cache 命中）。
--    存量行 provider=''、cached_tokens=0；统计接口按 provider 分组时把 '' 作为
--    「未知/历史」分组展示，不伪造历史 provider。
-- ---------------------------------------------------------------------------
alter table agent_runs
  add column if not exists provider text not null default '';
alter table agent_runs
  add column if not exists cached_tokens integer not null default 0;

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'agent_runs'::regclass
      and conname = 'agent_runs_cached_tokens_nonnegative'
  ) then
    alter table agent_runs add constraint agent_runs_cached_tokens_nonnegative
      check (cached_tokens >= 0);
  end if;
end;
$$;

comment on column agent_runs.provider is
  'LLM provider id that served the run (e.g. deepseek, mock); empty for pre-042 history.';
comment on column agent_runs.cached_tokens is
  'Prompt tokens served from the provider prompt cache; subset of prompt_tokens.';

-- 索引支撑 Admin Token 统计的时间范围 + provider/model/agent 聚合。
create index if not exists agent_runs_created_provider_idx
  on agent_runs (created_at desc, provider);
create index if not exists agent_runs_created_model_idx
  on agent_runs (created_at desc, model);

-- ---------------------------------------------------------------------------
-- 2. llm_providers：Admin 管理的供应商配置。每个 provider 独立 Secret，
--    表里只保存 Secret 名称与 last4，绝不保存 key 明文/密文。
--
--    is_default 表示「Admin 选中的默认供应商」。运行时首期只应用一个 active
--    provider（enabled 且 is_default；没有 default 时取最早启用的一个），但
--    表结构支持多 provider、多模型。
-- ---------------------------------------------------------------------------
create table if not exists llm_providers (
  id text primary key,
  display_name text not null default '',
  base_url text not null default '',
  model text not null default '',
  enabled boolean not null default true,
  is_default boolean not null default false,
  secret_name text not null default '',
  key_last4 text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint llm_providers_id_check
    check (id ~ '^[a-z][a-z0-9-]{1,31}$'),
  constraint llm_providers_key_last4_check
    check (key_last4 = '' or length(key_last4) <= 4)
);

-- 至多一个默认 provider（partial unique index，PG 幂等）。
create unique index if not exists llm_providers_single_default_idx
  on llm_providers ((is_default))
  where is_default;

create index if not exists llm_providers_enabled_idx
  on llm_providers (enabled, is_default, updated_at);

comment on table llm_providers is
  'Admin-managed LLM provider metadata. API keys live only in per-provider K8s Secrets.';
comment on column llm_providers.secret_name is
  'Kubernetes Secret in namespace agents-im, e.g. llm-deepseek-api-key; data key is always api-key.';
comment on column llm_providers.key_last4 is
  'Last 4 characters of the key for masked display only; never a prefix or the full key.';

-- 存量回填（default 已覆盖新行；显式 update 便于断言且重跑 no-op）。
update agent_runs set provider = '' where provider is null;

-- ---------------------------------------------------------------------------
-- 3. 迁移自检。
-- ---------------------------------------------------------------------------
do $$
begin
  if not exists (
    select 1 from information_schema.tables
    where table_schema = current_schema() and table_name = 'llm_providers'
  ) then
    raise exception '042_llm_admin: llm_providers was not created';
  end if;
  if not exists (
    select 1 from information_schema.columns
    where table_schema = current_schema() and table_name = 'agent_runs' and column_name = 'provider'
  ) then
    raise exception '042_llm_admin: agent_runs.provider is missing';
  end if;
  if not exists (
    select 1 from information_schema.columns
    where table_schema = current_schema() and table_name = 'agent_runs' and column_name = 'cached_tokens'
  ) then
    raise exception '042_llm_admin: agent_runs.cached_tokens is missing';
  end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- 4. UAT 角色授权（生产无 agents_im_uat 角色时自动跳过）。
-- ---------------------------------------------------------------------------
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'agents_im_uat') then
    grant select, insert, update, delete on llm_providers to agents_im_uat;
    grant select, insert, update on agent_runs to agents_im_uat;
  end if;
end;
$$;
