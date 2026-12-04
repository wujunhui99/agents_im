-- 030_drop_account_identifier.sql
--
-- 去掉 accounts.identifier 作为账号标识：email 成为唯一登录/唯一标识。
--
-- 本迁移只做「可逆的收缩」，不删列（回滚仍可读 identifier）：
--   1. 幂等确认 email_normalized 唯一部分索引（014 已建，这里只做断言式重建）；
--   2. 给无邮箱的历史账号（admin / test / agent）回填合成邮箱
--      "<identifier>@test.local"，让它们也能按 email 唯一定位；
--   3. 放开 identifier NOT NULL、删除唯一约束，代码停止读写该列。
--
-- 在线安全（PG16）：
--   · create index if not exists 已存在时是 no-op；
--   · 回填是一条条件 UPDATE，只命中 email_normalized='' 的行，重跑影响 0 行；
--   · alter column drop not null / drop constraint 只改 catalog，短锁；
--   · accounts 当前量级（万级以下）单条 UPDATE 亚秒级。若未来需要在超大表上线，
--     可把回填拆成按 ctid 的分批 UPDATE（本仓库暂无此需要）。
-- 幂等：所有 DDL 均可重复执行，回填带 where 条件。
--
-- 回滚：应用镜像回退后 identifier 列与数据仍在；若新版本期间建过账号
-- （identifier 为 NULL），回滚前先执行：
--   update accounts set identifier = split_part(email_normalized, '@', 1)
--   where identifier is null;
--   alter table accounts alter column identifier set not null;
--   alter table accounts add constraint accounts_identifier_uniq unique (identifier);
-- 详见 docs/design-docs/drop-identifier.md §5。

-- 1. email 唯一索引（014 已建；这里幂等确认，保证升级路径上的库都有）。
CREATE UNIQUE INDEX IF NOT EXISTS accounts_email_normalized_uniq
  ON accounts (email_normalized)
  WHERE email_normalized <> '';

-- 2. 无邮箱账号回填合成邮箱。identifier 此时仍唯一，所以合成邮箱必唯一；
--    not exists 守卫让迁移在「唯一约束已删除 + 手工写入重复 identifier」的
--    重跑场景下也不报错（已存在同邮箱的账号保持原状）。
UPDATE accounts a
SET email_normalized = lower(a.identifier) || '@test.local',
    updated_at = now()
WHERE coalesce(a.email_normalized, '') = ''
  AND coalesce(a.identifier, '') <> ''
  AND NOT EXISTS (
    SELECT 1
    FROM accounts b
    WHERE b.account_id <> a.account_id
      AND b.email_normalized = lower(a.identifier) || '@test.local'
  );

-- 3. identifier 退出唯一键语义：先放开 NOT NULL，再删唯一约束。
ALTER TABLE accounts ALTER COLUMN identifier DROP NOT NULL;
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_identifier_uniq;

COMMENT ON COLUMN accounts.identifier IS
  'Deprecated since #704: 不再读写，账号标识是 email_normalized。保留一版用于回滚，后续迁移删除。';
