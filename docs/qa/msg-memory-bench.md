# messages memory 模式压测（端到端无 PG）

日期：2026-12-05
分支：`refactor/claude/issue-704-msg-memory-complete`
范围：`Storage.Backend=memory` + `PublicMap.Backend=memory`，Send/Pull/State 热路径。
实现说明见 [`docs/design-docs/msg-memory-mode.md`](../design-docs/msg-memory-mode.md)。

> 数据为本机 loopback 实测，不是集群/生产数字。目标是证明「memory 模式不再访问
> PostgreSQL」并给出相对量级，不用于容量规划。

## 1. 环境

| 项 | 值 |
| --- | --- |
| 机器 | Apple M1 Pro，8 vCPU，macOS（darwin/arm64） |
| Go | go1.26.4 darwin/arm64 |
| messages | 本分支编译的 `/tmp/messages-bench`，`ListenOn 127.0.0.1:9098` |
| 客户端 | `scripts/load/msg_grpc_bench`（直连 gRPC，c50） |
| 下行 | 进程内 fake msg-gateway（`BatchPushEvents` 立即返回 delivered） |
| 社交 | memory ACL（seed：1001↔1002 好友；群 5001 成员 1001/1002） |
| 存储 | memory（单实例） |
| 会话 | 单聊 `single:1001:1002`，同一会话 |
| 轮次 | 每次测量都**重启服务**（空 memory store）；每轮 2000 条，预热 20 条不计入；取 5 轮中位数 |

两种目录后端：

| 模式 | `PublicMap.Backend` | 说明 |
| --- | --- | --- |
| **memory（新）** | `memory` | 目录 + ACL 全内存；`DATABASE_URL` 指向**不可达**的 `127.0.0.1:1`，任何 pgx 查询都会失败 |
| **cache（旧）** | `postgres` + `PublicMapCache.Enabled=true` | HEAD 的 publicmap cache 版本；目录首次查询打本地 PG，之后命中 L1 |

cache 基线使用本机临时库 `msg_memory_bench`，只建 `accounts(account_id, public_id)`
并提供 1001/1002 两行；消息本身仍在 memory store。

## 2. 复现命令

```bash
# 1) fake gateway（同时充当 ResourceRPC 的启动探活端点）
go run ./scripts/load/msg_grpc_bench gateway -addr 127.0.0.1:9096

# 2) memory 模式服务（DATABASE_URL 故意不可达）
DATABASE_URL='postgres://nobody:nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1' \
MESSAGES_MEMORY_SEED_FILE=etc/msg-memory-seed.example.json \
PPROF_ADDR=127.0.0.1:6060 \
  go run ./service/messages -f etc/messages.memory.example.yaml

# 3) c50 2000 条
go run ./scripts/load/msg_grpc_bench load \
  -addr 127.0.0.1:9098 -chat single -sender 1001 -receiver 1002 \
  -concurrency 50 -total 2000 -warmup 20 -verify

# 4) cache 基线：同一份 config，把 PublicMap.Backend 改成 postgres，
#    DATABASE_URL 指向有 accounts(1001/1002) 的 PG；或直接用 etc/messages.yaml。
```

## 3. 结果（5 轮中位数）

### 3.1 SendMessage（c50，2000 条/轮，5 次独立冷启动）

| 模式 | RPS | P50 | P95 | P99 |
| --- | --- | --- | --- | --- |
| **memory 目录 + memory ACL（新）** | **26,456** | **1.67 ms** | **3.38 ms** | **4.32 ms** |
| PG 目录 + publicmap cache（旧） | 28,860 | 1.53 ms | 3.32 ms | 3.90 ms |

- 5 轮原始 RPS：memory `25646 / 26374 / 26456 / 29069 / 31487`；
  cache `23207 / 28359 / 28860 / 28887 / 30320`。
- 两者同量级；cache 中位高约 8%，P50 低约 0.13 ms。原因是 cache 命中后不再走
  memory 目录的 map 构建，且 memory store 不挂 `RegisterMessagePublicID`
  （memory 模式要多登记每条消息的 `msg_` id 以支持 trigger 反查）。
  这点差异小于「少一个外部依赖」的收益，且在本机噪声范围内波动。
- 真正差别是依赖面：cache 版本首次查询/负缓存过期仍要 PG；memory 版本从启动到
  压测结束都没有 pgx 查询（`DATABASE_URL` 指向不可达的 `127.0.0.1:1`）。
- 两种模式均 `ok=2000 err=0`；压测后 `max_seq=2050`（预热 20 + 2000），
  说明 seq 连续、无丢失。

### 3.2 PullMessages（c50，200 次/轮，`order=desc limit=50`）

每个服务先写 2050 条再测读；5 次独立冷启动取中位数。

| 模式 | RPS | P50 | P95 | P99 |
| --- | --- | --- | --- | --- |
| memory 目录 + memory ACL | 8,598 | 5.43 ms | 9.13 ms | 10.48 ms |
| PG 目录 + publicmap cache | 8,997 | 4.98 ms | 8.94 ms | 9.72 ms |

### 3.3 GetConversationsSeqState（c50，200 次/轮）

| 模式 | RPS | P50 | P95 | P99 |
| --- | --- | --- | --- | --- |
| memory 目录 + memory ACL | 21,028 | 1.88 ms | 3.77 ms | 4.00 ms |
| PG 目录 + publicmap cache | 22,540 | 2.15 ms | 3.36 ms | 4.01 ms |

## 4. CPU profile（memory 模式）

采集方式：c50 × 150 轮（每轮 2000 条）持续发送，同时
`go tool pprof -seconds=15 http://127.0.0.1:6060/debug/pprof/profile`。

```
Duration: 15.13s, Total samples = 32.03s (211.71%)
```

| 观察项 | 结果 |
| --- | --- |
| `pgx` | **0 samples** |
| `publicidpg`（Postgres 目录） | **0 samples** |
| `database/sql` / `sqlx` | **0 samples** |
| `publicmap.(*Enricher).Enrich` | 0.49 s，1.53% |
| `publicmap/memstore.(*Directory).AccountPublicIDs` | 0.29 s，0.91% |
| `publicmap/memstore.(*Directory).resolveBatch` | 0.29 s，0.91% |
| `memory.(*messageRepository).Append` | 0.72 s，2.25% |
| `memory.(*messageRepository).appendLocked` | 0.35 s，1.09% |
| `publicid.New`（每条消息 crypto/rand 铸造 msg_ id） | 1.88 s，5.87% |
| `publicid.IsPublicID` | 0.61 s，1.90% |
| `syscall`（gRPC 读写） | 10.82 s，33.78% |
| `runtime.gcBgMarkWorker` | 2.77 s，8.65% |

结论：

- 热路径里没有任何 PostgreSQL 驱动 / SQL 目录符号；
- `publicmap` 只剩 `Enricher.Enrich` + 内存目录的 map 查询（合计约 1.5%），
  不是原来的 `publicidpg` 批量 SQL；`publicmap.Cached` 在 memory 模式根本不构造；
- 主要成本是 gRPC syscall（33.8%）、消息 id 的 crypto/rand（5.9%）、GC（~8.7%）
  和 memory store 的锁内写入（2.3%）。

复现 profile 检查：

```bash
go tool pprof -top /path/to/pprof.messages-bench.samples.cpu.pb.gz | grep -Ei 'pgx|publicidpg|database/sql|sqlx'
# 预期无输出
```

## 5. 结论与取舍

1. **依赖消除**：memory 模式用不可达 `DATABASE_URL` 也能完整跑 Send/Pull/State，
   且单元测试 `svc.TestMemoryModeNoPostgres` 把这一点固化为回归保护。
2. **性能**：steady-state 与 publicmap cache 版本同量级（send 中位低约 8%，
   P50 差 ~0.13 ms；pull/state 互有胜负）。cache 版本在 L1 命中时已经很快，
   memory 目录没有数量级提升。memory 模式的价值是去掉 PG 冷查询、负缓存穿透和
   部署依赖，而不是单纯 RPS。
3. **不要在生产用**：memory store/目录/ACL 都是单实例、进程重启即丢；生产默认
   仍是 postgres + Postgres 目录 + social RPC。
4. **限制**：
   - memory 模式不持久化，目录对未 seed 的 public id 无法反查（哈希不可逆）；
   - admin 统计/最近会话/GetMessageRef 仍读 PG（见设计文档 §4）；
   - 图片/文件附件校验仍走 media-rpc（不是 messages 的 PG）；
   - 本次压测只有单聊文本；群聊已由测试覆盖，但未单独压测。
