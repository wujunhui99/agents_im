# messages Redis seq 分配器（issue #704 方案 B）

> 状态：已实现（默认 `postgres`，行为不变；`redis` 为可选后端）。
> 相关代码：`service/messages/internal/seqalloc`、`service/messages/internal/writebatch/batch.go`、
> `service/messages/internal/svc/seqallocator.go`、`pkg/observability/metrics.go`。
> 压测工具：`tools/msgsendbench`。

## 1. 结论摘要

- **默认路径没有变化**：`SeqAllocator.Backend` 为空/`postgres` 时仍走
  `conversation_threads` 行锁 + `max_seq = max_seq + N returning max_seq`。
- **redis 后端**：每批一次 `INCRBY <KeyPrefix><conversation_id> N`，返回
  `seq_upper`，本批 seq 为 `[seq_upper-N+1, seq_upper]`。INCRBY 在 Redis 侧原子，
  多实例并发不重号。
- **批量窗口不变**：仍走现有 `writebatch`，`3ms / 32` 条（`DefaultWindow` /
  `DefaultMaxBatch`），没有改窗口和上限；每批只做一次 INCRBY，不是每条一次。
- **空洞是明确允许的**：Redis 分配后 PG 写入失败/回滚时**不回滚 Redis**
  （回滚会让并发写者复用号段，造成重号）。`max_seq` 仍只在本批消息真正写入后、
  同一 PG 事务内推进，所以读模型看到的最大 seq 永远是**已写**水位，不是已分配水位。
- **幂等重放不消耗新 seq**：批次在分配前先用一条 SELECT 解析
  `(sender_account_id, client_msg_id)`，已存在的消息直接返回原始行；只有 `fresh`
  行参与 INCRBY。
- **故障默认 fail-closed**；可选 `fallback_postgres` 回退行锁分配。回退前必须先把
  Redis 计数器抬到 PG 已分配水位（`SyncAtLeast`），否则拒绝回退——否则 Redis 恢复后
  会发出已被 Postgres 写过的 seq。
- **行锁没有消除**：`AdvanceMaxSeq` 仍在写消息的同一事务内执行
  `update conversation_threads set max_seq = greatest(max_seq, $2)`，仍持有会话行锁
  直到提交。压测（§8）没有观察到可重复的吞吐提升；单热点会话的瓶颈是 PG 事务/
  状态管道，不是 seq 计数。
- **可观测**：`agents_im_seq_allocator_{redis,fallback,errors,wasted_seqs}_total`，
  经可选的 `/metrics`（messages probe 监听，仅集群内可抓取）暴露。

## 2. 配置

```yaml
SeqAllocator:
  Backend: postgres | redis        # 默认 postgres
  Redis:
    Addr: ...                      # 留空回落 CacheRedis / REDIS_ADDR
    Password: ...
    DB: 0
    KeyPrefix: "agents_im:seq:"    # 默认值；多实例必须一致
  # redis 分配失败时：fail（默认）| fallback_postgres
  OnRedisError: fail
```

环境变量覆盖（优先级高于 yaml）：

| env | 值 |
| --- | --- |
| `MESSAGES_SEQ_ALLOCATOR_BACKEND` | `postgres` \| `redis` |
| `MESSAGES_SEQ_ALLOCATOR_ON_REDIS_ERROR` | `fail` \| `fallback_postgres` |
| `MESSAGES_SEQ_ALLOCATOR_REDIS_KEY_PREFIX` | 任意 key 前缀（自动补 `:`） |

- 显式 `SeqAllocator.Redis.Addr/Password/DB` 优先；缺省依次回落
  `CacheRedis`、`REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB`。
- 仅 `Storage.Backend=postgres` 时生效。`redis`/`memory`/`discard` 存储后端自己
  分配 seq，不使用 `WriteBatch`；此时若配置 `SeqAllocator.Backend=redis` 只打印一条
  告警，不建立连接。
- 回滚：`MESSAGES_SEQ_ALLOCATOR_BACKEND=postgres`（或把 yaml 改回 postgres），
  不需要改代码/重启之外的额外操作。

## 3. 分配语义

```
批内 fresh 行数 = N
seq_upper = INCRBY agents_im:seq:{conversation_id} N
本批 seq   = [seq_upper - N + 1, seq_upper]   # 按批内顺序分配
```

写批次（`writebatch.executeOnce`，仍是一个 PG 事务）：

1. `FindByIdempotencyKeys`：已提交的 `(sender, client_msg_id)` 直接返回原行，不参与分配；
2. `EnsureConversation`（ON CONFLICT DO NOTHING）+ Redis `INCRBY` 领 N 个号
   （Redis 调用在事务内，紧邻 INSERT；见 §7 优化方向）；
3. 一条多行 `INSERT ... RETURNING`；
4. `AdvanceMaxSeq(first+N-1)`：`max_seq = greatest(max_seq, last)`。

第 4 步与第 3 步同一事务：提交失败一起回滚，`max_seq` 不会指向不存在的行；同一事务
也保证读路径（`pull_messages` / unread / lastMessage / markRead 上界）只会看到已写
消息。第 2 步的 Redis 号不会回滚，所以事务回滚后的号成为永久空洞（§5）。

### 读模型

- `conversation_threads.max_seq` 仍是唯一读水位（pull/unread/末条/mark_read 都读它）；
- Redis 分配不直接改 `max_seq`，只有 `AdvanceMaxSeq` 改；因此**不存在**
  “按已分配号段拉取但行还没写”的假水位；
- 空洞只是号不连续，读路径按 `seq <= max_seq` 拉取，不会把空洞当成消息，也不会
  因为空洞而漏掉已写消息（单实例内）。

## 4. 多实例并发

- `INCRBY` 是 Redis 单命令原子操作，每个批次的区间互不重叠；不同实例、不同
  goroutine 都不会拿到同一个 seq。
- 计数器按 `conversation_id` 分 key，不同会话互不影响。
- 集成测试 `TestRedisSeqIntegrationTwoInstances`：两个独立的 `Batcher`（模拟两个
  副本、两条 PG 连接）并发写同一会话 2×100 条，得到 1..200 无重复、无空洞，
  `max_seq = max(seq) = 200`。
- **提交乱序限制**：跨副本时，后领号的批次可能先提交（`AdvanceMaxSeq` 的
  `greatest` 不会回退）。此时一个在窗口内按 `max_seq` 拉取的客户端可能先看到高号段、
  之后低号段才提交，从而漏掉后者。该窗口在既有的 Postgres 号段模式
  （`WriteBatch.SegmentSize > 0`）下同样存在，本方案没有让它变好也没有变坏；
  当前部署 `messages` 是 `replicas: 1` + `Recreate`，同会话写批次在单进程内串行，
  不会出现该乱序。**若将来改成多副本，需要先解决这个水位窗口（例如引入
  “最小在途 seq” 安全水位），再启用 Redis seq。**

## 5. 失败与空洞

| 场景 | Redis | Postgres | 结果 |
| --- | --- | --- | --- |
| 消息 INSERT 失败 / 事务回滚 | 号已消耗，不回滚 | 行未写入，`max_seq` 不变 | 永久空洞；下一批跳过 |
| 23505 幂等竞态重试 | 每次重试重新领号 | 旧号不回滚 | 旧号成为空洞；消息只写一次 |
| 顺序重放（已提交后再发同一 `client_msg_id`） | 不领号 | 不写行 | 返回原行，`Deduplicated=true` |
| Redis 分配失败，`OnRedisError=fail` | 整批失败 | 不写 | 客户端可重试（幂等键安全） |
| Redis 分配失败，`OnRedisError=fallback_postgres` | 计数器抬到 PG 水位后回退 | 行锁分配 | 消息正常写入，seq 可能跳号 |

- 空洞是**允许**的：客户端不得假设 seq 连续，只能按 `seq > cursor` 增量拉取；
  这是与现有 `SegmentSize` 号段模式一致的契约。
- `agents_im_seq_allocator_wasted_seqs_total` 记录“Redis 已分配但事务回滚”的条数，
  便于评估空洞规模；`errors_total` 记录分配失败次数。
- **fallback 的安全条件**：回退用 PG 行锁分配，PG 水位会超过 Redis 计数器；如果
  之后 Redis 恢复并从旧计数器继续发号，就会发出已存在的 `(conversation_id, seq)`，
  轻则被唯一索引拒绝、重则（没有唯一索引的部署）重复。实现因此在回退批次里调用
  `SyncAtLeast(conversationID, 本批上界)`（Lua：`SET key max(current, want)`），
  把计数器抬到 PG 水位；`SyncAtLeast` 失败则整批失败，绝不带着可能重号的计数器继续。
  代价是：**Redis 完全不可用时 fallback 也救不了**（无法抬高计数器）；fallback 只
  覆盖“INCRBY 单次失败但 Redis 仍可写”的抖动/瞬时错误。

## 6. 启动检查与 /readyz

- `Backend=redis` 启动时 PING 一次（3s 超时）：
  - `OnRedisError=fail`：不可达 → 启动失败（fail-closed，不带病接收写入）；
  - `OnRedisError=fallback_postgres`：不可达只告警，进程继续启动（每条消息可回退），
    `/readyz` 把 `seq_allocator_redis` 标为 optional。
- `/readyz` 在启用 redis 分配器时增加 `seq_allocator_redis` 检查（PING）；fail 模式
  下它是必需依赖，fallback 模式下是 optional。
- 启动时尽力读取 `CONFIG GET appendonly / maxmemory-policy`，对
  `appendonly=no` 或非 `noeviction` 打 WARNING：计数器被清空/驱逐会让会话从 1 重新
  发号，和已写数据重号。**生产必须使用持久化 Redis，禁止在不清空 PG 数据的情况下
  清理这些 key。**

## 7. 清理与运维

- 所有 key 带 `KeyPrefix`（默认 `agents_im:seq:`），一个 key = 一个会话：
  `agents_im:seq:single:usr_a:usr_b`、`agents_im:seq:group:grp_x`。
- 清理命令（压测/重构后；生产清理会重置发号，必须同时清空对应 PG 消息，否则重号）：

```bash
redis-cli --scan --pattern 'agents_im:seq:*' | xargs -r redis-cli del
# 或 Go 侧
#   allocator.Cleanup(ctx) -> (deleted int64, err error)
```

- 压测务必使用独立前缀（例如 `bench:wjh-redis-seq:`），避免误删生产计数器。
- 计数器没有 TTL：过期同样会重置发号。

## 8. 压测对比

### 方法

- 工具：`tools/msgsendbench`（直连 messages gRPC，`SendMessage`；同时起一个
  `gateway.v1` BatchPushEvents stub，避免异步投递管道积压干扰写路径）。
- 配置：`WriteBatch: WindowMillis=3, MaxBatch=32`；`Storage.Backend=postgres`；
  单会话（同一对 sender/receiver）单热点；`warmup=2s`，测量窗口 `10s`。
- 每个 A/B 轮次重启 messages、使用全新的 sender/receiver（全新会话）；pg/redis 交替
  执行以抵消宿主机漂移。数据库是本机 Docker Postgres（`reservedseq-pg`，为压测
  设置 `ALTER DATABASE ... SET synchronous_commit=off`，仅本机压测库）。
- 宿主机为 macOS + Colima/Docker，且**同一时间有另一个 agent 的压测在跑**，绝对
  数字和方差都受影响；下面的结论只做相对参考。

### 结果（单实例、单热点会话，中位数）

| 后端 | 并发 | RPS（中位） | P50 | P95 | P99 | 错误 |
| --- | --- | --- | --- | --- | --- | --- |
| postgres | c50 | 910（832–1082） | 43.9ms | 104.7ms | 234.1ms | 0 |
| redis | c50 | 1023（885–1195） | 39.8ms | 92.7ms | 201.8ms | 0 |
| postgres | c200 | 884（500–1232，8 轮合并） | 214.5ms | 569.6ms | 827.6ms | 0 |
| redis | c200 | ≈776（433–1270，7 轮合并，另有 1 轮因宿主机抖动产生 18k 客户端超时被剔除） | 325.1ms | 766.5ms | 841.3ms | 0（有效轮） |

- 每次 `max_seq == SELECT count(*) FROM messages`（所有轮次），说明 Redis 分配 +
  `AdvanceMaxSeq` 与 PG 行数一致，没有重号/漏写。
- c200 方差极大（同一后端 433–1270 RPS），**pg 与 redis 的差异落在宿主机噪声内**：
  没有可重复的提升，也没有可重复的退化。c50 的 redis 中位数略高（+12%），但单轮
  波动 ±20%，不足以归因于分配器。
- 分配器指标：每次成功批次 `seq_allocator_redis_total +1`；`wasted_seqs_total` 为 0
  （无失败批次）；`errors_total` 为 0。

### 为什么没有提升（行锁仍存在）

- `AdvanceMaxSeq` 仍然在每批的 PG 事务里执行一次
  `update conversation_threads set max_seq = greatest(max_seq, $2)`，**仍持有会话行锁
  直到提交**。Redis 只是把“领号”从这条 UPDATE 里拿掉，事务里仍有一条针对同一行的
  UPDATE；单实例下同会话批次本来就被 batcher 串行化，因此关键路径几乎没变。
- 轮询 `pg_stat_activity`（c200、12s、5 次/秒）没有观察到持续的 Lock wait；
  一次 c200 运行中 `tup_updated` 仅 +616（`UpdateAfterMessage` 的
  `where max_seq = seq` 守卫让绝大多数 state 事件 no-op），说明当前瓶颈是
  PG 事务吞吐 / 提交与状态管道，而不是 seq 计数本身。
- 结论：**本方案的价值是“多实例下 seq 分配不依赖会话行锁、INCRBY 原子不重号”，
  不是单实例单会话的吞吐**。单热点会话的吞吐要提升，需要缩短/去掉行锁关键路径
  （例如异步推进 `max_seq`，但必须证明读路径不漏消息；本轮按要求没有做）。
- 优化方向（未实现）：把幂等预检和 INCRBY 移到 PG 事务外，事务内只做
  INSERT + `AdvanceMaxSeq`，可缩短锁持有时间；代价是每批多一次只读 SELECT，
  且并发重复竞态会多浪费号段。当前压测显示单实例收益有限，因此没有为它增加复杂度。

## 9. 测试

```bash
# 单元测试（含并发 100/500、连续性、重放、fail/fallback、空洞、max_seq 读路径）
go test ./service/msg/... -count=1

# 真实 PG + Redis 集成测试（需要 DATABASE_URL 指向已迁移库、REDIS_ADDR 可达）
DATABASE_URL='postgres://agents_im:agents_im@127.0.0.1:55432/agents_im?sslmode=disable' \
REDIS_ADDR=127.0.0.1:6379 \
  go test -tags integration ./service/messages/internal/writebatch/ -run RedisSeq -count=1
```

覆盖点：

- `seqalloc`：key 前缀归一化、区间连续、100 goroutine × 5 并发不重号、
  `SyncAtLeast` 只升不降、Redis 宕机报错、`Cleanup` 只删本前缀；
- `writebatch`：每批一次 INCRBY（32/5 两批 → counts `[32 5]`）、500 并发 seq
  1..500 唯一且连续、跨会话计数器独立、幂等重放不消耗号、fail-closed 不写行、
  fallback 抬升计数器且恢复后不重号、fallback 无 `SyncAtLeast` 时拒绝、PG 插入失败
  留下空洞且 `max_seq` 不前进、读路径 `max_seq == max(seq)` 且所有已写行都
  `seq <= max_seq`；
- `svc`：默认值、env 覆盖、回落到 CacheRedis、redis 缺地址启动失败、未知枚举失败；
- `observability`：四个指标出现在 `/metrics` 文本中；
- 集成：两个 Batcher 并发同一会话 200 条唯一连续、真实 INCRBY 重放不消耗、
  真实 INSERT 失败留空洞、真实 fallback 把 Redis 计数器抬到 PG 水位。

## 10. 已知限制

1. **空洞**：Redis 分配后失败/重试会留下永久空洞；客户端不能假设 seq 连续。
2. **行锁仍在**：`AdvanceMaxSeq` 仍锁会话行；本方案不承诺单实例吞吐提升（实测无）。
3. **跨副本提交乱序窗口**：多副本时可能出现“高号段先提交”，按 `max_seq` 拉取的
   客户端在该窗口内可能漏掉后提交的低号段；当前部署单副本，不受影响。启用多副本前
   必须先解决安全水位。
4. **Redis 持久化是硬要求**：计数器丢失 = 重号；必须 AOF/持久化 Redis，且不得在
   保留 PG 数据时清理 seq key。启动只告警、不阻断（受管 Redis 可能禁用 CONFIG）。
5. **fallback 不是万能**：Redis 完全不可用时无法 `SyncAtLeast`，回退批次会失败；
   fallback 只能兜住“INCRBY 单次失败、Redis 仍可写”的抖动。
6. 压测环境为共享的 macOS/Colima 主机，绝对 RPS 不代表生产容量。
