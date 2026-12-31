# ADR：public-id enrichment 的进程内 L1 缓存

状态：**已实现**。适用 issue：#704（messages public-id enrichment 热路径）。
范围：`service/messages` 的读/投递路径把 sender / receiver / group / trigger 的**内部 id**
映射成对外 `public_id` 的那一步（`internal/publicmap` + `pkg/publicid/pg.Directory`）。

## 1. 背景

消息行只拥有自己的 `public_id`（`server_msg_id`）。sender、receiver、group、trigger
属于其它领域，只能在读/投递时经共享的 public-id 只读目录（`publicidpg.Directory`）
批量查 PostgreSQL 的 `accounts` / `groups` / `messages`。

`SendMessage` 一次会走 **两次** enrichment：

| 调用点 | 作用 |
| --- | --- |
| `application/command/send_message.go`（持久化之后、投递之前） | 推送事件里的跨域 public id |
| `logic/send_message_logic.go`（构造响应之前） | 响应里的跨域 public id |

单聊下每次 enrichment 只有 accounts 一个非空桶（group / trigger 为空），所以是
**每条消息 2 条 `select ... where account_id = any($1)`**；群聊再加 groups/trigger。
即使 messages 域切到 `memory` 后端，这两条 SQL 仍会打到 PostgreSQL。

优化前 CPU profile（本机、memory 后端、c50）：

```
publicmap.(*Enricher).Enrich                     47.58% cum
  publicid/pg.(*Directory).AccountPublicIDs      47.00% cum
    sqlx.(*commonSqlConn).QueryRowsCtx           46.81% cum
      database/sql ... pgx.(*Conn).Query         39.65% cum
syscall.rawsyscalln                              54.55% flat   ← 网络读写
```

2000 条消息对应的 PG 计数：`pg_stat_user_tables.seq_scan` +4000，
`pg_stat_database.xact_commit` +4153 —— 与“2 条 SELECT × 2000”完全吻合。

## 2. 决策

**只做进程内 L1，不做 Redis L2。** public_id 是可重建的展示层映射，进程重启后重新
预热即可；多加一层 Redis 只会把“PG 往返”换成“Redis 往返 + 序列化”，而本轮要验证的
是“去掉目录查询后 publicmap 还是不是瓶颈”。若 L1 之后仍有冷启动/多实例穿透，再考虑 L2。

### 2.1 为什么可以长缓存

迁移 031 在**建行时**写入 `public_id`（列默认值 `agents_im_public_id(prefix)`），
`internal id -> public id` **一旦生成不可变**。因此 positive 条目永远不会“变错”，TTL
只用于限制内存，而不是一致性窗口。

负结果（查不到）是唯一会变化的情况：行可能在查询之后才创建。所以负缓存用独立的、
很短的 TTL（默认 30s），既挡住“不存在的 id 反复穿透”，又不会把新建行挡太久。

### 2.2 结构

新增 `publicmap.NewCached(dir, CacheConfig)`：用 `cachedDirectory` 装饰 `Directory`，
`Enricher` 本身完全不变。

- 三类实体各自一个 `localcache.Cache[string]`（account / group / message），
  **互不挤占**：一页 sender 的容量不会淘汰 group 工作集；
- `localcache` 是已有的进程内 LRU + 每 entry TTL 实现（`container/list` + 一把 mutex）；
  本轮给它加了 `PutTTL`（每 entry 独立 TTL，供负缓存）与 `Evictions()`（容量淘汰计数），
  未改变原有 `New`/`Put` 语义；
- 读命中：`map` 查找 + LRU 前移，无网络、无 goroutine；
- 写回填：只回填本次缺失的 id；positive 用 `TTL`，negative 用 `NegativeTTL`；
- 容量：默认 100k accounts / 20k groups / 20k messages，满时按 LRU 淘汰；
- **singleflight**：并发相同的 miss 合并成一次目录查询（key = kind + 排序后的缺失 id 集合）。
  c50 冷启动时 50 个请求同一批 id，只打 1 条 SQL；
- 空列表/空白 id 直接跳过目录调用；重复 id 先去重（`normalizeIDs`，小批量走线性扫描，
  避免热路径上的 map 分配）；
- 目录报错**不缓存**，下一个请求重试（fail-open，行为与之前一致）。

内存上界：每条 entry 约 150–200B（key + value + 过期时间 + list/map 开销），
100k + 20k + 20k 全满约 20–30MB。

### 2.3 配置

```yaml
PublicMapCache:
  Enabled: true
  TTLSeconds: 600
  AccountCapacity: 100000
  GroupCapacity: 20000
  MessageCapacity: 20000
  NegativeTTLSeconds: 30
```

- `Enabled` 用 `*bool`：**缺省即开启**（yaml 整段删除也开启）；显式 `false` 是回滚开关，
  `NewCached` 直接返回不带缓存的 Enricher，行为与优化前逐字节一致。
- `TTLSeconds <= 0` 用默认 600s，有效范围收敛到 1s–24h；`NegativeTTLSeconds <= 0` 用
  默认 30s，且不会超过 TTL。
- 容量 `<= 0` 用默认值。

### 2.4 指标

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `agents_im_publicmap_cache_hit_total` | `kind=account\|group\|message` | 命中 positive 条目，省掉目录查询 |
| `agents_im_publicmap_cache_miss_total` | 同上 | 未命中（并发相同 miss 会被 singleflight 合并成 1 条 SQL） |
| `agents_im_publicmap_cache_negative_total` | 同上 | 命中负缓存（id 查过且不存在） |
| `agents_im_publicmap_cache_evict_total` | 同上 | LRU 容量淘汰（TTL 过期不计） |
| `agents_im_publicmap_cache_size` | 同上 | 当前条目数（gauge） |

命名沿用本仓库的 `agents_im_` 前缀；任务里写的 `publicmap_cache_hit_total` /
`miss_total` / `size` 对应上面的后缀。命中率可按
`hit / (hit + miss)` 计算（positive 映射；负缓存在 `negative` 里单独观测）。

指标只在 **miss 回填**时更新 size/evict，命中路径只做两次 counter `Inc`。

### 2.5 指标暴露

messages 之前没有任何 `/metrics` 监听；本轮把 **opt-in** 的 `Probe.ListenOn` HTTP
监听扩展为 `/healthz` + `/readyz` + `/metrics`，`/metrics` 走
`observability.PrivateMetricsHandler()`（只允许集群内/loopback 调用，公网 ingress 得到
404，与 api-gateway / mcp-gateway 一致）。默认 `Probe.ListenOn: ""` 不启动，不改变现有
纯 gRPC 形态。

## 3. 一致性与边界

- **positive 映射不可变**：缓存不会返回“旧的 public id”；
- **负缓存窗口 ≤ 30s**：一个刚创建、尚未被首次查询到的实体，最多 30s 后可见；
  之前的行为是每次即时查询，所以这是本轮唯一的语义放宽，且只影响展示层
  （解析不到时调用方仍回退到内部 id，与 legacy 兼容逻辑一致）；
- **多副本**：每进程独立预热，无跨副本失效需求（映射不可变）；
- **单实体解析不缓存**：`resolveAccountRef` / `resolveGroupRef` 只在入站是 `hum_`/
  `grp_` public id 时才查库，压测路径（内部 id）根本不触发；媒体 public id 也不在
  本热路径。本轮不扩大缓存面。

## 4. 测试

新增/覆盖：

- `publicmap/cache_test.go`
  - 命中不查目录（第二次 enrich 目录调用数不变）；
  - TTL 过期重查；
  - 负缓存：短窗口内不重查、过期后重查；负条目过期**不影响** positive 条目；
  - 空 id 列表不查目录；单聊不为 group/trigger 发空查询；
  - 重复 id 只查一次；
  - 容量淘汰（LRU 上界 + 被淘汰 id 重新回源）；
  - 并发安全 + singleflight 合并（`-race`，64 goroutine 同时冷启动只 1 次目录调用）；
  - `Enabled: false` 直通、目录错误不缓存、返回值只含已解析 id；
  - 配置默认值/收敛。
- `localcache/localcache_test.go`：`PutTTL` 独立过期、非正 TTL 回退、注入时钟、eviction 计数。
- `config/config_test.go`：部署 yaml 必须下发 600s/30s/100k/20k/20k，且缺省开启、
  显式 false 关闭。
- `svc/storage_test.go`：probe `/metrics` 对私网 200、对公网 404。
- `pkg/observability/metrics_test.go`：五个指标出现在 Prometheus 文本中。

验收命令：

```bash
go build ./...
go test ./service/msg/... -count=1
go test ./service/messages/internal/publicmap/ ./service/messages/internal/localcache/ -race -count=1
go test ./pkg/observability/ ./service/messages/internal/config/ -count=1
```

## 5. 压测

### 5.1 环境与方法

- 单机（Apple Silicon，8 核，macOS），本地 Docker PostgreSQL 16（迁移全部应用，
  accounts 预置 bench sender/receiver）。
- messages **单实例**、`Storage.Backend: memory`、同步写链路、`AllowNonFriendSingleChat: true`
  （单聊压测不依赖 social）、gateway 用空实现的本地 stub（避免投递管道因不可达目标堆积）。
- 直连 gRPC：`tools/msgsendbench -n 2000 -c 50`（每轮全新进程，冷缓存 + 冷 PG 连接池）。
- 前后各 8–13 轮；由于本机同时有其它 agent 的压测在跑（load average ≈ 37 / 8 核），
  绝对 RPS 抖动较大，所以采用 **before/after 交错执行**并取中位数；结论看相对值。

### 5.2 结果（c50 / 2000 条 / 全新进程）

| 指标 | before（基线 d73d53cd） | after（缓存开启） | 变化 |
| --- | --- | --- | --- |
| RPS（中位数） | **1 832** | **18 427** | **≈10.1×** |
| p50 | 11.97 ms | 1.75 ms | ≈6.8× |
| p95 | 37.1 ms | 5.21 ms | ≈7.1× |
| p99 | 380 ms | 29.5 ms | ≈12.9× |
| 错误数 | 0 | 0 | — |
| PG `seq_scan`（accounts/groups/messages） | **4 000 / 2000 条** | **1 / 2000 条（冷启动）**，warm 0 | ≈4000× 查询消除 |
| PG `xact_commit` | 4 153 | 9 | — |

- 缓存命中率：每轮冷启动 **98.75%**（7 900 hit / 100 miss；miss = 50 并发 × 2 个 id，
  被 singleflight 合并成 **1** 条 SQL）；同进程第二轮起 **100%**（8 000 hit / 0 miss）。
- 对照组（同一 after 二进制、`Enabled: false`）：1 501 / 1 511 / 1 589 RPS，中位数 ≈1 511，
  与基线一致。说明 10× 来自缓存本身，而不是 Enrich 的空列表跳过/去重。

### 5.3 CPU profile

同一压测节奏（2000 条/轮，轮间 150ms）采样 20s：

| 函数 | before | after |
| --- | --- | --- |
| `publicmap.(*Enricher).Enrich`（cum） | **47.58%**（4.92s / 40k 条 ≈ 123µs/条） | **3.59%**（0.42s / 146k 条 ≈ 2.9µs/条） |
| `publicid/pg.(*Directory).AccountPublicIDs` | 47.00% | 不在 profile 中 |
| `sqlx.QueryRowsCtx` / `pgx.(*Conn).Query` | 46.81% / 39.65% | 不在 profile 中 |
| `syscall.rawsyscalln` | 54.55% | 30.66% |

enrichment 自身 CPU 每条约从 123µs 降到 2.9µs（≈42×）；服务端每消息总 CPU
约从 259µs 降到 80µs（≈3.2×）。**publicmap 已不再是主瓶颈。**

### 5.4 复现

压测脚手架（`tools/msgsendbench` + 空 gateway stub）是 bench-only、未提交；
`tools/msgsendbench` 与主仓 `tools/` 下的同名工具一致，stub 只实现两个 push RPC 返回空。

```bash
# PG（本地 Docker，端口自定）
for f in db/migrations/*.sql; do docker exec -i <pg> psql -U agents_im -d agents_im -1 -v ON_ERROR_STOP=1 -f - < "$f"; done
# bench 账号
insert into accounts (account_id, email_normalized) values
  ('122378575487144960','bench-sender@example.com'),
  ('122378587482854400','bench-receiver@example.com');

# messages：Storage.Backend=memory + Probe.ListenOn + PublicMapCache.Enabled=true
go build -o /tmp/bench/messages ./service/messages
/tmp/bench/messages -f /tmp/bench/messages.yaml
/tmp/bench/msgsendbench -addr 127.0.0.1:39098 -n 2000 -c 50 -tag run
curl -s http://127.0.0.1:39099/metrics | grep publicmap_cache
```

## 6. 剩余瓶颈

after profile（总样本 11.71s / 20s，73×2000 条）：

```
syscall.rawsyscalln                       30.66% flat   ← gRPC 读写 socket
grpc/internal/transport.(*loopyWriter)    ~21% cum
logic.(*SendMessageLogic).SendMessage     20.84% cum
runtime.mallocgc                           9.22% cum    ← 每条消息的协议/事件对象
encoding/json.Marshal                      1.79% cum
publicmap.Enrich                           3.59% cum    ← 已从 47.6% 降下来
```

1. **gRPC 传输/序列化**成为最大项（socket syscall + loopWriter）。这是协议层成本，
   不是 publicmap；下一步若继续压写路径，应看 protobuf 对象复用、批量 Send、
   或按 CPU profile 打掉 JSON 编码（推送事件目前用 JSON）。
2. **GC / 分配**约 9%：每条消息的 message 实体、pipeline event、public-id map。
3. **enrichment 仍可再省一半**：`SendMessage` 目前 Enrich 两次（command + logic），
   两次都命中缓存后各花一次 map 查找；如果 response 复用 command 的结果可去掉一次
   （属于调用链重构，不在本轮范围）。
4. **冷启动 p99**：before 的 p99 主要是首轮 PG 连接池建立 + 目录查询排队；缓存后
   p99 已从数百 ms 降到 ~30ms，但本机高负载下仍有抖动。
5. 压测工具在 500k 条单轮时触发过 `message pipeline is saturated`（delivery 队列
   4096/8 worker 跟不上 >20k RPS 的注入）；这不是 publicmap 的问题，若要继续提高
   写吞吐，需要单独调 pipeline 容量/批量。

## 7. 回滚

- 配置回滚：`PublicMapCache.Enabled: false`（或删除整段），重启即回到每条消息查目录；
- 代码回滚：`publicmap.NewCached` → `publicmap.New`，其余调用点不变；
- 缓存是纯读投影，不写库、不参与幂等/seq，回滚无数据迁移。

## 8. 限制与未做

- **不做 Redis L2**（本轮明确范围）：L1 冷启动仍会打一次目录查询；多副本各自预热，
  对不存在的 id 每进程最多每 30s 穿透一次；
- 不缓存单实体 `Account/Group/Message` 解析（入站 public id 才触发）；
- 不缓存 media public id（不在本热路径）；
- `size` gauge 包含尚未惰性清理的过期条目（仅用于容量观测，不影响正确性）。
