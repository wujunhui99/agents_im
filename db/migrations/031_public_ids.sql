-- 031_public_ids.sql — 对外 public_id 层（issue #704）。
--
-- 目标：每个对外可见实体都有一列 public_id（<prefix>_<22 base62>），API 只暴露它；
-- 现有雪花主键（accounts.account_id text / groups.group_id text / messages.message_id
-- bigint / media_objects.media_id bigint）继续只做内部 FK、索引与分片键。
--
-- 迁移形状（在线、幂等，可重复执行）：
--   1. 注册 base62 生成函数：gen_random_uuid() 的 16 字节按 Go pkg/publicid 同一
--      字母表（0-9A-Za-z）编码成 22 字符；
--   2. 每张表 add column if not exists public_id varchar(32)（先 nullable，避免
--      ADD COLUMN ... DEFAULT 把同一个默认值填给所有存量行）；
--   3. 只对 public_id is null 的行回填（重跑不重写已有值）；
--   4. 建唯一索引（public_id 是外部唯一标识）；
--   5. 加默认值 + 用「validated CHECK + SET NOT NULL」的在线模式收紧非空
--      （PG12+ 有已校验 CHECK 时 SET NOT NULL 不再全表扫描）；
--   6. 最后再校验一次没有 NULL（失败优先：唯一索引建不起来就整体回滚）。
--
-- 兼容：旧数字 ID 的入站查询路径保留在应用层（180 天过渡期），本迁移不删除、
-- 不改写任何旧主键，也不修改 conversation_id 的 group:<id>/single:<a>:<b> 形状
-- （Phase 2 才换 conv_）。
--
-- 回滚：本文件只新增列/索引/函数。回滚 =
--   drop index if exists <table>_public_id_uidx;
--   alter table <table> drop column if exists public_id;
--   drop function if exists agents_im_public_id(text);
--   drop function if exists agents_im_base62_uuid(uuid);
-- 应用层回滚到按内部 ID 查询即可（旧数字路径始终保留）。

-- ---------------------------------------------------------------------------
-- base62 encoder: uuid (16 random bytes) -> exactly 22 base62 characters.
-- The alphabet must stay byte-identical to pkg/publicid.alphabet.
-- ---------------------------------------------------------------------------
create or replace function agents_im_base62_uuid(input uuid) returns text
language plpgsql immutable as $$
declare
  digits constant text := '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
  bytes bytea := uuid_send(input);
  num numeric := 0;
  quotient numeric;
  remainder numeric;
  encoded text := '';
  i int;
begin
  for i in 0..15 loop
    num := num * 256 + get_byte(bytes, i);
  end loop;
  if num = 0 then
    return repeat('0', 22);
  end if;
  while num > 0 loop
    quotient := div(num, 62);
    remainder := num - quotient * 62;
    encoded := substr(digits, remainder::int + 1, 1) || encoded;
    num := quotient;
  end loop;
  return lpad(encoded, 22, '0');
end;
$$;

-- public_id(prefix) = prefix || '_' || base62(gen_random_uuid()).
-- gen_random_uuid() uses the platform CSPRNG, so backfilled ids are as opaque as
-- the ones the Go services mint at write time.
create or replace function agents_im_public_id(prefix text) returns text
language sql volatile as $$
  select prefix || '_' || agents_im_base62_uuid(gen_random_uuid())
$$;

comment on function agents_im_base62_uuid(uuid) is
  'public_id body: 16 random bytes -> 22 base62 chars (alphabet 0-9A-Za-z), shared with pkg/publicid';
comment on function agents_im_public_id(text) is
  'mint a <prefix>_<22 base62> public id; used as the column default and by the 031 backfill';

-- ---------------------------------------------------------------------------
-- accounts.public_id (hum_)
-- ---------------------------------------------------------------------------
alter table accounts add column if not exists public_id varchar(32);

update accounts
set public_id = agents_im_public_id('hum')
where public_id is null;

alter table accounts alter column public_id set default agents_im_public_id('hum');

create unique index if not exists accounts_public_id_uidx on accounts (public_id);

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'accounts'::regclass and conname = 'accounts_public_id_not_null'
  ) then
    alter table accounts add constraint accounts_public_id_not_null
      check (public_id is not null) not valid;
  end if;
end;
$$;
alter table accounts validate constraint accounts_public_id_not_null;
alter table accounts alter column public_id set not null;

-- ---------------------------------------------------------------------------
-- groups.public_id (grp_)
-- ---------------------------------------------------------------------------
alter table groups add column if not exists public_id varchar(32);

update groups
set public_id = agents_im_public_id('grp')
where public_id is null;

alter table groups alter column public_id set default agents_im_public_id('grp');

create unique index if not exists groups_public_id_uidx on groups (public_id);

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'groups'::regclass and conname = 'groups_public_id_not_null'
  ) then
    alter table groups add constraint groups_public_id_not_null
      check (public_id is not null) not valid;
  end if;
end;
$$;
alter table groups validate constraint groups_public_id_not_null;
alter table groups alter column public_id set not null;

-- ---------------------------------------------------------------------------
-- messages.public_id (msg_) — the API field is server_msg_id
-- ---------------------------------------------------------------------------
alter table messages add column if not exists public_id varchar(32);

update messages
set public_id = agents_im_public_id('msg')
where public_id is null;

alter table messages alter column public_id set default agents_im_public_id('msg');

create unique index if not exists messages_public_id_uidx on messages (public_id);

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'messages'::regclass and conname = 'messages_public_id_not_null'
  ) then
    alter table messages add constraint messages_public_id_not_null
      check (public_id is not null) not valid;
  end if;
end;
$$;
alter table messages validate constraint messages_public_id_not_null;
alter table messages alter column public_id set not null;

-- ---------------------------------------------------------------------------
-- media_objects.public_id (med_)
-- ---------------------------------------------------------------------------
alter table media_objects add column if not exists public_id varchar(32);

update media_objects
set public_id = agents_im_public_id('med')
where public_id is null;

alter table media_objects alter column public_id set default agents_im_public_id('med');

create unique index if not exists media_objects_public_id_uidx on media_objects (public_id);

do $$
begin
  if not exists (
    select 1 from pg_constraint
    where conrelid = 'media_objects'::regclass and conname = 'media_objects_public_id_not_null'
  ) then
    alter table media_objects add constraint media_objects_public_id_not_null
      check (public_id is not null) not valid;
  end if;
end;
$$;
alter table media_objects validate constraint media_objects_public_id_not_null;
alter table media_objects alter column public_id set not null;
