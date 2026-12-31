# ADR：messages 域 Redis / memory / discard 存储后端

状态：**已实现（压测专用）**。适用 issue：#704 压测对比。
范围：`service/messages` 的 `MessageRepository` / `ConversationRepository` / `StateRepository` 三个持久化端口。
**不是生产默认**：默认仍是 `postgres`，行为不变。

## 1. 背景

`service/messages` 的读写路径在 DDD 重构后只依赖 `internal/domain/repository` 的三个端口：

| 端口 | 方法 |
| --- | --- |
| `MessageRepository` | `Append` / `AppendBatch` / `FindBySenderClient` / `ListRange` / `Count` |
| `ConversationRepository` | `Count` / `ListRecent` |
| `StateRepository` | `ListConversationIDs` / `RepairDirect` / `RepairAllDirect` / `LockReadState` / `AdvanceLastReadSeq` / `QueryState` / `QueryStates` / `Bounds` |

生产实现是 `internal/infrastructure/persistence/postgres`（goctl model + group-commit batcher）。要做压测对比，需要把「存储」这个变量单独拿掉，同时保持应用层、gRPC 契约、幂等/seq 语义不变。

新增两个**语义完整**的替代后端（`memory`、`redis`），再加一个**只测写路径上限**的黑洞后端（`discard`）。三者都实现同一组端口，由组合根按配置选择。

## 2. 决策

### 2.1 端口与组合根

- 新增 `application/port.Store`：

  ```go
  type Store interface {
      UnitOfWork
      Messages() repository.MessageRepository
      Conversations() repository.ConversationRepository
      States() repository.StateRepository
  }
  ```

- `postgres.Store` 已天然满足；`memory.Store`、`redisstore.Store`、`discard.Store` 各自实现。
- `ServiceContext.App()` 改为：

  ```go
  store := c.Storage            // 组合根按 Storage.Backend 构造
  if store == nil {             // 单测/集成测试手工构造的 ServiceContext
      store = postgres.NewStore(c.Messages, c.Threads, c.States, c.WriteBatcher)
  }
  ```

  `Storage == nil` 时完全走原有 Postgres 装配，现有测试与默认部署零改动。

- 延迟状态（pipeline 的 state lane）：Postgres 仍用 `stateapply.Applier`；其余后端由 Store 自身实现 `pipeline.StateApplier`。`queue.NewStateProjector` 的入参从具体类型放宽为 `pipeline.StateApplier` 接口。
  - 非 Postgres 后端的 `Append` 在同一把锁 / 同一个 Lua 脚本里推进会话 `max_seq` 与末条 preview；
  - `ApplyBatch` 只补建缺失的 per-user state 行（首建生效、重放幂等）。

### 2.2 配置

```yaml
Storage:
  Backend: postgres          # postgres（默认）| redis | memory | discard
  Redis:
    Addr: ${REDIS_ADDR}      # 留空回落 CacheRedis / REDIS_ADDR
    Password: ${REDIS_PASSWORD}
    DB: ${REDIS_DB}
    KeyPrefix: "agents_im:msg:"
  AllowDiscard: false        # discard 的安全门禁

# 可选 HTTP 探针（/healthz、/readyz）；空值不启动，保持纯 gRPC 形态。
Probe:
  ListenOn: ""
```

- `Backend` 空值 = `postgres`；env `MESSAGES_STORAGE_BACKEND` 覆盖 yaml（与 `MESSAGES_ASYNC_WRITE` 同一套模式）。
- `Storage.Redis` 的 `Addr` / `Password` / `DB` 留空时回落到 `CacheRedis`（`REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB`），复用已有部署配置；`KeyPrefix` 缺省 `agents_im:msg:`，自动补尾冒号。
- Redis 后端使用**独立连接**（配置同源、池参数同 cache：`PoolSize=128`/`MinIdleConns=16`），`Close()` 只关它自己，不影响 cache/async 共用的 `RedisClient`。
- `discard` 必须显式 `AllowDiscard: true`（或 `MESSAGES_STORAGE_ALLOW_DISCARD=true`），否则启动失败。
- 启动日志会打印后端：

  ```
  messages storage backend: postgres
  messages storage backend: memory (single instance, not durable; benchmarks/tests only)
  messages storage backend: redis (db=0 prefix="agents_im:msg:"); ...
  WARNING: messages storage backend: discard (messages are NOT persisted; benchmark write-path upper bound only)
  ```

### 2.3 健康检查

新增可选 HTTP 探针监听（`Probe.ListenOn`），`GET /healthz` 只表示进程存活；`GET /readyz` 按后端给出依赖检查：

- `redis`：`PING` Redis，失败 503（唯一有外部依赖的后端）；
- `memory` / `discard`：进程内后端，恒 ready；
- `postgres`：当前报告 configured（保持现有 gRPC 探针行为）。

默认 `ListenOn: ""` 不启动，因此不改变现有部署的 k8s `tcpSocket` 探针。压测需要 HTTP 探针时：

```yaml
Probe:
  ListenOn: 0.0.0.0:9099
```

并把 Deployment 的 `livenessProbe`/`readinessProbe` 改为 `httpGet: {path: /healthz|/readyz, port: 9099}`（探针端口无需加入 Service）。

## 3. 三种后端的语义

### 3.1 Memory（`internal/infrastructure/persistence/memory`）

- 进程内、并发安全：store 级 `sync.RWMutex`；mark-read 的 `UnitOfWork` 另有一把进程内 `txMu` 串行化。
- seq：每会话单调递增、连续（从 1 开始）；`Append`/`AppendBatch` 在同一把写锁内分配。
- 幂等：`(sender_id, client_msg_id)` → message id；同 payload 重放返回原消息，不同 payload 返回 `ErrIdempotentConflict`；batch 内重复键共享 leader 行。
- 会话/状态/消息同进程：Append 更新 `max_seq` + 末条 preview；`ApplyBatch` 首建 per-user state 行；`RepairDirect`/`RepairAllDirect` 只修单聊（与 Postgres 一致）。
- `Cleanup()` 清空所有实体（压测轮次之间用）；`Ping()` 恒 ready。
- **限制**：单实例，无任何跨进程共享；进程重启即丢；内存随消息量线性增长（没有淘汰）。只用于压测/单测。

### 3.2 Redis（`internal/infrastructure/persistence/redisstore`）

单实例 Redis（standalone；Lua 依赖显式传 KEYS，不支持 Redis Cluster 的跨 slot EVAL）。

Key 布局（`{p}` = `KeyPrefix`）：

| Key | 类型 | 用途 |
| --- | --- | --- |
| `{p}seq:{conversation}` | string | 会话 seq 计数器（Lua 内 `INCR`） |
| `{p}conv:{conversation}` | hash | chat shape + `max_seq` + 末条 preview |
| `{p}convs` | zset | 会话活跃度（`ListRecent`） |
| `{p}msg:{conversation}` | hash | `field=seq -> message JSON`（逻辑键 `msg:{conversation}:{seq}`） |
| `{p}msg:{conversation}:seqs` | zset | seq 索引（`ListRange`） |
| `{p}idem:{sender}\x1f{client}` | string | `message_id|payload_hash`（幂等） |
| `{p}msgindex` | hash | `message_id -> conversation\x1fseq` |
| `{p}msgcount` | string | 全局消息计数（`Count`） |
| `{p}state:{user}\x1f{conv}` | hash | `last_read_seq` / `visible_start_seq` / `updated_at` |
| `{p}stateset:{user}` | set | 用户有状态行的会话集合 |

原子性：

- `Append` / `AppendBatch` 各一个 Lua 脚本：幂等检查 → seq 分配 → 写消息 hash + seq zset → 会话 `max_seq`/preview → 幂等键 → message-id 索引 → 全局计数，一次原子完成。
- batch 先做全量幂等/冲突检查再写，冲突时不落任何一条。
- `Append`/`AppendBatch` 的「JSON 里 seq 还是 0」由 Lua 用 `string.gsub` 注入真实 seq（`"seq":0` 是编码器的固定输出；JSON 字符串里的引号会被转义，不会误替换）。
- 状态：`ApplyBatch` 用 `HSETNX` 语义的脚本首建；`AdvanceLastReadSeq` 用 Lua 取 `max(current, requested, visible_start)`，保证水位只前进。
- `ListRange` 走 seq zset + `HMGET`；未读计数按「seq > max(last_read, visible_start-1) 且 sender != user」扫描该窗口内的消息（O(unread)，压测可接受）。
- `UnitOfWork`：进程内 mutex 串行化 mark-read；**不是分布式事务**。多实例并发 mark-read 仍安全，因为水位写入单调。

多实例：

- 可以多个 messages 实例读同一 Redis：seq 由 Lua/`INCR` 原子分配，不会重号；一个实例写入后另一个实例可读（`FindBySenderClient`/`ListRange`/`QueryState` 都从 Redis 读）。
- 读路径看到的是「已提交的 Redis 写」；没有跨 key 的分布式快照，读到的会话/状态投影可能与正在进行的写相差一个瞬间。

持久化 / eviction 风险：

- 默认 Redis 可能**不持久化**（RDB/AOF 关闭）或配置了 `allkeys-lru` 等淘汰策略：重启/内存压力会丢消息、丢 seq 计数器（丢 seq key 后从会话 `max_seq` 自愈，但已写消息可能丢失）。
- 压测请用**独立 Redis 实例 / 独立 DB + 独立 KeyPrefix**，并设置 `maxmemory-policy noeviction`（或保证内存充足）。
- `msgindex` 与 `idem` 不是 TTL 键：压测后必须清理（见 §5）。生产若要用，需要额外的 TTL/归档策略。
- 不要求跨实例强一致；不用于生产默认。

### 3.3 Discard（`internal/infrastructure/persistence/discard`）

黑洞后端：**不持久化消息**，只保留 seq 计数、幂等元数据、会话/状态水位。用于测「去掉存储之后写路径的上限」。

- `Append`/`AppendBatch`：校验 + 分配 seq + 返回合成 `Message`（public id 正常、内容来自本次请求），不落任何消息。
- 幂等：进程内**有界 LRU + TTL**（默认 100k 条 / 10 分钟）的 `(sender, client_msg_id)` 元数据；同 payload 重放仍 dedup，不同 payload 冲突；被淘汰/过期后按新消息处理。
- `FindBySenderClient`：返回缓存的元数据（body 为空）。
- `ListRange`：恒空页；`Count`：恒 0。
- `Conversation` / `State`：进程内计数器与 map（seq、max_seq、末条 id、read/visible 水位），不访问 PG/Redis。
- 安全门禁：`Storage.AllowDiscard=true` 才可启动；启动日志 WARN；文档与代码注释都标注 benchmark-only。
- **限制**：读路径没有消息可读，未读数只能退化为 seq 距离；不能用于正确性验证/读路径压测。

#### memory vs discard

| | `memory` | `discard` |
| --- | --- | --- |
| 消息 | 完整保留在内存 | 不保留（只留幂等元数据） |
| 读路径 | 完整可用（ListRange/Count/状态投影） | 空/0，不能用于读路径 |
| 隔离对象 | 隔离 PostgreSQL，仍受内存限制 | 隔离 PostgreSQL + 消息内存，只测写路径 |
| 用途 | 单测、单实例功能压测、读路径对比 | 写路径上限（「去掉 DB 后能到多少」） |
| 清理 | 重启进程 / `Cleanup()` | 重启进程 / `Cleanup()` |

### 3.4 与 Postgres 的语义差异

| 维度 | Postgres | memory | redis | discard |
| --- | --- | --- | --- | --- |
| seq 分配 | 会话行锁 + 区间分配（组提交） | 进程内锁 + 计数器 | Lua `INCR` | 进程内锁 + 计数器 |
| seq 连续 | 默认连续；开 `SegmentSize` 可有空洞 | 连续 | 连续（脚本内一次分配） | 连续 |
| 幂等 | DB 唯一键，跨实例 | 进程内 map | Redis key，跨实例 | 有界 LRU/TTL |
| 消息持久化 | 是 | 否 | 取决于 Redis 配置 | 否 |
| 多实例 | 是 | 否 | 读：是；写：seq 原子 | 否 |
| 读路径 | 完整 | 完整 | 完整 | 空 |
| 事务 | 真事务 | 进程内串行化 | 单脚本原子；无跨 key 事务 | 无 |

**仍走 Postgres 的路径**（不在本次三个端口内）：admin 统计/最近会话/按 id 取消息（`AdminGetMessageStats`、`AdminListRecentConversations`、`GetMessageRef`、`AdminGetConversationMessages`）、跨域 ACL/媒体校验。因此非 Postgres 后端下，这些接口读到的仍是 PG 数据，压测报告需注明。

> **更新（issue #704 memory 端到端）**：`Storage.Backend=memory` 下的 public-id 目录与
> 单聊/群聊 ACL 已有内存实现，Send/Pull/State 不再访问 PG 或 social；见
> [msg-memory-mode.md](./msg-memory-mode.md)。上表 admin/GetMessageRef 仍是 PG。

## 4. 测试

### 4.1 Contract 测试

`internal/infrastructure/persistence/storetest` 是后端无关的契约，同一套用例跑 Postgres / memory / Redis：

- `Append` 幂等（同 payload 去重、不同 payload 冲突）、seq 从 1 开始、返回 server 时间；
- `AppendBatch` 连续 seq、重放全去重、batch 内重复键共享 leader；
- `ListRange` asc/desc/limit/空区间与 `IsEnd`/`NextSeq`；
- `FindBySenderClient` 命中/未命中；
- `Count`、`Conversations.Count`/`ListRecent`；
- `QueryState`/`QueryStates`/`Bounds`/`ListConversationIDs`、peer-only 未读、mark-read 事务、水位不回退；
- `ApplyBatch`（实现 `pipeline.StateApplier` 的后端）群聊首建 + 重放幂等；
- 48 个并发 `Append` seq 不重号、1..N 连续。

跑法：

```bash
# memory（默认，无需外部依赖）
go test ./service/messages/internal/infrastructure/persistence/memory/ -count=1

# redis（miniredis，无需本地 Redis）
go test ./service/messages/internal/infrastructure/persistence/redisstore/ -count=1

# postgres（需要 db/migrations 已应用）
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
  go test -tags integration ./service/messages/internal/infrastructure/persistence/postgres/ -count=1
```

另有：

- Redis：`KeyPrefix` 归一化、`Cleanup` 只删本前缀、双 Store 实例共享同一 Redis 时 seq 不重号；
- discard：seq 递增、同 cmid dedup、冲突、LRU 淘汰/ TTL 过期、并发 seq、无持久化；
- 组合根：`TestAppUsesSelectedStorageBackend` 用 `Storage=memory`（`Messages/Threads/States` 全 nil）完整跑 `SendMessage` + state lane + `MarkRead`，证明没有偷偷回落 Postgres；
- 配置：`Storage.Backend` 解析、discard 门禁、env 覆盖、Redis 配置回落、`/readyz` 的 Redis 检查（miniredis 启停）。

### 4.2 验收命令

```bash
go build ./...
go test ./service/msg/... -count=1
go test ./... -count=1
```

## 5. 压测方法

### 5.1 前置

1. 准备一个独立 Redis（或独立 DB），设置 `maxmemory-policy noeviction`，确认内存足够；不要与 cache/async stream 共用前缀。
2. 准备 `Storage` 配置：
   - 基线：`Backend: postgres`（现有行为）
   - Redis：`Backend: redis` + `Redis.Addr` / `DB` / `KeyPrefix`
   - memory：`Backend: memory`
   - 写路径上限：`Backend: discard` + `AllowDiscard: true`
3. 先起一个 **单副本** messages（memory/discard 只能单实例；Redis 可多实例但建议先单实例拿基线）。
4. 记录启动日志里的 `messages storage backend: ...`，确认后端没配错。

### 5.2 场景

| 场景 | 目的 | 注意 |
| --- | --- | --- |
| 单会话固定并发写 | 比较 seq 分配/幂等路径 | 同一 conversation、不同 sender/client_msg_id |
| 多会话固定并发写 | 比较会话创建/索引开销 | 每请求独立 conversation |
| 写 + pull 混合 | 比较读路径 | memory/redis 才有意义 |
| 重复 cmid 重试 | 比较幂等命中路径 | 同 sender/client_msg_id |
| discard | 写路径上限 | 只看写 QPS/延迟，不看读 |

建议每个后端至少跑 3 轮、每轮 60–120s，取稳定段；轮次之间清理数据（见 5.4）。压测工具沿用现有 gRPC/WS 压测脚本（或任何能发 `SendMessage` 的客户端），关键是固定并发数、消息大小、单/群比例、cmid 唯一性策略。

### 5.3 观测

- messages：QPS、p50/p95/p99、错误码分布、CPU/内存、`WriteBatch`/pipeline 指标；
- PostgreSQL：QPS、连接数、CPU、锁等待、WAL（postgres 基线）；
- Redis：`INFO commandstats`（EVAL/HSET/ZADD）、`used_memory`、`instantaneous_ops_per_sec`、慢查询；
- 应用日志：`storage backend`、`pipeline saturated`、`deferred state` 错误。

### 5.4 清理

- **Redis**：用 `KeyPrefix` 精确清理（不要 `FLUSHALL`，避免影响 cache/stream）：

  ```bash
  # 逐 key 删除，兼容 key 中的控制字符/空格；建议在低峰执行
  redis-cli --scan --pattern 'agents_im:msg:*' \
    | while IFS= read -r key; do redis-cli UNLINK "$key" >/dev/null; done
  ```

  或在压测程序里调用 `redisstore.Store.Cleanup(ctx)`（内部就是 `SCAN` + 分批 `DEL`，返回删除 key 数）。每次压测使用不同 `KeyPrefix`（如 `bench:run-20261205:`）可以天然隔离。

- **memory / discard**：进程内数据，重启 pod / 进程即清空；同一进程内跑多轮时调用 `Store.Cleanup(ctx)`。

- **postgres**：沿用现有测试数据清理（按 conversation_id / 时间窗）。

## 6. 回滚

- 默认不配置 `Storage` 或 `Backend: postgres`：行为与改动前完全一致。
- 已切到 Redis：把 `Backend` 置回 `postgres`（或清空 `MESSAGES_STORAGE_BACKEND`）重启即可；Redis 里的数据是可丢弃的压测数据，不需要迁移。
- 已切到 memory/discard：同样改配置重启；两者都不持久化，不存在回滚数据问题。
- 异步写（`MESSAGES_ASYNC_WRITE=redis-stream`）与存储后端正交：异步 consumer 落库时使用当前选中的 Store；回滚存储后端不会影响 stream 配置。

## 7. 限制与风险汇总

1. **不是生产方案**：memory/discard 单实例、无持久化；Redis 后端依赖外部 Redis 的持久化/淘汰配置。
2. **读路径不完整**：discard 没有消息可读；admin/public-id 路径即使在其他后端下也仍读 Postgres。
3. **Redis 不是分布式事务**：单脚本原子，但 `UnitOfWork` 只是进程内串行化；多实例 mark-read 依赖水位单调而非锁。
4. **Redis Cluster 不支持**：Lua 显式传多个 key，未使用 hash tag；只支持 standalone/主从。
5. **未读计数 O(unread)**：Redis 与 memory 都按窗口扫描消息；极大未读窗口的读压测会偏慢（这也是与 PG SQL 计数的差异点，报告需注明）。
6. **幂等索引无 TTL**（Redis/memory）：长时间运行的 Redis 会持续增长；压测后清理，生产需另设 TTL/归档。
7. **没有做跨后端数据迁移**：后端切换等于换一份数据集；压测数据不迁移。
