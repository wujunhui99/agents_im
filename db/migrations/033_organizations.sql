-- 033_organizations.sql — 组织（Organization）数据模型（issue #704）。
--
-- 目标：
--   1. organizations：组织主表（内部 org_id bigint 雪花 + 对外 org_ 公共 id）；
--   2. organization_members：人类/Agent 与组织的多对多成员关系（role/status）；
--   3. groups.org_id：群归属组织。null = 个人/独立群，非 null = 组织群。
--
-- 设计约束（详见 docs/design-docs/organization.md）：
--   · 组织是可选能力：个人模式（单聊、独立群）不创建任何组织记录，groups.org_id
--     为 null 即可；本迁移不会给存量群回填 org_id。
--   · 一个账号可加入多个组织；organization_members 的主键 (org_id, account_id)
--     同时满足「同一组织内成员唯一」。
--   · 人类与 Agent 都是一等成员：外键只到 accounts(account_id)，不区分账户类型。
--   · 成员上限（max_members，默认 200，owner 计入）由应用层在事务内锁组织行并
--     计数保证（SELECT ... FOR UPDATE），本迁移只提供列与约束。
--
-- 在线/幂等：
--   · 新表用 create table if not exists；索引/函数用 if not exists；
--   · groups.org_id 是 nullable add column（PG 只改 catalog，不重写表）；
--   · 外键/检查约束放在 DO 块里按 pg_constraint 判重，可重复执行。
--   · 迁移在单个事务里执行（scripts/migrate-postgres.sh 的 psql -1），失败整体回滚。
--
-- 回滚（应用回退到不写组织字段之后执行）：
--   alter table groups drop constraint if exists groups_org_id_fkey;
--   drop index if exists groups_org_id_idx;
--   alter table groups drop column if exists org_id;
--   drop table if exists organization_members;
--   drop table if exists organizations;
--   回滚只删除 033 新增的对象；031 的 agents_im_public_id() 函数继续保留。

-- ---------------------------------------------------------------------------
-- 1. organizations：组织主表。
-- ---------------------------------------------------------------------------
create table if not exists organizations (
  org_id bigint primary key,
  public_id varchar(32) not null default agents_im_public_id('org'),
  name text not null,
  description text not null default '',
  -- 0 = 无头像哨兵，与 profiles.avatar_media_id（bigint）保持一致。
  avatar_media_id bigint not null default 0,
  -- 默认成员上限 200；owner 也计入该上限。
  max_members integer not null default 200,
  invite_code varchar(32) not null,
  -- 1=active, 2=dissolved（解散后保留行以保留审计；成员查询只认 active）。
  status smallint not null default 1,
  created_by text not null references accounts(account_id) on delete cascade,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint organizations_name_not_blank check (btrim(name) <> ''),
  constraint organizations_max_members_positive check (max_members > 0),
  constraint organizations_status_valid check (status in (1, 2)),
  constraint organizations_public_id_shape check (public_id ~ '^org_[0-9A-Za-z]{22}$')
);

create unique index if not exists organizations_public_id_uidx
  on organizations (public_id);

create unique index if not exists organizations_invite_code_uidx
  on organizations (invite_code);

create index if not exists organizations_created_by_idx
  on organizations (created_by);

comment on table organizations is
  'Organization (team) root. org_id is an internal snowflake; public_id (org_...) is the only external id. max_members defaults to 200 and includes the owner.';
comment on column organizations.max_members is
  'Member cap including the owner; enforced by the app under SELECT ... FOR UPDATE, not by a DB trigger.';
comment on column organizations.status is
  '1=active, 2=dissolved. Dissolved rows are retained; member queries only see active organizations.';

-- ---------------------------------------------------------------------------
-- 2. organization_members：账号 <-> 组织多对多成员关系。
--    primary key (org_id, account_id) 即设计里的 unique(org_id, account_id)。
-- ---------------------------------------------------------------------------
create table if not exists organization_members (
  org_id bigint not null references organizations(org_id) on delete cascade,
  account_id text not null references accounts(account_id) on delete cascade,
  -- 1=owner, 2=admin, 3=member。
  role smallint not null default 3,
  -- 1=active, 2=left, 3=banned。
  status smallint not null default 1,
  joined_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (org_id, account_id),
  constraint organization_members_role_valid check (role in (1, 2, 3)),
  constraint organization_members_status_valid check (status in (1, 2, 3))
);

-- 「我的组织」：按 account_id 查所有 active 关系，org_id 作为覆盖索引列。
create index if not exists organization_members_account_status_idx
  on organization_members (account_id, status, org_id);

-- 组织成员列表/计数：按 org_id + status 过滤（主键已覆盖 org_id 前缀，这里补 status）。
create index if not exists organization_members_org_status_idx
  on organization_members (org_id, status, account_id);

comment on table organization_members is
  'Human and agent memberships are identical; role is owner/admin/member and status is active/left/banned. A single account may belong to many organizations.';

-- ---------------------------------------------------------------------------
-- 3. groups.org_id：群归属组织（nullable）。null 保持个人/独立群语义，
--    不为存量群回填，因此本迁移对现有个人群完全透明。
-- ---------------------------------------------------------------------------
alter table groups add column if not exists org_id bigint;

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'groups'::regclass and conname = 'groups_org_id_fkey'
  ) then
    alter table groups add constraint groups_org_id_fkey
      foreign key (org_id) references organizations(org_id) on delete set null;
  end if;
end;
$$;

-- 组织群列表/组织维度查询；null（个人群）不进入索引，保持索引紧凑。
create index if not exists groups_org_id_idx
  on groups (org_id)
  where org_id is not null;

comment on column groups.org_id is
  'Owning organization (null = personal/independent group). Org groups are only joinable by active members of that organization.';
