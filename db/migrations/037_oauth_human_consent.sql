-- 037_oauth_human_consent.sql — MCP 人类授权（issue #704 human consent）。
--
-- 目标（只加列，不改 034/035 的既有结构与数据）：
--   1. oauth_authorization_codes.act_account_id：授权码由哪个人类账号批准；
--      account_id 仍是实际执行动作的 Agent 账号；
--   2. oauth_tokens.act_account_id：签发的 access/refresh token 对应的
--      「代理链」人类账号（RFC 8693 act claim 的落库镜像）；
--   3. oauth_consents.act_account_id：同意由哪个人类账号给出；
--   4. oauth_tokens(act_account_id) 索引，便于人类撤销其 Agent 的全部 token
--      （P2 运营/撤销路径）。
--
-- 语义：
--   · MCP token 的 sub 仍是 agt_ public id，typ=agent；act.sub 是 hum_ public id。
--     本迁移存的是内部 account_id（不出现在 token 里），签发时再投影成 hum_。
--   · 存量行 act_account_id 为 null：P1 的 Agent 自授权码/token 没有代理人类，
--     读取方必须容忍 null（token claims 不带 act）。
--   · 不新增外键：act 账号被删除时保留审计行（account_id 的外键已在 034 负责级联）。
--
-- 在线 / 幂等：
--   · add column if not exists / create index if not exists，重复执行是 no-op；
--   · 只改 catalog，不重写表，不触碰已有行。
--
-- 回滚（先回退应用镜像；列可保留一个发布周期，下面的语句用于彻底回滚）：
--   drop index if exists oauth_tokens_act_account_idx;
--   alter table oauth_consents drop column if exists act_account_id;
--   alter table oauth_tokens drop column if exists act_account_id;
--   alter table oauth_authorization_codes drop column if exists act_account_id;
-- 回滚不触碰 accounts / agent_profiles / oauth_clients，也不删除任何授权数据。

alter table if exists oauth_authorization_codes
  add column if not exists act_account_id text;

alter table if exists oauth_tokens
  add column if not exists act_account_id text;

alter table if exists oauth_consents
  add column if not exists act_account_id text;

create index if not exists oauth_tokens_act_account_idx
  on oauth_tokens (act_account_id);

comment on column oauth_authorization_codes.act_account_id is
  'Internal account_id of the human who approved this authorization code; account_id is the agent that will act.';

comment on column oauth_tokens.act_account_id is
  'Internal account_id of the human on whose behalf the agent token was issued (act.sub = hum_ public id). Null for legacy tokens.';

comment on column oauth_consents.act_account_id is
  'Internal account_id of the human who granted this consent; account_id is the agent account.';
