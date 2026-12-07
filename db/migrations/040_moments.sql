-- 040_moments.sql — 「朋友动态」(moments) 数据层。
--
-- 语义：一条动态 (moments) 属于一个作者，可带 0..9 张图片 (moment_media)，
-- 可被点赞 (moment_likes) 和评论 (moment_comments)。可见范围 visibility：
--   1 = public  (公开：任何已登录账号可见)
--   2 = friends (仅朋友：作者 + accepted 好友可见；默认值)
--   3 = private (仅自己：只有作者可见)
-- 可见性判定完全在 social-rpc 的 moments logic 层做（复用 friendships 关系），
-- 本迁移只提供数据与索引；没有数据库行级安全策略，避免与既有连接池/角色冲突。
--
-- 命名：产品名「朋友动态」；moments 只是代码内部名。
--
-- 约束与设计：
--   · moments.public_id (mom_...) 是唯一对外标识（pkg/publicid + 031 的
--     agents_im_public_id() 函数）；id 是内部雪花/自增主键，不出服务边界。
--   · author_id 沿用 account_id 的 text 形态（013/018/033 先例），对 accounts
--     不建外键：账号删除只软删 profile，历史动态仍需保留可读。
--   · 图片引用 moment_media.media_id bigint，对齐 media_objects.media_id
--     (021/023 把媒体主键统一为 snowflake bigint)；不建外键，media 有独立
--     GC/保留策略，动态侧只做引用与失效降级。
--   · 点赞/评论计数不落冗余列：读时 count(*)，避免并发写计数漂移；分页查询
--     用 (moment_id) 索引 + 一次批量聚合，页面大小 ≤ 50。
--   · 删除动态/评论都是软删（deleted_at），保留审计与追问能力；软删后作者仍可
--     重新发布同内容，无唯一约束冲突。
--   · 唯一约束 moment_likes (moment_id, account_id)：点赞幂等；取消点赞物理删除。
--   · 评论只支持文本，长度 500 字由应用层与 CHECK 双重约束。
--
-- 在线/幂等：全部 create ... if not exists / add column if not exists，可重复执行；
-- scripts/migrate-postgres.sh 在单个事务里跑（psql -1），失败整体回滚。
--
-- 回滚（只删除 040 新增的对象；先停 social-rpc 的 moments 写入，避免 500）：
--   drop table if exists moment_comments;
--   drop table if exists moment_likes;
--   drop table if exists moment_media;
--   drop table if exists moments;
-- 回滚后其它表完全不受影响；mom_/mcm_ 前缀在 pkg/publicid 里保留不影响旧代码。

-- ---------------------------------------------------------------------------
-- 1. moments：动态主体。
-- ---------------------------------------------------------------------------
create table if not exists moments (
  id bigint generated always as identity primary key,
  public_id varchar(32) not null default agents_im_public_id('mom'),
  author_id text not null,
  content text not null default '',
  visibility smallint not null default 2,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  deleted_at timestamptz,
  constraint moments_content_len check (char_length(content) <= 2000),
  constraint moments_visibility_range check (visibility in (1, 2, 3)),
  constraint moments_public_id_shape check (public_id ~ '^mom_[0-9A-Za-z]{22}$')
);

comment on table moments is
  '「朋友动态」一条动态；visibility 1=public 2=friends 3=private，软删 deleted_at。';
comment on column moments.public_id is
  '对外唯一标识 mom_<22 base62>；id 是内部主键，不出服务边界。';
comment on column moments.author_id is
  '内部 account_id（text，D16 先例）；对外用 pkg/publicid 的 hum_ 公共 id。';

create unique index if not exists moments_public_id_uidx
  on moments (public_id);

-- 动态流：按时间倒序分页（keyset 用 (created_at, id)）。
create index if not exists moments_feed_idx
  on moments (created_at desc, id desc)
  where deleted_at is null;

-- 个人主页/自己的动态：作者维度倒序。
create index if not exists moments_author_feed_idx
  on moments (author_id, created_at desc, id desc)
  where deleted_at is null;

-- ---------------------------------------------------------------------------
-- 2. moment_media：动态图片，position 是 0-based 顺序（≤9）。
-- ---------------------------------------------------------------------------
create table if not exists moment_media (
  id bigint generated always as identity primary key,
  moment_id bigint not null references moments (id) on delete cascade,
  media_id bigint not null,
  position smallint not null,
  created_at timestamptz not null default now(),
  constraint moment_media_position_range check (position >= 0 and position <= 8)
);

comment on table moment_media is
  '动态图片引用：moment_id -> moments.id，media_id -> media_objects.media_id（均为内部 bigint）。';

create unique index if not exists moment_media_moment_position_uidx
  on moment_media (moment_id, position);

create index if not exists moment_media_media_idx
  on moment_media (media_id);

-- ---------------------------------------------------------------------------
-- 3. moment_likes：点赞，幂等唯一键；取消点赞物理删除。
-- ---------------------------------------------------------------------------
create table if not exists moment_likes (
  id bigint generated always as identity primary key,
  moment_id bigint not null references moments (id) on delete cascade,
  account_id text not null,
  created_at timestamptz not null default now()
);

comment on table moment_likes is
  '动态点赞；一个账号对一条动态最多一条，(moment_id, account_id) 保证幂等。';

create unique index if not exists moment_likes_moment_account_uidx
  on moment_likes (moment_id, account_id);

-- ---------------------------------------------------------------------------
-- 4. moment_comments：评论（只支持文本，软删）。
-- ---------------------------------------------------------------------------
create table if not exists moment_comments (
  id bigint generated always as identity primary key,
  public_id varchar(32) not null default agents_im_public_id('mcm'),
  moment_id bigint not null references moments (id) on delete cascade,
  author_id text not null,
  content text not null,
  created_at timestamptz not null default now(),
  deleted_at timestamptz,
  constraint moment_comments_content_len check (char_length(content) between 1 and 500),
  constraint moment_comments_public_id_shape check (public_id ~ '^mcm_[0-9A-Za-z]{22}$')
);

comment on table moment_comments is
  '动态评论；public_id (mcm_...) 是对外唯一标识，deleted_at 软删。';

create unique index if not exists moment_comments_public_id_uidx
  on moment_comments (public_id);

create index if not exists moment_comments_moment_idx
  on moment_comments (moment_id, created_at asc, id asc)
  where deleted_at is null;
