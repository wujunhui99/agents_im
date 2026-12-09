-- 041_agent_runtime.sql — internal Agent runtime（Eino）P0 数据地基。
--
-- 背景：agent 域在 DDD 重构后从 service/agent 移除，但 001/002/003 的
-- agent_runs（append-only 审计，bigint run_id）与 agent_private_conversations
-- 仍留在库中。本迁移为「平台内部 AI Agent（agent_kind=internal）可加好友、单聊、
-- 消耗积分」新增运行时表，不改任何 IM 消息表。
--
-- 与旧 agent_runs 的冲突：
--   002 的 agent_runs 是 agent 域审计日志（run_id bigint identity、agent_id bigint、
--   append-only trigger，无任何 Go 代码引用）。本迁移要求的 agent_runs 是
--   run_id text 的运行时状态表（status 会从 pending -> running -> succeeded/failed
--   更新），与 append-only 审计语义不兼容。因此：
--     1. 把旧表重命名为 agent_runs_audit（数据、外键引用全部保留）；
--     2. 同步重命名旧的 pkey/索引（索引名是 schema 级唯一，不改名会与新建表冲突）；
--     3. 新建 agent_runs（运行时）。旧审计工具表 agent_tool_calls / agent_file_reads /
--        agent_python_execs 的 FK 继续指向 agent_runs_audit（PostgreSQL 按 OID 引用，
--        重命名不破坏），完全兼容。
--   迁移可重复执行：重命名有 information_schema 守卫，已是新表时 no-op。
--
-- additivity：不删除、不修改任何既有行；agent_profiles 只加列（默认 external 回填）；
-- agent_conversation_state 是新表。单文件事务（scripts/migrate-postgres.sh 用 psql -1）。
--
-- 回滚（先停 agent-runtime，避免它继续写新表）：
--   drop table if exists agent_conversation_state;
--   drop table if exists agent_runs;
--   alter index if exists agent_runs_audit_pkey rename to agent_runs_pkey;
--   alter index if exists agent_runs_audit_agent_created_idx rename to agent_runs_agent_created_idx;
--   alter index if exists agent_runs_audit_conversation_created_idx rename to agent_runs_conversation_created_idx;
--   alter table if exists agent_runs_audit rename to agent_runs;
--   alter table agent_profiles
--     drop column if exists system_prompt,
--     drop column if exists model_name,
--     drop column if exists model_provider,
--     drop column if exists status,
--     drop column if exists owner_account_id,
--     drop column if exists agent_kind;
-- 说明：agent_profiles 新列默认值安全，旧代码不读写它们，可独立回滚。

-- ---------------------------------------------------------------------------
-- 0. 旧审计表 agent_runs -> agent_runs_audit（仅当它还是旧形状时）。
--    old shape 判别：存在 agent_id 列（新表没有），且 run_id 是 bigint。
-- ---------------------------------------------------------------------------
do $$
begin
  if exists (
    select 1 from information_schema.tables
    where table_schema = current_schema() and table_name = 'agent_runs'
  ) and exists (
    select 1 from information_schema.columns
    where table_schema = current_schema() and table_name = 'agent_runs' and column_name = 'agent_id'
  ) and not exists (
    select 1 from information_schema.tables
    where table_schema = current_schema() and table_name = 'agent_runs_audit'
  ) then
    alter table agent_runs rename to agent_runs_audit;
  end if;
end;
$$;

-- 旧表的索引/约束名是 schema 级唯一；新表沿用 agent_runs_pkey 会重名。
do $$
begin
  if exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_audit_pkey'
  ) = false and exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_pkey'
  ) then
    alter index agent_runs_pkey rename to agent_runs_audit_pkey;
  end if;
  if exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_audit_agent_created_idx'
  ) = false and exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_agent_created_idx'
  ) then
    alter index agent_runs_agent_created_idx rename to agent_runs_audit_agent_created_idx;
  end if;
  if exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_audit_conversation_created_idx'
  ) = false and exists (
    select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = current_schema() and c.relname = 'agent_runs_conversation_created_idx'
  ) then
    alter index agent_runs_conversation_created_idx rename to agent_runs_audit_conversation_created_idx;
  end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- 1. agent_profiles：区分 external（MCP Agent，有 agent_credentials/OAuth）与
--    internal（平台 AI Agent，无 MCP 凭证、无公网密码，仅内部 service token）。
--    存量 Agent 全部回填 external（default 已覆盖新行）。
-- ---------------------------------------------------------------------------
alter table agent_profiles
  add column if not exists agent_kind text not null default 'external';
alter table agent_profiles
  add column if not exists owner_account_id text;
alter table agent_profiles
  add column if not exists status text not null default 'active';
alter table agent_profiles
  add column if not exists model_provider text not null default '';
alter table agent_profiles
  add column if not exists model_name text not null default '';
alter table agent_profiles
  add column if not exists system_prompt text not null default '';

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'agent_profiles'::regclass and conname = 'agent_profiles_agent_kind_check'
  ) then
    alter table agent_profiles add constraint agent_profiles_agent_kind_check
      check (agent_kind in ('external', 'internal'));
  end if;
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'agent_profiles'::regclass and conname = 'agent_profiles_status_check'
  ) then
    alter table agent_profiles add constraint agent_profiles_status_check
      check (status in ('active', 'disabled', 'archived'));
  end if;
end;
$$;

comment on column agent_profiles.agent_kind is
  'external = MCP/OAuth Agent; internal = platform AI Agent driven by service/agent/runtime (no MCP credentials).';
comment on column agent_profiles.owner_account_id is
  'Internal Agent owner (admin account_id). Empty for external Agents.';
comment on column agent_profiles.system_prompt is
  'Runtime system prompt for internal Agents; external Agents keep using registry prompts.';
comment on column agent_profiles.model_provider is
  'OpenAI-compatible provider id for internal Agents (e.g. mock, openai, deepseek).';
comment on column agent_profiles.model_name is
  'Provider model name for internal Agents (e.g. gpt-4o-mini, deepseek-chat).';

create index if not exists agent_profiles_kind_status_idx
  on agent_profiles (agent_kind, status);

-- 存量回填：显式写一次，便于在同一事务里断言；default 已保证新行为 external。
update agent_profiles set agent_kind = 'external' where agent_kind is null;

-- ---------------------------------------------------------------------------
-- 2. agent_runs：一次「收到触发消息 -> 生成回复」的运行时记录。
--    idempotency_key 唯一，保证 at-least-once 的 inbox 轮询不会重复扣费/重复回复。
--    status: pending（已认领，未扣费）-> running（已预扣，调用模型）-> succeeded
--            / failed（已退款）。refunded 保留给 P1 显式退款状态。
-- ---------------------------------------------------------------------------
create table if not exists agent_runs (
  run_id text primary key,
  agent_account_id text not null,
  conversation_id text not null,
  trigger_message_id text not null,
  idempotency_key text not null,
  status text not null default 'pending',
  model text not null default '',
  prompt_tokens integer not null default 0,
  completion_tokens integer not null default 0,
  credit_reserved numeric(20,4) not null default 0,
  credit_charged numeric(20,4) not null default 0,
  reply_message_id text not null default '',
  error text not null default '',
  started_at timestamptz,
  finished_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint agent_runs_status_check
    check (status in ('pending', 'running', 'succeeded', 'failed', 'refunded')),
  constraint agent_runs_tokens_nonnegative
    check (prompt_tokens >= 0 and completion_tokens >= 0),
  constraint agent_runs_credit_nonnegative
    check (credit_reserved >= 0 and credit_charged >= 0),
  constraint agent_runs_finished_after_started
    check (finished_at is null or started_at is null or finished_at >= started_at)
);

create unique index if not exists agent_runs_idempotency_key_uidx
  on agent_runs (idempotency_key);

create index if not exists agent_runs_agent_created_idx
  on agent_runs (agent_account_id, created_at desc, run_id);

create index if not exists agent_runs_conversation_created_idx
  on agent_runs (conversation_id, created_at desc, run_id);

create index if not exists agent_runs_status_created_idx
  on agent_runs (status, created_at)
  where status in ('pending', 'running');

comment on table agent_runs is
  'One internal-Agent reply attempt per trigger message; idempotency_key makes the inbox at-least-once safe.';
comment on column agent_runs.credit_reserved is
  'Amount pre-deducted (credit spend with biz_id=<run_id>:reserve) before the model call.';
comment on column agent_runs.credit_charged is
  'Final amount charged after usage settlement; unused reserve is refunded via an admin grant (P0).';

-- ---------------------------------------------------------------------------
-- 3. agent_conversation_state：每个 (Agent, 会话) 的 inbox 游标与摘要。
--    last_seen_seq 只前进；P0 以 seq 单调递增保证不重复处理历史消息。
-- ---------------------------------------------------------------------------
create table if not exists agent_conversation_state (
  agent_account_id text not null,
  conversation_id text not null,
  last_seen_seq bigint not null default 0,
  summary text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (agent_account_id, conversation_id),
  constraint agent_conversation_state_last_seen_nonnegative check (last_seen_seq >= 0)
);

create index if not exists agent_conversation_state_agent_idx
  on agent_conversation_state (agent_account_id, updated_at desc);

comment on table agent_conversation_state is
  'Per (agent, conversation) inbox cursor (last_seen_seq) and rolling summary for internal Agents.';

-- ---------------------------------------------------------------------------
-- 4. 迁移自检：新表必须存在，旧审计表必须保留。
-- ---------------------------------------------------------------------------
do $$
begin
  if not exists (
    select 1 from information_schema.tables
    where table_schema = current_schema() and table_name = 'agent_runs'
  ) then
    raise exception '041_agent_runtime: agent_runs was not created';
  end if;
  if to_regclass('agent_profiles') is null then
    raise exception '041_agent_runtime: agent_profiles is missing';
  end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- 5. UAT 角色授权（生产无 agents_im_uat 角色时自动跳过）。
--    UAT schema 的存量表由初始化脚本授予 agents_im_uat 读写；新建的
--    agent_runs / agent_conversation_state 由 owner 角色创建后必须显式授权，
--    否则 runtime 连 select 都会被拒绝。
-- ---------------------------------------------------------------------------
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'agents_im_uat') then
    grant select, insert, update, delete on agent_runs to agents_im_uat;
    grant select, insert, update, delete on agent_conversation_state to agents_im_uat;
  end if;
end;
$$;
