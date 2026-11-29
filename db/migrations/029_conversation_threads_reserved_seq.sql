-- 把 seq 的「已预留水位」从「最大已写 seq」拆成独立列（issue #704 号段读路径修复）。
--
-- 背景：WriteBatch.SegmentSize 开启后写路径一次领一段 seq（号段预分配），原实现把
-- 这段预留推进记在 conversation_threads.max_seq 上，max_seq 于是变成「已预留上界」。
-- 读路径（unreadCount / maxSeq / lastMessage / markRead 的上界）全部按 max_seq 计算，
-- 于是未读数虚高、会话末条更新失效（UpdateAfterMessage 的 max_seq = seq 守卫打不中）、
-- mark_conversation_as_read 接受的 has_read_seq 上界被放宽。
--
-- 本迁移把两个水位分开：
--   · reserved_seq：已预留上界（每次预留后 >= max_seq）。号段分配（ReserveSeqRange）
--     只推进它；
--   · max_seq：最大已写 seq。每批消息写完后在同一个事务里推进到本批最大 seq
--     （AdvanceMaxSeq），因此读路径语义与未开启号段时一致；
--   · 未开启号段（默认）时 AllocateSeqRange 语义不变，只推进 max_seq；reserved_seq
--     可能暂时落后，下次开启号段时 ReserveSeqRange 的 greatest(reserved_seq, max_seq)
--     会补齐，不需要修数据。
--
-- 在线安全（生产 PG16）：add column 带常量 default 只改元数据、不重写表；回填是一条
-- 只在 reserved_seq < max_seq 时更新的 UPDATE（存量行各更新一次，重跑影响 0 行）。
-- 幂等：add column if not exists + 条件回填 + comment 均可重复执行。

ALTER TABLE conversation_threads
    ADD COLUMN IF NOT EXISTS reserved_seq bigint NOT NULL DEFAULT 0;

-- 存量库：max_seq 在此之前等于「最大已写 seq」，把它抬到预留水位。正常运行时
-- reserved_seq 已经 >= max_seq，这条不会回退任何值，也不会把已发过的号段变窄。
UPDATE conversation_threads
SET reserved_seq = greatest(reserved_seq, max_seq)
WHERE reserved_seq < max_seq;

COMMENT ON COLUMN conversation_threads.reserved_seq IS
    'seq 号段预分配的已预留上界（每次预留后 >= max_seq）；max_seq 仍表示最大已写 seq';
