# messages 写链路优化（issue #704 / P0+P1+P2）

> 环境：腾讯云轻量 `1.15.121.36`（2 vCPU / 3.6 GiB，k3s v1.37.2 单节点，loopback 压测）。
> 目标服务：`agents-im/messages`（写链路）＋ `middleware` 命名空间的 `postgres`（P2）。
> 基线镜像：`ghcr.io/wujunhui99/agents_im/messages:local-6b23ea06`；
> 优化后镜像：`ghcr.io/wujunhui99/agents_im/messages:local-<newsha>`。

本文档分三部分：**改了什么/为什么**、**怎么测出来的**（含前后对比表）、**怎么回滚**。
压测数据表里「优化前」为 lead 在真实集群的实测值（来源已标注），「优化后」一列由 lead
在同一脚本、同一参数、同一天内补齐。

---

## 1. 结论摘要

| 项 | 内容 |
|---|---|
| 改动范围 | 仅 Go 代码 + `deploy/k8s` 的 messages / postgres 配置 |
| 契约变化 | HTTP/WS 路径、字段、消息语义不变；**新增一条业务规则**：单聊要求好友关系（见 §5） |
| 关键路径缩短 | 单条消息的事务语句从 6～8 条降到 2 条（`UPDATE … RETURNING` 分配 seq + `INSERT`） |
| 每消息 RPC | 群聊：`ListMembers` → 命中缓存后 0 次；单聊：新增 `GetFriendship`，命中缓存后 0 次 |
| 观测 | 新增 `agents_im_group_member_cache_total` / `agents_im_relation_cache_total` / `agents_im_messages_state_apply_total` |
| 未做项 | 批量 seq 分配（多行 insert）、content JSON 再编码优化、黑名单（契约缺失）——见 §9 |

---

## 2. 环境与压测参数

```
主机      : 1.15.121.36（VM-0-16-ubuntu, Ubuntu 24.04, 2 vCPU / 3.6 GiB）
k3s       : v1.37.2+k3s1，单节点 control-plane
命名空间  : agents-im（业务）、middleware（PostgreSQL/Redis）
压测脚本  : /tmp/msgload.py（单群，CONC/DUR 环境变量）、/tmp/msgload_multi.py（10 群 / 30 并发）
鉴权      : ADMIN_PW 取自 secret/agents-im-secrets
时长      : 每轮 10s；并发见各表
```

**单聊场景前置条件（新增，务必注意）**：从本轮起单聊要求好友关系，压测账号 A/B 必须
先成为好友，否则全部返回 403（错误码分布会明显异常）。建好友（二选一）：

```bash
# 1) 走业务接口：A 发起请求，B 回加即自动双向 accepted（friends.add_friend 里
#    检测到反向 pending 会同时把两边置 accepted），或 B 直接 accept。
curl -s -X POST https://agtim.io/friends \
  -H "Authorization: Bearer $TOKEN_A" -H 'Content-Type: application/json' \
  -d '{"friend_id":"<USER_B>"}'
curl -s -X POST https://agtim.io/friends \
  -H "Authorization: Bearer $TOKEN_B" -H 'Content-Type: application/json' \
  -d '{"friend_id":"<USER_A>"}'
# 或者（路径参数版）
curl -s -X POST https://agtim.io/friends/requests/<USER_A>/accept \
  -H "Authorization: Bearer $TOKEN_B"

# 2) 校验生效：GET /friends/<对方id> 应返回 is_friend=true
curl -s https://agtim.io/friends/<USER_B> -H "Authorization: Bearer $TOKEN_A"

# 3) 或直接用 friends.v1 EnsureFriendship（幂等，一步建立双向 accepted，仅内部/运维用）
```

会话 id 形如 `single:<较小id>:<较大id>`（顺序以服务端返回为准，`/conversations/seqs`
校验时用返回值，不要自己拼）。

---

## 3. P0：低风险先行

### 3.1 关闭 messages 的逐条 SQL info 日志

- **改动**：`deploy/k8s/etc/messages.yaml`、`etc/messages.yaml`、
  `scripts/dev/etc/messages.yaml.tmpl` 三个文件各加

  ```yaml
  Log:
    Level: error
  ```

- **原理**：go-zero 的 Postgres store 默认把每条 SQL 以 info 级别打到 stdout。写路径每条
  消息 6～8 条 SQL，压测时 2 vCPU 上有可观比例的 CPU 花在日志格式化与写盘（容器日志
  走 k3s 的 json-file + Loki/Alloy 采集，同步成本更高）。
- **预期**：CPU 占用下降，同并发下 P50/P95 改善；错误日志（error 级）与
  `ErrorLogUnaryServerInterceptor` 的 server-fault 日志全部保留，不影响排障。
- **只改 messages**：其它服务的 yaml 一个字没动（避免连带噪声）。
- **验证**：`kubectl -n agents-im logs deploy/messages` 里不再出现 `sql: ...` info 行。
- **回滚**：删掉 `Log` 段（或把 Level 改回 `info`）→ 重启 messages。

### 3.2 群成员校验缓存（Redis）

- **改动**：新增 `service/messages/internal/membercache`、
  `service/messages/internal/groupsrpc/cached.go`（`CachedMemberLister`）、
  `service/messages/internal/rediscache`（共享最小 Redis 适配层），在
  `svc.NewServiceContext` 里包在 `groupsrpc.Client` 外层。
- **key**：`agents_im:group_members:{group_id}`，value 为 JSON `{"members":[...]}`（只存
  active 成员，去重、保序）。
- **为什么不是 `{group_id}:{user_id}` 的布尔值**：写路径不只需要「发送者是不是成员」，
  还需要**完整参与者列表**去铺 `user_conversation_states` 行和下行推送收件人。布尔缓存
  命中后仍然得再调一次 `ListMembers` 才能拿到列表，等于没省 RPC。缓存成员集合后，
  成员判定 = `contains(sender)`，参与者列表直接从缓存取——一次 `GET` 取代一次
  gRPC 往返。这是 issue 里「（或按成员集合版本）」那一支的实现。
- **TTL**：45s（配置可调，代码收敛到 30～60s）。即**成员变更的最终一致窗口 ≤ 45s**：
  被移出的成员最迟 45s 内仍能发消息，新入群成员最迟 45s 后才能发。
- **主动失效**：本轮未接（groups 域无法回调 messages）。`Cache.Invalidate` 已导出，
  后续加事件失效是一行的事。
- **fail-open**：Redis 取/写/解析任一失败都按 miss 处理并 `Errorf` 记录，继续走
  groups-rpc；绝不因为缓存故障拒绝消息。空集合永不信任（否则会拒掉全群）。
- **预期**：群聊写路径少一次 gRPC（原本还有一次跨进程鉴权 + DB 查询），P50 明显下降，
  并发升高时更明显。
- **指标**：`agents_im_group_member_cache_total{result=hit|miss|error}`。
- **回滚**：`GroupMemberCache.Disabled: true`（或删 `CacheRedis` 段）→ 重启，行为回到
  每次都调 groups-rpc。

### 3.3 单聊好友校验 + 关系缓存（新增需求）

- **改动**：新增 `service/messages/internal/friendsrpc`（`Client` + `CachedChecker`）与
  `service/messages/internal/relationcache`；`SendMessage.normalize` 的 single 分支在
  **persist 之前**调用 `requireFriendship`。
- **语义**：`friends.v1.Friends/GetFriendship(sender, receiver).is_friend` 必须为 true，
  否则返回 `Forbidden` → HTTP **403**，文案 `single chat requires friendship`。
  群聊路径完全不变（仍用 `ListMembers` 判成员）。
- **落点保证**：校验在 `normalize` 内，早于 `Pipeline.CheckAdmission` 与 `persist`，
  因此**非好友请求不写库、不消耗 seq、不占幂等键**；客户端加好友后重试同一
  `client_msg_id` 能正常成功（有单测覆盖）。
- **key**：`agents_im:relation:{min(userA,userB)}:{max(userA,userB)}`，value `1`/`0`，
  TTL 60s（顺序无关，双向共用一个 entry）。
- **最终一致窗口**：**加好友后最迟 60s 才能发单聊**；解除好友后最迟 60s 内仍可发。
  后续可在 friends 域变更时发事件主动删 key（`Cache.Invalidate` 已备好）。
- **fail-open**：Redis 故障 → 按 miss 处理并回源 friends-rpc，消息照常发送（有单测）；
  **friends-rpc 本身故障 → 返回 5xx，不放行**（鉴权不能猜）。
- **指标**：`agents_im_relation_cache_total{result=hit|miss|error}`。
- **黑名单**：本轮**不做**。`friends.v1` 当前没有 blocklist 契约，需要先扩协议
  （`BlockUser/ListBlocks` 之类），再在 `requireFriendship` 之后加一层判定。
- **回滚**：`RelationCache.Disabled: true` 只退缓存、不退校验；要整条退掉校验需回滚
  代码（`normalize` 里的 `requireFriendship` 调用）。**注意**：这条是业务规则变更，
  回滚会让非好友单聊重新可用。

---

## 4. P1：关键路径瘦身（两阶段写）

### 4.1 关键路径只留「行锁 + seq 分配 + insert」

- **改动**：
  - `model.ConversationThreadsModel.UpsertAndLock` → **`AllocateSeq`**：
    `update conversation_threads set max_seq = max_seq + 1, updated_at = now()
    where conversation_id = $1 returning max_seq`（会话行不存在时先
    `insert … on conflict do nothing`）。
  - `UpdateAfterMessage` 改为 **`where conversation_id = $1 and max_seq = $2`** 的守卫更新，
    并且从写事务移到异步。
  - `persist()` 只保留：幂等查重 → `AllocateSeq` → `InsertReturning`。
- **原理**：
  - 原事务里 5 件事（锁+分配、insert、`UpsertVisible`(N 行)、`UpsertSenderRead`、
    `UpdateAfterMessage`）全部在会话行锁持有期间完成，同会话并发全堵在这段；
    现在锁只覆盖一条 `UPDATE` + 一条 `INSERT`。
  - 自增式分配比「读 max_seq + 写 max_seq」少一次往返，且**失败回滚不消耗 seq**
    （同事务内自增随回滚撤销），所以不会出现空洞。
  - `visible_start_seq` 语义保持：群聊取 `seq - 1`（即本条之前的 max_seq），单聊恒 0。
- **seq 单调无空洞**：并发事务在 `UPDATE` 行锁上串行，READ COMMITTED 下各自读到上一个
  已提交值；`AllocateSeq` 与 insert 同事务，rollback 一起撤销。
- **幂等重放**：命中 `(sender, client_msg_id)` 时不再分配 seq、不再推送，只重放一次
  派生状态（幂等，见下）。

### 4.2 派生状态异步化（新 state lane）

- **改动**：新增 `service/messages/internal/stateapply`（`Applier`）、`pipeline.StateEvent` +
  `EnqueueState` + state lane（独立 dispatcher / shard / worker / 批量）。
- **为什么单独一条 lane**：下行推送可以丢（客户端 `pull_messages` 补齐），但
  `user_conversation_states` 行丢了用户**看不到会话**。所以 state lane 有独立容量
  （8192）、独立 worker（4）、按会话批量（≤32）、有界重试（3 次，10ms/40ms 退避），
  并且**排队失败时由 logic 同步执行**（`ApplyOne`）——正确性不依赖管道健康。
- **批量提交**：一个 shard worker 把连续最多 32 条 state 事件放进**一个事务**提交
  （单测 `TestBatchIsOneTransaction` 断言 32 事件 = 1 个事务）。
- **幂等性**（重复/乱序执行结果不变，均有单测）：
  - `UpsertVisible`：insert 或仅 bump `updated_at`，不会回退 `visible_start_seq`；
  - `UpsertSenderRead`：`greatest(last_read_seq, seq)`，只前进；
  - `UpdateAfterMessage`：`max_seq = seq` 守卫，旧事件不会把会话预览回退。
- **最终一致窗口**：ACK 返回到派生状态落库之间通常 < 数 ms（worker 立即处理），最坏
  受 state lane 排队长度约束（8192 容量，压测流量下远未饱和）。窗口内
  `GET /conversations/seqs` 对**全新会话**可能短暂返回「会话不存在/未读数滞后」，
  消息本身与 seq 已持久化，重试即可。
- **失败可见性**：重试耗尽 → `agents_im_messages_state_apply_total{result=failed}` +
  error 日志（含 conversation_id / seq / server_msg_id）；单聊读路径本来就有
  `RepairDirect` 自愈，群聊没有，因此这类失败需要按日志人工核对。

### 4.3 关于「批量 seq 分配 / 多行 insert」

> **更新（后续分支）**：本节当时判断为「未做」的两项——批量 seq 区间 + 多行 insert、
> 合并成一次 RPC 的批量推送——已在后续分支 `refactor/claude/issue-704-msg-batch`
> 落地（契约 `agents_im_protocol v0.4.0`）。实现、预期、回滚见 **§14**；本节保留
> 当时的判断与理由，作为演进记录。

**当时未实现，原因如下（不假称完成）**：

1. 一次锁拿 seq 区间 + 多行 insert 会把「哪条消息拿到哪个 seq」从「单条事务内确定」
   变成「批量结果映射」，幂等键冲突（23505）时的错误归属、部分失败回滚、以及
   `client_msg_id` 重复与批次内去重都要重新设计；
2. ACK 语义要求「提交后才能回 ACK」，批量窗口（1～2ms）会把每条消息的延迟下限抬高，
   在 10 并发单会话场景下反而可能变差；
3. 本轮 P0（日志、缓存、好友校验）+ 两阶段写已经把关键路径压到 2 条 SQL，
   继续批量化的收益需要实测数据支撑（先看本轮 P50/P95 再决定）。

异步侧的批量（state lane 单事务，默认 32 → 64 条；UPDATE 按会话合并见
[`msg-state-fanout.md`](./msg-state-fanout.md)）已经落地，这是「批量提交」在本轮的安全形态。

---

## 5. 行为变更（务必知会）

| 变更 | 影响 | 回滚 |
|---|---|---|
| 单聊要求好友关系 | 非好友单聊从「可发」变成 **403 `single chat requires friendship`** | 回滚代码（或加 `RelationCache`/整段回退） |
| 好友关系 60s 最终一致 | 刚加好友最多 60s 内仍 403；解除好友最多 60s 内仍可发 | 同上（TTL 可下调到 30s） |
| 群成员 45s 最终一致 | 移出群/入群在 45s 内对写路径不生效 | `GroupMemberCache.Disabled: true` |
| 派生状态异步 | ACK 后数 ms 内 `/conversations/seqs` 可能看不到该会话/未读数滞后 | 删 state lane（回到单事务） |
| `synchronous_commit=off` | 崩溃/断电可能丢最近若干 ms 已 ACK 的提交 | 删 postgres `args` |
| 黑名单 | **未实现**（friends 契约缺失） | — |

---

## 6. P2：吞吐与持久化调优

### 6.1 下行推送：单 gateway 连接快路径

- **改动**：`service/gateway/gatewayclient.Broadcast` 增加「只有一条 gateway 连接」时的
  快路径：直接调用，不再为每条消息 `go func` + `WaitGroup` + 结果切片。
  多实例（>1 连接）时仍走原来的并发扇出，结果聚合逻辑抽成 `aggregateBroadcast` 共用。
- **为什么不是「合并成一次 RPC」**：`gateway.v1.GatewayService/BatchPushOneMsg` 的入参是
  `{conversation_id, push_to_user_ids, event_json}`，**一次调用只承载一条事件**，
  协议层面无法合并多条消息。因此本轮的「批量推送」= pipeline worker 按 shard 一次
  排空最多 16 条事件（省 channel/调度开销）+ 单连接快路径（省 goroutine/alloc），
  **RPC 次数不变**。这一点如实记录，不宣称做了批量 RPC。
  > **后续**：契约 v0.4.0 新增 `BatchPushEvents` 后，同一批事件已合并为每 gateway
  > 一次 RPC，见 §14。
- **预期**：GC 压力与调度开销下降（每消息少 1 个 goroutine + 2 个切片）。
- **回滚**：纯代码，回滚 commit 即可。

### 6.2 PostgreSQL `synchronous_commit=off`

- **改动**：`deploy/k8s/middleware/postgres.yaml` 的容器加
  `args: ["-c", "synchronous_commit=off"]`。
- **原理**：默认 `on` 时每次 `COMMIT` 都要等 WAL fsync，写路径的吞吐上限很大程度被
  这个 fsync 决定；`off` 让提交在 WAL 写入 OS 后即返回。
- **代价（明确接受）**：崩溃/强制断电时，最近若干 ms 内已提交的事务可能丢失。
  **不破坏数据库一致性**，只缩短持久性窗口。对本服务即「极端崩溃下可能丢最近几条
  消息」，客户端可用 `client_msg_id` 幂等重发 + `pull_messages` 补齐。
- **验证**：`kubectl -n agents-im exec sts/postgres -- psql -U $POSTGRES_USER -c 'show synchronous_commit;'` → `off`。
- **回滚**：删掉 `args` 两行 → `kubectl -n agents-im rollout restart sts/postgres`
  （或 `kubectl apply` 旧清单）。**若 postgres 因此启动失败，立即回滚**：这是纯性能
  参数，不值得为它牺牲可用性。

### 6.3 content JSON 重复编解码

**未做**：`EncodeMessageContent`（text → `{"text":...}`）与投递事件的
`json.Marshal` 各一次，`messageToPB` 的 `DecodeMessageContent` 对 text 再解一次。
实测单条成本在微秒级，相对事务与 RPC 可忽略；改动会触碰 ACK 内容归一化路径（对外
可见），风险收益不匹配，留待后续。

---

## 7. 测量方法与前后对比

### 7.1 场景（每轮 10s）

| # | 场景 | 脚本 | 参数 |
|---|---|---|---|
| 1 | 单群 | `/tmp/msgload.py` | 1 群，10 并发 |
| 2 | 单群高并发 | `/tmp/msgload.py` | 1 群，30 并发 |
| 3 | 多群 | `/tmp/msgload_multi.py` | 10 群，30 并发 |
| 4 | 单聊同会话 | `/tmp/msgload.py`（`chatType=single` + `receiverId`） | 1 会话，10 并发 |
| 5 | 单聊多会话 | `/tmp/msgload_multi.py`（10 对用户 → 10 个 single 会话） | 10 会话，30 并发 |
| 6 | 单聊冷缓存 | 场景 4/5 前 `redis-cli --scan --pattern 'agents_im:relation:*' \| xargs redis-cli del` | 同上 |
| 7 | 单聊热缓存 | 场景 4/5 连跑第二轮（关系已缓存） | 同上 |

采集项：msg/s、P50/P95/P99、错误码分布、各会话 maxSeq 与成功条数是否一致
（`/conversations/seqs` 或 DB `max_seq` vs `count(*)`）。

### 7.2 优化前（lead 实测，2C4G，loopback，`messages:local-6b23ea06`）

| # | 场景 | msg/s | P50 | P95 | P99 | 错误 | maxSeq |
|---|---|---|---|---|---|---|---|
| 1 | 单群 10 并发 | 58.2 | 167ms | 267ms | 383ms | 0 | 一致 |
| 2 | 单群 30 并发 | 51.0 | 580ms | — | — | — | — |
| 3 | 10 群 30 并发 | 74.6 | 398ms | — | — | 0 | 一致 |
| 4 | 单聊同会话 10 并发 | 119.6 | 83ms | — | — | — | — |
| 5 | 单聊多会话 30 并发 | 165.2 | 177ms | — | — | 193×429 | — |

> 来源：lead 在真实集群实测（同一台 2C4G，loopback）。
> 「—」为该次采样未记录的列，需在优化后测量时补齐以便逐列对比。
> 场景 5 的 193×429 是网关侧限流（`CommandRateLimitPerSecond`/HTTP 限流），
> 需在优化后同样观察是否复现（与本轮改动无关的概率高，但要排除回归）。

### 7.3 优化后（**待 lead 在真实集群测量后补**）

| # | 场景 | msg/s | P50 | P95 | P99 | 错误码分布 | maxSeq |
|---|---|---|---|---|---|---|---|
| 1 | 单群 10 并发 | TBD | TBD | TBD | TBD | TBD | TBD |
| 2 | 单群 30 并发 | TBD | TBD | TBD | TBD | TBD | TBD |
| 3 | 10 群 30 并发 | TBD | TBD | TBD | TBD | TBD | TBD |
| 4 | 单聊同会话 10 并发（热缓存） | TBD | TBD | TBD | TBD | TBD | TBD |
| 4c | 单聊同会话 10 并发（冷缓存） | TBD | TBD | TBD | TBD | TBD | TBD |
| 5 | 单聊多会话 30 并发（热缓存） | TBD | TBD | TBD | TBD | TBD | TBD |
| 5c | 单聊多会话 30 并发（冷缓存） | TBD | TBD | TBD | TBD | TBD | TBD |

> 冷/热缓存差异预期：冷缓存首轮每个单聊 pair 多一次 `GetFriendship`（~1 次 gRPC），
> 10 并发同会话场景约多 1 次；30 并发多会话场景约多 10 次（每个 pair 一次），
> 之后 60s 内全部命中。群聊同理（每组一次 `ListMembers`）。
> 若优化后 `msg/s` 未达预期，按此顺序排查：① `Log.Level` 是否真的生效；
> ② 缓存命中率（`agents_im_*_cache_total`）；③ `synchronous_commit` 是否 off；
> ④ `agents_im_messages_state_apply_total{result=retried|failed}` 是否非 0。

### 7.4 建议同时记录的旁证

```bash
# 缓存命中率（压测窗口前后各取一次 /metrics 相减）
kubectl -n agents-im exec deploy/messages -- wget -qO- localhost:9101/metrics | \
  grep -E 'agents_im_(group_member|relation)_cache_total|messages_state_apply_total'
# CPU（无 metrics-server 时用 crictl）
sudo crictl stats | grep -i messages
# 日志量（P0-1 是否生效）
kubectl -n agents-im logs deploy/messages --since=5m | grep -c 'sql:'
```

---

## 8. 构建与部署（给 lead 的可执行命令）

### 8.1 传输代码（服务器不能访问 GitHub）

```bash
# 本机（worktree = /tmp/wt-msgopt，分支 refactor/claude/issue-704-msg-write-opt）
cd /tmp/wt-msgopt
NEWSHA=$(git rev-parse --short=12 HEAD)
git bundle create /tmp/msgopt-$NEWSHA.bundle \
  refs/heads/refactor/claude/issue-704-msg-write-opt
scp -P 9093 /tmp/msgopt-$NEWSHA.bundle root@<server>:/tmp/

# 服务器
cd /opt/agents-im/src   # 代码仓现有位置
git bundle verify /tmp/msgopt-$NEWSHA.bundle
git fetch /tmp/msgopt-$NEWSHA.bundle \
  refs/heads/refactor/claude/issue-704-msg-write-opt:refs/heads/msgopt
git checkout msgopt && git log --oneline -3
```

### 8.2 `Dockerfile.localbuild`（注入 GOPROXY + 腾讯 apk mirror）

仓库里没有这个文件（历史上在服务器侧临时创建）。内容：

```dockerfile
# syntax=docker/dockerfile:1.7
# 服务器在国内：go 模块走 goproxy.cn，alpine 包走腾讯云 mirror。
FROM golang:1.25-alpine AS backend-builder
ENV GOPROXY=https://goproxy.cn,direct GOSUMDB=off GOFLAGS=-mod=mod
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.tencent.com#g' /etc/apk/repositories \
 && apk add --no-cache git python3
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG SERVICE
RUN test -n "$SERVICE"
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build <<'EOF'
set -eu
pkg="$(python3 - "$SERVICE" <<'PY'
import json, sys
from pathlib import Path
registry = json.loads(Path("scripts/services.json").read_text())
for service in registry["backend"]:
    if service["name"] == sys.argv[1]:
        print(service["package"]); break
else:
    raise SystemExit(f"unknown backend service: {sys.argv[1]}")
PY
)"
echo "building ${SERVICE} from ${pkg}"
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/service "${pkg}"
EOF

FROM alpine:3.22 AS backend
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.tencent.com#g' /etc/apk/repositories \
 && apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=backend-builder /out/service /app/service
COPY etc /app/etc
ENTRYPOINT ["/app/service"]
```

### 8.3 只重建 messages（gateway 未改，无需重建）

本轮 **gateway 代码只改了 `service/gateway/gatewayclient`**（messages 依赖的推送客户端），
`gateway` 服务自身的镜像**不需要重建**（它是这个包的调用方之外的另一侧；`gatewayclient`
被编进 messages 二进制）。因此只重建 messages 即可。

```bash
cd /opt/agents-im/src
NEWSHA=$(git rev-parse --short=12 HEAD)
sudo docker build -f Dockerfile.localbuild --target backend \
  --build-arg SERVICE=messages \
  -t ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA .

# 导入 k3s（containerd）
sudo docker save ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA \
  | sudo k3s ctr images import -

# 优化后镜像留两个 tag + tar 归档
sudo k3s ctr images tag ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA \
  ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt
sudo docker tag ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA \
  ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt
sudo mkdir -p /opt/agents-im/images
sudo docker save ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt \
  -o /opt/agents-im/images/messages-optimized-msgopt.tar
sudo k3s ctr images export /opt/agents-im/images/messages-optimized-msgopt-containerd.tar \
  ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA || true
sudo docker images --digests | grep -E 'messages:(local-|optimized-msgopt|baseline-msgopt)'
```

### 8.4 apply（其它服务 tag 必须保持 `local-6b23ea06`）

**不要整体 `kubectl apply` 渲染后的 kustomize 输出**：`deployments.yaml` 里的镜像 tag 是
占位符 `__IMAGE_TAG_REQUIRED__`，`scripts/deploy-k3s.sh` 是用 python 把「当前镜像」逐
deployment 填回去的；手工 apply 会让所有服务变成占位 tag。只做下面三件事：

```bash
cd /opt/agents-im/src

# 1) 只替换 messages 镜像，其它服务一个都不动
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:local-$NEWSHA

# 2) 更新 agents-im-etc（messages 的 Log/缓存/state lane 段都在这里；
#    该 ConfigMap 由 kustomization 的 configMapGenerator 从 deploy/k8s/etc/*.yaml 生成，
#    所以直接按同一份文件列表重建，不要用整目录 --from-file=deploy/k8s/etc/）
sudo k3s kubectl -n agents-im create configmap agents-im-etc \
  --from-file=deploy/k8s/etc/identity-rpc.yaml \
  --from-file=deploy/k8s/etc/social.yaml \
  --from-file=deploy/k8s/etc/gateway.yaml \
  --from-file=deploy/k8s/etc/messages.yaml \
  --from-file=deploy/k8s/etc/resource.yaml \
  --from-file=deploy/k8s/etc/admin.yaml \
  --dry-run=client -o yaml | sudo k3s kubectl apply -f -
sudo k3s kubectl -n agents-im rollout restart deploy/messages
sudo k3s kubectl -n agents-im rollout status deploy/messages

# 3) 只 apply postgres 清单（P2-6 的 synchronous_commit=off），并等它回来
sudo k3s kubectl apply -f deploy/k8s/middleware/postgres.yaml
sudo k3s kubectl -n agents-im rollout status sts/postgres
sudo k3s kubectl -n agents-im exec sts/postgres -- \
  psql -U "$POSTGRES_USER" -tAc 'show synchronous_commit;'   # 期望 off

# 4) 确认其它服务镜像没被误改（应全部是 local-6b23ea06）
sudo k3s kubectl -n agents-im get deploy -o \
  jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[0].image}{"\n"}{end}'
```

> 若第 3 步 postgres 起不来（readiness 一直 false / CrashLoop）：

```bash
# 立即回滚参数（把 args 去掉后重新 apply 旧清单，或直接编辑 StatefulSet）
sudo k3s kubectl -n agents-im edit sts/postgres   # 删除 spec.template.spec.containers[0].args
sudo k3s kubectl -n agents-im rollout status sts/postgres
```

### 8.5 导入 tar 恢复（containerd 镜像被误删时）

```bash
sudo k3s ctr images import /opt/agents-im/images/messages-optimized-msgopt.tar
# 或（docker 归档同样可被 ctr 导入）
sudo k3s ctr images import /opt/agents-im/images/messages-baseline-msgopt.tar
```

---

## 9. 未完成项与原因

| 项 | 状态 | 原因 |
|---|---|---|
| 批量 seq 分配 / 多行 insert | **后续已做**（§14） | 见 §4.3 当时的顾虑；§14 用「批内幂等查重 + 23505 重试 + 单事务」解决错误归属与回滚，并用「无并发不等窗口」消除延迟下限 |
| 合并成一次 RPC 批量推送 | **后续已做**（§14） | 契约 v0.4.0 新增 `BatchPushEvents`（repeated PushEvent）；`BatchPushOneMsg` 保留 |
| content JSON 再编码优化 | 未做 | 收益微秒级，且触碰对外可见的 ACK 归一化路径 |
| 群成员/关系缓存的主动失效 | 未做 | groups/friends 域当前无法回调 messages；TTL 兜底（45s/60s） |
| 黑名单（blocklist） | 未做 | `friends.v1` 无该契约，需先扩协议 |
| 真实集群前后压测数据 | **待 lead 补齐** | 本会话无集群 SSH 通道（详见交接说明），测量由 lead 执行 |

---

## 10. 回滚方法（逐项独立）

| 改动 | 回滚动作 | 粒度 |
|---|---|---|
| P0-1 SQL 日志 | 删 `Log` 段 → 重启 messages | 配置 |
| P0-2 群成员缓存 | `GroupMemberCache.Disabled: true` → 重启 | 配置 |
| P0-3 好友缓存 | `RelationCache.Disabled: true` → 重启（只退缓存） | 配置 |
| P0-3 好友校验 | 回滚代码（或 revert 该 commit） | 代码 |
| P1 两阶段写 | revert 该 commit（回到单事务 5 条语句） | 代码 |
| P2-5 推送快路径 | revert 该 commit | 代码 |
| P2-6 PG 参数 | 删 postgres `args` → `rollout restart sts/postgres` | 配置 |
| 整体 | 见 §11 镜像切换（`set image` 回 baseline tag） | 镜像 |

每一组改动都是一个独立 commit，可以单独 revert；P1 与 P0 之间没有依赖
（P0 的缓存与日志独立生效），因此也可以只上 P0 观察一轮。

---

## 11. 镜像切换（A/B）

```bash
# 切回优化前（baseline）
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:baseline-msgopt

# 切到优化后（optimized）
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt
```

归档路径（containerd 误删后 `k3s ctr images import` 恢复）：

| 镜像 | tag | tar |
|---|---|---|
| messages（优化前） | `ghcr.io/wujunhui99/agents_im/messages:baseline-msgopt` | `/opt/agents-im/images/messages-baseline-msgopt.tar` |
| messages（优化后） | `ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt` | `/opt/agents-im/images/messages-optimized-msgopt.tar` |
| gateway（优化前，本轮未重建） | `ghcr.io/wujunhui99/agents_im/gateway:baseline-msgopt` | `/opt/agents-im/images/gateway-baseline-msgopt.tar` |

> 只**新增** tag/tar，不删除任何现有 `local-*` 镜像；其它服务镜像 tag 保持 `local-6b23ea06`。
> 镜像 digest（`docker images --digests`）在服务器上执行后回填：

| 镜像:tag | digest |
|---|---|
| messages:baseline-msgopt | TBD |
| messages:optimized-msgopt | TBD |
| gateway:baseline-msgopt | TBD |

---

## 12. 风险清单

1. **单聊好友校验是行为变更**：现网若有「非好友也能发单聊」的存量用法（例如系统通知、
   agent 会话），会开始返回 403。上线前需要确认 `agents-im` 里所有单聊入口的两端
   都已经是好友（含默认助手/agent 账号）。这是本轮最大的功能风险。
2. **派生状态异步**：ACK 后极短窗口内 seqs 视图可能滞后；若 state lane 重试耗尽
   （只在 DB 持续报错时），群聊用户的可见行可能缺失且不会自愈（单聊有 `RepairDirect`）。
   已加指标与带 id 的日志便于定位。
3. **synchronous_commit=off**：断电/崩溃丢最近若干 ms 的提交。数据库一致性不受影响。
   若主机对持久性有硬要求，改为 `local`（本机 fsync，仍快于 on）后再评估。
4. **缓存最终一致**：45s（群成员）/60s（好友）窗口内的权限判定可能是旧值。
5. **`Redis` 键名易踩坑**：messages 的配置键必须是 `CacheRedis`，写成 `Redis` 会被
   `zrpc.RpcServerConf` 内嵌的 go-zero 缓存配置校验拦下（`field "redis.Host" is not set`），
   已在 `config_test.go` 里加了部署 yaml 的绑定测试防回归。

## 12. 实测结果（真实集群，lead 执行）

环境：腾讯云 2C4G 单机 k3s，`messages` 前后两版镜像，压测从本机 loopback 发起，10 秒/轮。
基线镜像 `baseline-msgopt`，优化镜像 `optimized-msgopt`。

| 场景 | 并发 | 优化前 msg/s | 优化后 msg/s | 优化前 P50 | 优化后 P50 | 优化后错误 |
|---|---|---|---|---|---|---|
| 群聊·单群 | 10 | 58.2 | **216.0** | 167 ms | 43 ms | 241×500, 27×503（CPU shedding） |
| 群聊·10 群 | 30 | 74.6 | **202.8** | 398 ms | 106 ms | 701×429, 1647×500, 350×503 |
| 单聊·同会话（好友） | 10 | 119.6 | **208.8**（冷缓存） | 83 ms | 45 ms | 0（冷缓存轮） |
| 单聊·同会话（好友，热缓存） | 10 | — | 212.9 | — | 43 ms | 315×429 |
| 单聊·多会话 | 30 | 165.2 | 183.4 | 177 ms | 104 ms | 1361×429, 620×500, 354×503 |

说明：
- 优化后吞吐按「成功 200」计；错误来自 go-zero adaptive shedder（日志 `dropreq, cpu: 882`），是 2 核打满后的主动拒绝，不是数据错误。
- 群聊收益来自：群成员缓存（命中不调 social）+ SQL 日志关闭 + 关键路径 SQL 5→2 条（状态更新移入 state lane）。
- 单聊收益来自：好友关系缓存 + 同一条精简写路径；单聊仍强制好友校验（非好友 403）。
- 优化后单群 10 并发已超过这台机器的稳定上限，所以出现 shedding；稳定可用容量约 **200–220 msg/s**（2 核）。

## 13. 镜像与切换

| 用途 | tag | digest |
|---|---|---|
| 优化前 | `ghcr.io/wujunhui99/agents_im/messages:baseline-msgopt` | `sha256:5b83ac07d9ba…` |
| 优化后 | `ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt` | `sha256:e207d797c971…` |

归档：`/opt/agents-im/images/messages-baseline-msgopt.tar`、`messages-optimized-msgopt.tar`。

```bash
# 回滚
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:baseline-msgopt
# 恢复优化版
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt
# 镜像丢失时
sudo k3s ctr images import /opt/agents-im/images/messages-baseline-msgopt.tar
```

紧急关闭单聊好友校验（无需重建镜像）：给 `agents-im-secrets` 加 `MESSAGES_ALLOW_NON_FRIEND_SINGLE=true` 后滚动重启 messages。

---

## 14. 批量推送 + SQL batch（issue #704 P1 剩余项，后续分支实现）

> 背景：§4.3 / §6.1 / §9 当时明确「批量 seq 分配 + 多行 insert」「合并成一次 RPC 批量推送」
> 未做，理由是幂等/回滚/错误归属需要重新设计、且窗口会抬高单条延迟。本章是这两项的
> 落地：契约升到 `agents_im_protocol v0.4.0`，代码在分支
> `refactor/claude/issue-704-msg-batch`（从 `6bdc34e0` 起）。
> **本章的集群数据为空**：本会话没有集群/部署通道，压测由 lead 执行后回填（§14.3）。

### 14.1 改了什么

| 层 | 改动 | 位置 |
|---|---|---|
| 契约 | `gateway.v1` 新增 `BatchPushEvents`（`repeated PushEvent`：`event_type` / `conversation_id` / `push_to_user_ids` / `event_json` / `trace_id`）与 `BatchPushEventsResp`（按 `index` 对账）；`BatchPushOneMsg` 原样保留 | `agents_im_protocol` **v0.4.0** |
| 推送客户端 | `BroadcastBatch`：一批事件 = **每个 gateway 实例 1 次 RPC**；单连接仍是快路径，多实例仍并发扇出，但 goroutine 数从 O(消息) 降到 O(gateway) | `service/gateway/gatewayclient` |
| pipeline | delivery worker 一次排空 ≤16 条 → 一次 `PushBatch`；整批失败重试 1 次（间隔 20ms），仍失败才计 failed | `service/messages/internal/pipeline` |
| gateway | `BatchPushEvents` 逐条解码（坏事件只失败自己，不拖垮同批）；ws 侧按「用户 → 连接」分组：每用户每批一次 presence/route 查询，每连接每批一次写锁 + 一次 deadline | `service/gateway/internal/{gateway,ws}` |
| 写路径 | 新增 `writebatch`：同会话并发请求组提交，一次 `update ... max_seq + N returning max_seq` 拿区间 + 一条多行 `insert ... values (...),(...)` | `service/messages/internal/writebatch`、`model` |
| 观测 | 新增 `agents_im_messages_push_batch_size`（每 RPC 事件数）与 `agents_im_messages_write_batch_size`（每事务行数）直方图 | `pkg/observability` |

### 14.2 原理

**批量推送**

原来每条已提交消息一次 gRPC（`BatchPushOneMsg` 入参只收一条 `event_json`），pipeline
worker 的「批量」只省 channel/调度开销。现在 worker 的每一批就是一次 `BatchPushEvents`，
RPC 次数从 O(消息数) 降到 O(批数)。gateway 端把同一批里同一用户的事件合并处理：
presence 查询从「每事件每用户一次」降到「每用户每批一次」，连接写锁从「每事件一次」
降到「每连接每批一次」。WS 帧仍是每条事件一帧、JSON 形状完全不变（二进制化是另一个任务）。

**SQL batch**

原来每条消息一个事务：幂等查重 + `update max_seq+1` + 单行 `insert`。同一会话 10 并发时
10 个事务在会话行锁上串行，锁等待直接计入 P50。现在 `writebatch.Batcher` 把同一会话的
并发请求合并：

```
-- 一次事务
select ... where (sender_account_id, client_msg_id) in (($1,$2),...)  -- 批量幂等查重
update conversation_threads set max_seq = max_seq + N returning max_seq  -- 保留 [last-N+1, last]
insert into messages (...) values (...),(...) returning ...              -- 一条多行 insert
```

关键不变量（都有单测 + 真实 Postgres 集成测试）：

- **seq 连续无空洞**：区间由行锁内的单条 UPDATE 保留，事务回滚一起退还；同会话失败
  批次不消耗 seq。
- **幂等键唯一 / 重放返回原消息**：批内先按 key 批量查重，命中直接返回原行（不消耗
  seq、不重复推送）；查重与 insert 之间被并发写入的重复键由 23505 兜底：整批回滚 →
  重新查重 → 只重试剩余行（重取 seq 区间，不跳号）。同一批里两条相同幂等键共用一行
  （第二条标记 `deduplicated`），不会自撞唯一索引。
- **部分失败整体回滚**：多行 insert 与 seq 区间在同一事务，任一行违反约束（包括批内
  重复的 `message_id`）都整批回滚。只有「单个请求的幂等结果」是逐条判定：命中已提交的
  幂等键 → 返回原行（`deduplicated`），同 key 不同 payload → 该请求 `ALREADY_EXISTS`，
  其余请求照常提交——这是业务语义，不是事务的部分提交。
- **无并发零等待**：只有队列里已有 ≥2 条同会话请求时才用 `WriteBatch.WindowMillis`
  （默认 3ms，§18.4 从 1ms 调整）继续聚拢；单条请求立即执行，不等待窗口。吞吐上的
  批量主要来自「上一批执行期间排队的请求」——不依赖窗口，因此低并发下也不会变慢。
- **多副本安全**：跨副本的同会话写仍由会话行锁串行；`max_seq + N` 各自读到上一个
  已提交值，区间不会重叠。

### 14.3 预期与验证（lead 执行）

预期：

- 单群 10 并发：写路径 SQL 从「每消息 2 条 + 1 次行锁等待」变为「每批 2 条 + 1 次行锁
  等待」，下行 RPC 从每消息 1 次降为每批 1 次；目标 **≥280 msg/s**（基线 216 msg/s），
  或同吞吐下 CPU/msg 明显下降。
- 单条消息额外延迟 0（只有已有 ≥2 条同会话排队时，批内请求最多等 3ms 窗口）。
- 客户端可见行为不变：ACK seq 语义、幂等重放、WS JSON 全部不变。

验证步骤：

```bash
# 1) 压测（新增脚本，仅标准库）：场景/参数与 §7.1 对齐
MSGLOAD_BASE_URL=https://agtim.io MSGLOAD_TOKEN=$TOKEN_A \
MSGLOAD_GROUP_ID=$GROUP_ID MSGLOAD_CONCURRENCY=10 MSGLOAD_DURATION=10 \
python3 scripts/load/msg_send_load.py

# 2) 批量是否生效（负载中采一次 /metrics）
kubectl -n agents-im exec deploy/messages -- wget -qO- localhost:9101/metrics | \
  grep -E 'agents_im_messages_(push|write)_batch_size_bucket'

# 3) 正确性：脚本结束时自动核对 maxSeq 增量 == 成功条数（同会话无空洞）
# 4) 回归：go test ./... -count=1；真实 PG 集成测试见 §14.4
```

`push_batch_size` 的 >1 桶应在负载下占多数（证明一批真的只发一次 RPC）；
`write_batch_size` 的 >1 桶说明组提交生效。若两个直方图都只有 1，说明批次没有聚合，
先查 gateway 连接数（多实例时每个实例各一次 RPC，但每次仍应带整批事件）。

### 14.4 压测/验证脚本

`scripts/load/msg_send_load.py`（本分支新增，仅 Python 标准库）：

- 走对外 `POST /messages`（不改任何内部接口），支持群聊/单聊、单会话/多群；
- 输出 msg/s、P50/P95/P99、错误码分布，并打印一行可直接贴进 §7.3 的表格；
- 压测前后读 `GET /conversations/seqs`，核对 `maxSeq 增量 == 成功数`；
- 退出码：0 无失败、1 有失败、2 参数错误（便于 CI 断言）。

真实 Postgres 集成测试（本分支新增，`-tags integration`，需要已跑过 `db/migrations`）：

```bash
DATABASE_URL='postgres://agents:agents@127.0.0.1:55432/agents_im_test?sslmode=disable' \
  go test -tags integration ./service/messages/internal/writebatch/ -count=1 -v
```

覆盖：区间分配 + 多行 insert（断言至少一次多行 INSERT 落到库）、幂等重放/冲突、
16 并发同会话 seq 唯一无空洞、批内主键冲突导致整批回滚且 seq 可复用、
`FindByIdempotencyKeys` 批量查重。

### 14.5 回滚

| 改动 | 回滚动作 | 粒度 |
|---|---|---|
| 契约 v0.4.0 | `go.mod` 回退 v0.3.0 + revert 本 commit（契约是纯增量，tag 无需删除） | 代码 |
| 批量推送 | pipeline `deliveryBatchSize` 改 1（仍一次 RPC 一条）；或 gatewayclient 改回 `Broadcast` | 代码 |
| gateway 批量投递 | ws `PushEvents` 回退为逐条 `DeliverToConversation`（gRPC 层有 fallback，不发 `PushEvents` 即逐条） | 代码 |
| SQL 批量化 | `MESSAGES_WRITE_BATCH_MAX=1`（逐条）+ `MESSAGES_WRITE_BATCH_WINDOW_MS=-1`（不等窗口）；SQL 形状不变，只是 N=1 | **配置**（重启即可） |
| 整体 | 镜像切回 baseline（§11） | 镜像 |

**灰度顺序很重要**：`BatchPushEvents` 是新 RPC，旧 gateway 会返回 UNIMPLEMENTED。
必须先升 gateway、再升 messages；回滚顺序相反。批量推送失败只影响下行推送（消息已持久化，
客户端 `pull_messages` 补齐），不会丢消息，但会短时全部计 failed。

### 14.6 未做 / 边界

| 项 | 状态 | 说明 |
|---|---|---|
| gateway 侧按 message_id 去重 | 未做 | 重试是 at-least-once，重复帧由客户端按 `server_msg_id` 去重（与旧路径一致） |
| WS 二进制化 | 未做 | 另一个任务；本任务保持 JSON 负载不变，只合并 RPC |
| 跨会话合并成一次 SQL | 未做 | 会话行锁是天然串行点，跨会话合并需要全局 seq/分片，收益与风险不匹配 |
| 批量 ACK（一次回多条发送结果） | 未做 | 不在本任务范围；写路径仍是每条消息一个 SendMessage RPC |
| 真实集群前后压测数据 | **待 lead** | 本会话无集群/部署通道，未执行任何测量（不编造数字） |

### 14.7 契约变更（PR 说明用）

- 仓库 `github.com/wujunhui99/agents_im_protocol`，tag **v0.4.0**（commit `aaa4140`）。
- 新增：`GatewayService/BatchPushEvents`、`BatchPushEventsReq`、`PushEvent`、
  `PushEventResult`、`BatchPushEventsResp`；`BatchPushOneMsg` 与既有 message 不变。
- 兼容性：纯增量（新增 rpc + message），旧调用方/旧代码不受影响；升 minor 版本。
- 生成：README 固定工具链（protoc 36.2 / protoc-gen-go v1.36.11 / protoc-gen-go-grpc
  v1.6.1），`make verify` 生成漂移检查通过，`cd rust && cargo check` 通过。
- 消费方：`agents-im` 的 `go.mod` 从 `agents_im_protocol v0.3.0` 升到 **v0.4.0**
  （`go.sum` 增加 v0.4.0 条目，v0.3.0 条目保留供可回退）。

## 15. 批量推送 + SQL 批量实测（lead，2026-11-28）

镜像：`messages:batch-msgopt` + `gateway:batch-msgopt`（同 commit `85b48b90`），协议 `agents_im_protocol v0.4.0`。

| 场景 | 并发 | 上一版（optimized） | 本版（batch） | P50 |
|---|---|---|---|---|
| 群聊·单群 | 10 | 216.0 msg/s | **389.7 msg/s** | 43 → **22.6 ms** |
| 群聊·10 群 | 30 | 202.8 | 226.5（shedding） | 106 → 99.6 ms |
| 单聊·同会话（冷/热） | 10 | 208.8 / 212.9 | 210.6 / 232.7（shedding） | 45 → 31–33 ms |
| 单聊·多会话 | 30 | 183.4 | 228.7（shedding） | 104 → 94.9 ms |

- 单群 10 并发 **0 错误、389.7 msg/s、maxSeq=1889 == 成功数**（无空洞）。
- 更高并发下的 429/500/503 仍是 2 核 CPU 打满后的 adaptive shedding，不是数据错误。
- 结论：批量推送 + 多行 seq 分配把单会话吞吐从 216 提到 ~390（1.8x），P50 减半；2 核仍是全局上限。

### 镜像切换（批量版）

```bash
# 升级顺序：先 gateway（新 BatchPushEvents RPC），再 messages
sudo k3s kubectl -n agents-im set image deploy/gateway \
  gateway=ghcr.io/wujunhui99/agents_im/gateway:batch-msgopt
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:batch-msgopt

# 回滚：先回 messages，再回 gateway
sudo k3s kubectl -n agents-im set image deploy/messages \
  messages=ghcr.io/wujunhui99/agents_im/messages:optimized-msgopt
sudo k3s kubectl -n agents-im set image deploy/gateway \
  gateway=ghcr.io/wujunhui99/agents_im/gateway:baseline-msgopt
```

归档：`/opt/agents-im/images/{gateway,messages}-batch-msgopt.tar`。

## 16. 二进制 WS 协议 + 下行合并帧（issue #704 P2，2026-11-28）

本节记录 `refactor/claude/issue-704-ws-binary` 的设计与验证。**性能数字是预期区间，
不是本机/集群实测**（本分支不接触部署与压测，见 §16.10）；基线仍以 §15 的
单群 10 并发 389.7 msg/s / P50 22.6ms（2C4G）为准。

### 16.1 做了什么

两条链路一起改，全部走同一条下行写路径：

1. **protobuf over WebSocket**：上下行从「一条事件一个 JSON 文本帧」改为
   「`uint32` 大端长度 + `ws.v1.ClientFrame` / `ServerFrame`」的二进制帧。
2. **下行合并**：同一连接的事件先进入内存队列，按 10ms（可配 10–20ms）窗口合并，
   一个 `ServerFrame.events`（repeated）一次 `WriteMessage` 刷出。
3. **兼容**：握手子协议 `agents-im.ws.v1` 或首帧为 binary 时走二进制；否则保持
   旧 JSON 文本帧（服务端不改旧行为），Web 端在服务端未选中子协议时自动回退 JSON。

### 16.2 契约（agents_im_protocol v0.5.0）

- 仓库：`github.com/wujunhui99/agents_im_protocol`，tag **v0.5.0**（commit `bafbeb9`，
  新增 `ws.v1` 包是 compatible change → minor）。
- 源文件：`proto/ws/v1/ws.proto`；Go 生成：`ws/v1/ws.pb.go`（`make gen`）。
- 线格式：

  ```
  binary WebSocket message := uint32_be(payload_len) || payload
  payload                   := ws.v1.ClientFrame | ws.v1.ServerFrame
  ```

- `ClientFrame`：`request_id` / `trace_id` + `oneof command`
  （heartbeat / send_message / pull_messages / get_conversation_seqs /
  mark_conversation_read），字段与旧 JSON 命令一一对应；未建模的新命令走
  `RawCommand{command, payload_json}`，不需要为发新命令升协议。
- `ServerFrame`：`repeated ServerEvent events`。`ServerEvent` 的 oneof 覆盖
  `message_received` / `message_delivered` / `heartbeat_ack` / `command_ack` /
  `error`，并有 `RawEvent{type, data_json}` 兜底未建模的 delivery 事件类型；
  因此二进制连接与 JSON 连接看到的事件集合/顺序一致。
- `Message` 保留 `server_msg_id` / `client_msg_id` / `seq` / `sender_id` /
  `content` 等全部现有字段；`content_metadata`（任意 JSON map）用
  `content_metadata_json` 承载，解码方 `JSON.parse`，语义与 JSON 路径一致。

### 16.3 服务端（msggateway）

- **协商**：`Upgrader.Subprotocols = ["agents-im.ws.v1"]`，握手成功即固定二进制；
  未带子协议的老连接保持 JSON，若首帧是 binary 则切换为二进制（首帧判定）。
- **读**：`readLoop` 按 WS message type 分流。binary 校验长度前缀（必须完全匹配、
  ≤1 MiB）→ `proto.Unmarshal` → `runCommand`。JSON 与 binary 共用同一条
  `runCommand`（trace / rate limit / request_id / dispatch），行为不分叉。
- **写**：`Connection.writeResponse` 与 `Connection.writeEvents` 在二进制连接上
  只做「入队」，由每连接一个 writer goroutine 负责实际写：
  - 队列分 priority / normal 两道：心跳 ACK、命令错误、协议错误插队先发；
    普通消息事件保持 enqueue 顺序。
  - 连接空闲（距上次 flush ≥ 窗口）时**立即 flush**，单条事件没有额外等待；
    flush 后仍有积压时按窗口合并，持续 fanout 下退化为「每窗口一帧」。
  - 队列长度触发：单帧最多 `CoalesceMaxEvents`（默认 128）条；不足则继续等窗口。
  - 同一连接只有一个写者，`writeMu` 串行化 data/control 帧，事件顺序不变。
- **配置**（`GatewayWS`，有安全默认值）：

  | 配置 | env | 默认 | 说明 |
  |---|---|---|---|
  | `CoalesceWindowMS` | `GATEWAY_WS_COALESCE_WINDOW_MS` | 10 | 合并窗口，0 回落 10ms，上限 1000ms |
  | `CoalesceMaxEvents` | `GATEWAY_WS_COALESCE_MAX_EVENTS` | 128 | 单帧事件上限，上限 1024 |

- 二进制写失败时 writer 关闭 socket，read loop 负责 unregister/清理；push 的
  per-recipient 结果按「已入队」计 delivered（非阻塞写，失败由连接关闭兜底）。
  JSON 路径仍同步写、同步回报错误，语义与改造前完全一致。

### 16.4 Web 客户端

- 默认通过 `new WebSocket(url, ["agents-im.ws.v1"])` 提供子协议；`onopen` 后以
  `socket.protocol` 判定实际编码（服务端忽略子协议 → 空串 → JSON 回退）。
- 二进制帧解码后按 `ServerFrame.events` 顺序逐条分发：`message_received` /
  `message_delivered` 走原 `onEvent`，ACK 走原 `onAck`，协议错误走新增的
  `onProtocolError`（鉴权类错误仍走 `onAuthFailure`）。JSON 帧解析路径不变。
- 发送：已知命令映射到 `ClientFrame` oneof，未知命令走 `RawCommand`；
  heartbeat 也走同一 `sendEnvelope`，不再单独拼 JSON。
- 开关：`binary: false`（或构建期 `VITE_WS_BINARY=false`）停止提供子协议并只发
  JSON。`MessagesPage` 已接该 env，作为服务端保留 JSON 之外的第二道回滚。
- 生成产物（提交进仓库，构建离线可复现）：
  `web/src/api/generated/ws/v1/{ws.proto,ws_pb.js,ws_pb.d.ts}`，
  生成命令 `npm --prefix web run gen:ws`（`web/scripts/gen-ws-protocol.sh`；
  工具链 `protobufjs-cli@1.3.3` + `protobufjs@7.6.6`，见 `web/package.json`）。
  脚本从 `go list -m` 解析的契约模块复制 proto；`pbjs -t static-module -w es6
  --force-number`，再用 `pbts` 出类型（去掉无用的 `Long` import）。

### 16.5 指标

新增（`pkg/observability/metrics.go`）：

- `agents_im_ws_frames_total{direction,encoding}`：每次读写帧 +1；
  `direction=inbound|outbound`，`encoding=pb|json`。
- `agents_im_ws_events_per_frame`：直方图，一条下行帧携带的事件数
  （JSON 恒为 1；二进制合并帧 >1，用于验证窗口效果）。

建议观察：合并后 `events_per_frame` 的 P50/P90 应随 fanout 并发上升；
`frames_total{outbound,pb}` 增速应显著低于事件产生速率；`{outbound,json}` 只应来自
未升级客户端（回退告警信号）。

### 16.6 兼容策略与移除计划

- 服务端同时接受 JSON 文本帧与二进制帧；JSON 路径的 payload/ACK 形状、事件顺序、
  断线重连/补洞逻辑完全不变，老客户端无需改动。
- 二进制是子协议协商结果，不是全局开关：同一 gateway 实例可同时服务两类客户端。
- 移除计划（一个 minor 周期）：
  1. 本版（v0.5.0 契约 + 本分支 gateway/web）默认二进制，JSON 保留。
  2. 下一版先让 Web 默认只发二进制、观察 `frames_total{encoding="json"}` 归零。
  3. 再下一版删除服务端 JSON 分支（`commandFrame`/`writeJSON` 的 WS 文本路径）、
     删除 web 的 JSON 编解码回退，并把 `ws.v1` 的 `RawCommand` 标记为唯一扩展点。

### 16.7 预期收益（待 lead 实测确认）

| 项 | 预期 | 依据 |
|---|---|---|
| WS 下行 CPU | **-30% ~ -50%** | 去掉每事件 JSON marshal + 每事件一次 WriteMessage；合并后 syscall/lock/deadline 次数按帧摊薄 |
| 整体吞吐 | **+10% ~ +20%** | 下行 fanout 是已定位热点之一（§15 基线接近 CPU 饱和），但写路径/seq 分配仍是瓶颈 |
| 单条事件延迟 | 不变 | 空闲连接立即 flush；只有 burst 内后续事件最多等一个窗口（≤20ms） |
| 顺序/语义 | 不变 | 单写者 + 同连接有序队列；事件字段一一映射，客户端解析路径不变 |

这些是**设计预期**，需要 lead 在 2C4G 环境按 §15 相同参数做 A/B（`frames_total`、
`events_per_frame`、CPU profile）。本分支未执行 SSH/部署/压测。

### 16.8 回滚

按影响面从小到大：

1. **只回 Web**：构建 `VITE_WS_BINARY=false`（或给 client 传 `binary:false`），
   客户端不再提供子协议，gateway 继续走 JSON 分支，无需重启服务端。
2. **回 gateway 镜像**：切回上一版 gateway；新 Web 客户端会因服务端不选中子协议
   自动回退 JSON（`socket.protocol === ""`），不需要同时回滚 Web。
3. **回契约**：`go get github.com/wujunhui99/agents_im_protocol@v0.4.0` 后
   `go mod tidy`（go.sum 在回退时重新写入），gateway 代码回退到本分支父提交。
   契约 v0.5.0 是纯增量（新包），回退不影响其他服务。
4. **保留项**：JSON 文本帧在过渡期始终可用，是以上所有回滚的兜底。

### 16.9 测试与验证（本分支实际执行）

```bash
cd /tmp/wt-wsbinary
go build ./... && go test ./... -count=1 && go vet ./...
npm --prefix web run build
npm --prefix web run test:run
npm --prefix web run lint
cd /tmp/wt-protocol-ws && make verify && go build ./...
```

新增覆盖：

- Go `service/gateway/internal/ws/binary_test.go`：子协议协商、二进制 heartbeat /
  send_message ACK、一个 `ServerFrame` 携带 5 条事件且 seq 顺序保持、坏帧返回
  `ErrorEvent`、priority 队列顺序、空闲单条事件不被窗口延迟、JSON 回退仍工作。
- Web `web/src/api/websocketClient.binary.test.ts`：ClientFrame 编解码 roundtrip、
  未知命令 RawCommand、合并帧多事件按序分发、二进制子协议 + JSON 回退、
  `binary:false` 不提供子协议、坏帧走 `onMalformedMessage`。

### 16.10 未完成 / 边界

| 项 | 状态 | 说明 |
|---|---|---|
| 真实集群 A/B 压测 | **待 lead** | 本会话无部署/压测通道；§16.7 是预期不是测量 |
| JSON 分支合并窗口 | 未做 | 旧路径保持一事件一帧，避免改变老客户端行为；移除 JSON 时一并删除 |
| 二进制下行背压上限 | 仅有 4096 事件队列上限 | 超限按写失败处理（unregister），沿用旧路径的失败语义 |
| 单帧 >1 MiB | 拆帧 | writer 按 half 递归拆成多帧；单条事件仍超限才判失败 |
| 移动端/其他语言客户端 | 未接 | 契约已提供 Go/TS；Rust 绑定在契约仓库 `rust/build.rs` 已加入 `ws.proto` |

## 17. 二进制 WS + 合并帧（部署验证，lead）

镜像：`gateway:wsbatch-msgopt`、`web:wsbatch-msgopt`（commit `8204ebc9`），契约 `agents_im_protocol v0.5.0`。

已验证：
- WebSocket 子协议协商：`101 Switching Protocols` + `Sec-WebSocket-Protocol: agents-im.ws.v1`；
- 旧 JSON 路径保留（未协商或 `binary:false` 时回退）；
- HTTP 发送吞吐与上一版持平：**388.3 msg/s @ 10 并发，0 错误，P50 21.9ms**（合并帧只影响下行 fanout，不改变写路径）；
- web 产物：398KB raw / **112KB gzip**，index.html 由服务器返回、JS/CSS 从 COS 加载（已重新上传并开 gzip + immutable）。

未做：**带 N 个二进制 WS 客户端订阅的 fanout 压测**（需要二进制 WS 压测客户端；单测已覆盖合并帧顺序/优先级/拆帧）。因此 §16 的「WS 下行 CPU -30%~50%」仍是设计预期，未实测。

镜像归档：`/opt/agents-im/images/{gateway,web}-wsbatch-msgopt.tar`。
回滚：web 先切回 `web:local-e9331aa2`（或构建期 `VITE_WS_BINARY=false`），gateway 回 `gateway:batch-msgopt`。

## 18. perf round2：state 合并 / 会话缓存 / 脱敏快路径 / 3ms 窗口 / GOGC=200

分支 `refactor/claude/issue-704-perf-round2`（从 `87ee7077` 创建）。基线：生产 2C4G，
40s 压测 **310 msg/s（有 shedding），P50 25.7ms**；crictl 采样 gateway CPU 25.9%
（峰值 36%）、messages 24.9%（峰值 30%）、postgres 24.9%（峰值 48.5%）。pprof：

- gateway：每请求 Redis 会话（jti）校验 **~19% CPU**；脱敏正则 `regexp.tryBacktrack`
  **4.5%**；gRPC 调 messages 20.8%。
- messages：PG 事务 syscall **43%**；`stateapply.ApplyBatch` **22%**。

本节五项互相独立，可单独回滚；数字均为**设计预期**，真实 A/B 由 lead 执行（本分支
未做 SSH/部署/压测）。

### 18.1 合并 user_conversation_states 写入（messages）

**改动**

- `service/messages/internal/stateapply`：不再对每条消息先 `UpsertVisible`（每个可见
  成员一次）再 `UpsertSenderRead`（发送者再一次），而是先把整批事件按
  `(account_id, conversation_id)` 合并，再调用
  `UserConversationStatesModel.UpsertStates`；同一批内同一用户只保留一行。
- `user_conversation_states_model.go`：每个 `(account_id, conversation_id)` 一条
  `insert ... values ($1,$2,$3,$4) on conflict (account_id, conversation_id) do update`，
  INSERT 同时写 `last_read_seq` 与 `visible_start_seq`；冲突时只有
  `$5 = ReadAdvanceSeq > 0`（发送者）才 `greatest(existing, $5)` 推进已读位。
  一条语句用两个参数表达「插入终值」与「冲突推进值」，因此语义与旧的两条
  upsert 逐字节一致；这也是没有并成一条多行 INSERT 的原因——多行
  `ON CONFLICT` 的 `SET` 只能引用 `excluded` 列，带不了每行的「是否推进」标记。

**合并后的语义（不是“只留最后一条事件”那么简单）**

- **已读位只前进**：发送者的 `last_read_seq` 取批内该用户作为发送者的最大 seq；冲突时
  `greatest(existing, ReadAdvanceSeq)`，重放/乱序不回退。
- **可见位不回退**：新行的 `visible_start_seq` 取该用户在批内**首次出现**的事件
  （群聊 `seq-1`，单聊 0）。若取最后一条事件，批内更早的消息会被错误地划到可见边界
  之外（新行 unread 从“批内全部消息”变成 1），这是行为回归。
- **纯可见行不推进已读**：非发送者的 `ReadAdvanceSeq = 0`，SQL 的
  `when $5::bigint > 0` 为假，因此不覆盖已有 `last_read_seq`，与旧
  `UpsertVisible`「冲突只 bump updated_at」一致。
- **幂等**：整批仍在一个事务里，失败重试从头应用；重复应用只 bump `updated_at`。
- 旧 `UpsertVisible` / `UpsertSenderRead` 保留（只读/集成测试仍在用），写路径不再调用。

**预期**：单条消息的状态写入从「每个可见成员 1 条 + 发送者再 1 条」降为
「每个可见成员恰好 1 条」，且批内重复用户只写一次。一个 32 事件的同会话单聊
batch 从旧路径 96 条语句降到 **2 条**（发送者 + 对端各一行）；群聊 N 个成员、
B 条消息的 batch 从 B×(N+1) 降到 N 条。`ApplyBatch` 的 22% CPU 与 PG 事务
syscall 应明显下降；messages CPU 预期 **-5%~-10%**，吞吐 **+5%~+10%**。

### 18.2 gateway 会话校验本地缓存

**改动**：`service/gateway/internal/auth/session_cache.go`。在
`middleware.SessionStore.Validate` 外面包一层有界 LRU：

- **只缓存正向结果**：`SetActive` 直接透传；`Validate` 命中即返回 nil，未命中回源
  Redis，只有 nil error 才写缓存；失败/不存在不缓存。
- **key = user + device + jti**：重新登录换 jti 不会复用旧条目。
- **容量/过期**：默认 20000 条、TTL 默认 2s；`GATEWAY_SESSION_CACHE_TTL_MS`（或
  `SessionCache.TTLMillis`）可调，上限 3s；`0` 关闭缓存（回滚开关）。过期后回源
  Redis 并重新写入。
- **语义**：不做 Pub/Sub 主动失效。**登出/踢人在 TTL 内（默认 2s，最多 3s）可能仍被
  本实例的缓存放行**；多副本各自缓存，窗口相同。这是用“秒级最坏延迟”换掉每请求一次
  Redis 往返的明确取舍。
- **指标**：`gateway_session_cache_total{result="hit"|"miss"}`；miss 即回源 Redis
  （该名字不带 `agents_im_` 前缀，便于与既有 `agents_im_*` 业务指标区分）。

**预期**：压测中同一批客户端持续发请求，2s 窗口的命中率应 >95%；gateway 的
jti 校验 CPU（~19%）大部分消失，gateway CPU 预期 **-10%~-15%**，整体吞吐
**+5%~+8%**；P50 不受影响（命中是进程内 map+list）。

### 18.3 脱敏日志快速路径

**改动**：`pkg/observability/redact_log.go` 的 `RedactSensitive` 先做
`strings.Contains`（`password / passwd / pwd / secret / token / authorization /
credential`，含大小写回退），不命中直接返回原串；命中才跑原来的两条正则。正则与替换
规则没变，`pwd` 也保留在词表里，因此原有脱敏行为不变。

**预期**：正常日志行绝大多数不含敏感词，直接跳过 regexp 引擎；本机基准
（M1 Pro，200k 次，两次运行）**~270–280 ns/op、0 allocs** vs 旧路径
**~22–25 µs/op、6 allocs**（约 80–90×）。对应 gateway 的 4.5% tryBacktrack CPU
基本消除，预期 gateway CPU **-3%~-4%**。

### 18.4 写批量窗口 1ms → 3ms

**改动**：`writebatch.DefaultWindow`、`service/messages/internal/config` 注释与
`etc/messages.yaml`、`deploy/k8s/etc/messages.yaml`、`scripts/dev/etc/messages.yaml.tmpl`
的 `WriteBatch.WindowMillis` 全部改为 3。

**语义不变的部分**：只有队列里已经有 ≥2 条同会话请求时才等窗口；单条消息仍然立即
执行、零等待。窗口只影响“已经在排队”的请求的聚拢上限，不改变 seq 连续性、幂等与
事务边界。代价是并发批内请求最多多等 2ms（相对 1ms），换更大的批、更少的 PG 事务。
**回滚**：`WindowMillis: -1`（或 env `MESSAGES_WRITE_BATCH_WINDOW_MS=-1`）立即退化为
不等窗口；也可只把该值改回 1，无需回滚镜像。

**预期**：同会话并发下批大小上升、PG 事务数下降，吞吐 **+3%~+8%**；单条/低并发
延迟不变，P50 最多 +0~2ms。

### 18.5 GOGC=200（gateway + messages 容器）

**改动**：只在 `deploy/k8s/deployments.yaml` 的两个容器里加

```yaml
env:
  - name: GOGC
    value: "200"
```

不写全局 ConfigMap，避免影响其它服务。GOGC 从 100 提到 200 意味着堆目标翻倍、GC
次数减少：**用内存换 CPU**。回滚：把该 env 改为 `"100"`（或删掉）后滚动重启。

**风险**：gateway 内存 limit 512Mi、messages 256Mi；堆峰值会上升。上线后必须盯
`container_memory_working_set_bytes` 与 `OOMKilled`，messages 若接近 256Mi，先把
GOGC 降回 100（或单独提高 limit，不在本分支做）。预期 CPU **-3%~-8%**。

### 18.6 预期收益汇总（设计预期，非实测）

| 项 | gateway CPU | messages CPU | PG CPU | 吞吐 | P50 |
|---|---|---|---|---|---|
| 18.1 state 合并 | — | -5%~-10% | -5%~-10% | +5%~+10% | 不变 |
| 18.2 会话缓存 | -10%~-15% | — | — | +5%~+8% | 不变 |
| 18.3 脱敏快路径 | -3%~-4% | — | — | +1%~+2% | 不变 |
| 18.4 3ms 窗口 | — | -2%~-5% | 事务数下降 | +3%~+8% | 0~+2ms |
| 18.5 GOGC=200 | -3%~-8% | -3%~-8% | — | +2%~+5% | 不变 |

合起来的目标是 **310 → 340+ msg/s**（保守），P50 不明显变差；实际以 lead 的 A/B 为准。
验证时重点看：`gateway_session_cache_total` 命中率、`agents_im_messages_state_apply_total`
的 applied 速率、`agents_im_messages_write_batch_size` 批大小、PG `pg_stat_statements`
里 `user_conversation_states` 的 calls、以及两个 pod 的 RSS/OOMKilled。

### 18.7 逐项回滚

| 项 | 回滚动作 | 粒度 |
|---|---|---|
| 18.1 state 合并 | revert 本 commit（保留的 `UpsertVisible`/`UpsertSenderRead` 可立即恢复旧路径） | 代码 |
| 18.2 会话缓存 | env `GATEWAY_SESSION_CACHE_TTL_MS=0` → 重启 gateway（每次回源 Redis） | 配置 |
| 18.3 脱敏快路径 | revert 本 commit；正则与行为未变 | 代码 |
| 18.4 3ms 窗口 | `WindowMillis: -1` 或 env `MESSAGES_WRITE_BATCH_WINDOW_MS=-1` → 重启 messages | 配置 |
| 18.5 GOGC | env `GOGC=100`（或删 env）→ 滚动重启；无需回镜像 | 配置 |
| 18.6 整体 | 回退镜像 tag（同 §11） | 镜像 |

### 18.8 未做项

| 项 | 状态 | 原因 |
|---|---|---|
| 登出/踢人的主动缓存失效 | 未做 | 需要 Pub/Sub 或版本号广播；本分支明确用 TTL 兜底，避免新增跨实例依赖 |
| 会话缓存 singleflight | 未做 | 并发 miss 会同时回源 Redis，但同一 key 的并发量有界（客户端连接数级），且结果只写一次缓存 |
| `conversation_threads.UpdateAfterMessage` 合并 | 未做 | 仍每事件一条 `update ... where max_seq=$seq`；合并会触碰 max_seq 守卫与乱序语义，留给下一轮 |
| state upsert 的 COPY/临时表 | 未做 | 已降到每个用户每批 1 条；再合并多行会丢掉每行「是否推进已读」的标记（见 §18.1），需要改 SQL 形状，留给下一轮 |
| 自适应 GOGC / 内存上限调整 | 未做 | 需要真实内存曲线，先固定 200 并观察 OOMKilled |
| 真实集群压测 | **待 lead** | 本分支禁止 SSH/部署/压测；§18.6 是预期不是测量 |

### 18.9 本分支验证（实际执行）

```bash
go build ./... && go test ./... -count=1 && go vet ./...
go test ./service/gateway/internal/auth/ -count=1 -race
kubectl kustomize deploy/k8s >/dev/null
```

新增/加强的单测：

- `stateapply`：一次事件只发一条 `UpsertStates`（2 行而不是旧的 3 条语句）、批内同一
  用户合并为一行且已读取最新 seq、新行 visible_start 取批内首次事件、乱序批不回退
  已读/可见边界；原有幂等、单事务、seq 连续性测试保留。
- `model`：`buildStateUpsertSQL` 的占位符、双字段、`greatest`/`CASE` 冲突语义。
- `auth`：命中不再查 Redis、TTL 过期回源、负结果不缓存、并发校验（-race）、LRU 上限、
  TTL 上限、TTL=0 关闭。
- `observability`：脱敏快路径零分配、混合大小写仍命中正则，以及快/慢路径 benchmark。
- `config`：yaml 下发的 `WindowMillis` 断言从 1 改为 3；gateway 的 SessionCache 默认值
  （2000ms/20000）与 env tag 也有单测锁定。

另外新增 `service/messages/internal/model/user_conversation_states_integration_test.go`
（build tag `integration`），用真实 Postgres 16 验证 SQL：纯可见行冲突不推进已读/不移动
可见边界、发送者重放不回退、乱序批只前进到最大 seq、发送者新行插入值等于
`max(visible_start, seq)`。本分支用本地 `postgres:16-alpine`（非集群）执行过：

```bash
DATABASE_URL='postgres://postgres:pg@127.0.0.1:55499/postgres?sslmode=disable' \
  go test -tags integration ./service/messages/internal/model/ -run TestUpsertStatesPostgres -count=1
```

## 19. messages 群成员 / 单聊关系的进程内 L1 缓存

分支 `refactor/claude/issue-704-l1cache`（从 `d5913159` 创建）。上一轮（§18 之前）给
messages 的 SendMessage 加了两层 Redis 缓存：群成员集合
`agents_im:group_members:{group_id}`（TTL 45s）和单聊好友关系
`agents_im:relation:{min}:{max}`（TTL 60s）。它们省掉的是 groups-rpc / friends-rpc 的
RPC，但**每条消息仍然要一次 Redis GET**；在热群、热好友对的压测里这仍是 messages 写
路径上固定的网络往返。本节在这两层 Redis（L2）前面再加一层**进程内 L1**，目标是让
热 key 的消息不再走 Redis。

### 19.1 设计

新增 `service/messages/internal/localcache`：泛型 `Cache[V]`，`container/list` 实现的
有界 LRU + 统一 TTL，`sync.Mutex` 保护，无新依赖、无后台 goroutine/定时器。

- `New[V](ttl, capacity)`：`ttl <= 0` 返回 `nil`（L1 关闭）；`capacity <= 0` 用
  `DefaultCapacity = 10000`。
- `Get(key) (V, bool)`：命中时把条目移到 LRU 队首；`now >= expiresAt` 视为未命中并
  就地删除（懒过期，不扫全表）。
- `Put(key, value)`：已存在则刷新值、TTL 与 LRU 位置；否则插入队首，条目数超过容量
  时从队尾淘汰最久未使用的条目。
- `Delete(key)`：给失效钩子用；`Len()/TTL()/Capacity()` 供测试与运维观察。
- `nil *Cache` 是合法的空缓存：`Get` 恒 miss，`Put/Delete` 是 no-op，调用方无需判空。

**接线**（接口不变，仍是 `groupsrpc.MemberSetCache` / `friendsrpc.RelationCache`）：

- `membercache.Cache`：`New(..., WithLocalCache(ttl, capacity))`。`GetMembers` 先查
  L1（key = `group_id`，value = 成员 id 集合）；L1 miss 才查 Redis；Redis 命中会**回填
  L1**；Redis miss 时上层仍调 groups-rpc，成功后 `SetMembers` 同时写 Redis 与 L1。
  L1 命中的返回切片是共享只读的（唯一调用方只遍历），写入时做一次拷贝，避免调用方
  持有原始切片后改坏缓存。
- `relationcache.Cache`：`New(..., WithLocalCache(ttl, capacity))`。key 仍是
  order-independent 的 `min:max`，value 为 `bool`；L1 miss 查 Redis，Redis 命中
  `"1"` 回填 L1；`Set` 只在 `friends == true` 时写 L1。
- `Invalidate`（两个 cache 都有，本轮仍未接 groups/friends 侧钩子）：同时删 L1 与
  Redis，保证将来接钩子时不会漏掉本地层。
- 进程内单一 L1 实例吗？不是：成员与关系各一个 `localcache.Cache`，容量/ TTL 各自独
  立配置，互不挤占。

**只缓存正向结果**：

- 群成员：空集合不写 L1（也不写 Redis，沿用原逻辑）。空集合会拒绝群里所有人，宁可不
  缓存。错误（Redis 报错、payload 损坏）同样不写 L1。
- 单聊关系：只缓存 `true`。非好友（`false`）**不写 L1**；Redis 仍按原语义缓存 `"0"`
  60s。这样"刚加好友"的请求最多只受 Redis 的 60s 窗口影响，不会被本地负缓存再额外
  多挡 1s。
- L1 命中只计 `agents_im_msg_cache_l1_total`，不再计 L2 的
  `agents_im_group_member_cache_total` / `agents_im_relation_cache_total`：后两者现在
  只统计**真正发生**的 Redis 查询，因此它们的 hit/miss 比例与次数就是 L2 的真实负载。

### 19.2 TTL 与容量

| 项 | 默认 | 配置 | 说明 |
|---|---|---|---|
| 群成员 L1 TTL | 1000ms | `GroupMemberCache.LocalTTLMillis` | `0` 关闭 L1 |
| 单聊关系 L1 TTL | 1000ms | `RelationCache.LocalTTLMillis` | `0` 关闭 L1 |
| 群成员 L1 容量 | 10000 | `GroupMemberCache.LocalCapacity` | `0` 用默认值 |
| 单聊关系 L1 容量 | 10000 | `RelationCache.LocalCapacity` | `0` 用默认值 |
| 群成员 Redis TTL | 45s | `GroupMemberCache.TTLSeconds` | 30–60s 收敛，语义不变 |
| 单聊 Redis TTL | 60s | `RelationCache.TTLSeconds` | 30–300s 收敛，语义不变 |

三份配置均下发：`deploy/k8s/etc/messages.yaml`、`etc/messages.yaml`、
`scripts/dev/etc/messages.yaml.tmpl`。**`LocalTTLMillis` 缺省（不写）等于 0，即 L1 关
闭**——这是有意的：旧 yaml 不会因为升级镜像而悄悄启用新缓存；部署 yaml 显式写 1000。
`config_test` 会加载 k8s yaml 并锁定 1000ms/10000，防止"struct 加了字段但部署 yaml
没下发"导致 L1 静默失效。

容量 10000 条按单条 value 估算（成员集合 key 数十字节 + id 切片）在 10MB 量级以内，
对 messages 256Mi 的 limit 安全；即便某个实例瞬间出现大量唯一 key，LRU 也会把内存压在
上限内。

### 19.3 失效语义（重要）

L1 是**纯进程内**缓存，没有 Pub/Sub、没有版本号、没有跨副本失效。因此：

- 群成员变更（加群/退群/被踢）：**本实例**最多 `LocalTTLMillis`（默认 1s）内仍可能命
  中旧成员集合；L1 过期后回源 Redis，Redis 最长再旧 45s（原有语义）。多副本各自独立，
  各自的最坏窗口相同。
- 删好友：同上，L1 最多 1s 旧；而 Redis 里"是好友"的正向条目仍可能保留到 60s（原有
  语义，未改变）。非好友结果不写 L1，所以**加好友**方向没有额外的 1s 延迟。
- 不改变鉴权结论的计算方式：命中缓存只是"少回源"，成员/好友校验仍用缓存里的集合/布
  尔值做判断；缓存不可用（Redis down / L1 关）时依旧 fail-open 回源 RPC，不会因为缓
  存故障拒消息。
- 重启进程 = L1 清空，行为退化为"只有 Redis"，无数据迁移问题。

这是明确的取舍：用"变更后最多 1s 的本地陈旧窗口"换掉热 key 每条消息一次 Redis 往返。

### 19.4 指标与预期

新增 `agents_im_msg_cache_l1_total{kind="group|relation",result="hit|miss"}`：

- `hit`：本次查询由 L1 回答，没有 Redis GET。
- `miss`：L1 未命中，回源 Redis（miss 率同时也近似"被保留的 Redis GET 比例"）。

预期（设计预期，**非实测**；真实 A/B 由 lead 执行，本分支禁止 SSH/部署/压测）：

- 40s 持续压测下，同一批热群 / 热好友对的 L1 命中率应 **>90%**（1s 窗口，客户端持续
  发消息的间隔远小于 1s；冷启动、成员集合首次加载、L1 过期后的第一次仍会 miss）。
- Redis GET（群成员 + 关系两类 key）预期下降 **80%+**；对应 messages 的 Redis 客户端
  CPU 与网络 syscall 下降。
- messages CPU 预期 **-3%~-8%**，吞吐小幅上升，P50 不变或略降（命中路径是 map 查找 +
  list 移动，无网络）。对 2C4G 的基线（§18：24.9% CPU、310 msg/s）而言，属于"消除
  固定小开销"的优化，不会改变 PG 仍为瓶颈的结论。
- 观察项：`agents_im_msg_cache_l1_total` 的 hit 比例、`agents_im_group_member_cache_total`
  与 `agents_im_relation_cache_total` 的绝对速率（应明显下降）、messages RSS（应基本
  不变，容量有界）。

### 19.5 回滚

| 粒度 | 动作 | 效果 |
|---|---|---|
| 只关 L1 | `GroupMemberCache.LocalTTLMillis: 0` 与 `RelationCache.LocalTTLMillis: 0`（或只关其中一个）→ 重启 messages | 立即退回"只走 Redis + RPC"的旧行为，无需回镜像 |
| 整层缓存 | `GroupMemberCache.Disabled: true` / `RelationCache.Disabled: true` | 连 Redis 层一起关，每条消息回源 RPC |
| 代码 | revert 本 commit | 接口未变，`WithLocalCache` 不传即旧行为 |

`LocalTTLMillis: 0` 是首选回滚：它只关 L1，Redis 45s/60s 语义与命中率保持不变，可用
来单独验证 L1 的收益/异常。

### 19.6 测试与验证（本分支实际执行）

```bash
go build ./... && go test ./... -count=1 && go vet ./...
go test -race ./service/messages/internal/{localcache,membercache,relationcache} -count=1
kubectl kustomize deploy/k8s >/dev/null
```

单测覆盖：

- `localcache`：Get/Put、TTL 到点即 miss 且删除、Put 刷新 TTL、LRU 淘汰（按"最近使
  用"而非插入顺序）、容量上限、Delete、`ttl=0` 返回 nil、nil cache 安全、并发读写
  （-race）。
- `membercache`：L1 命中后 Redis GET 为 0；默认（不传 `WithLocalCache`）仍逐次走
  Redis；TTL 过期回源 Redis；容量 2 时第三个群按 LRU 淘汰并在下次访问回源；空集合/
  Redis 错误/损坏 payload 都不写 L1；Invalidate 同时清两层；并发 Get/Set/Invalidate
  （-race）。
- `relationcache`：好友命中不再查 Redis；`false` 不写 L1 且每次都经 Redis（L2 缓存
  `"0"`）；TTL 过期回源；LRU 淘汰；Invalidate 清两层；并发（-race）。
- `groupsrpc`：用真实 `membercache` + 计数 Redis fake + 计数 lister 断言"首次 1 次
  RPC、1 次 Redis GET/SET，之后 10 次热读 0 RPC、0 Redis GET"。
- `friendsrpc`：用真实 `relationcache` + 计数 fake 断言热好友对 0 RPC / 0 Redis GET，
  且 friends-rpc 错误不被任何一层缓存。
- `observability`：新指标 `agents_im_msg_cache_l1_total` 的 kind/result 标签与计数。
- `config`：k8s yaml 下发 `LocalTTLMillis: 1000` / `LocalCapacity: 10000`（两个 cache
  各一组）。

### 19.7 未做项

| 项 | 状态 | 原因 |
|---|---|---|
| 主动失效（Pub/Sub / 版本号） | 未做 | 需要新增跨服务通道；本轮用 1s TTL 兜底，和 §18.2 的取舍一致 |
| 负结果短 TTL 本地缓存（非好友） | 未做 | 会让"刚加好友"多等一个本地 TTL；收益（陌生人重试）小于一致性代价，且 Redis 已缓存 `"0"` |
| L1 命中率 / 内存的进程内自监控 | 未做 | 指标已能从 Prometheus 算命中率；容量有界，不需要额外 gauge |
| singleflight 合并并发 miss | 未做 | 同一 key 的并发 miss 只会多几次 Redis GET（毫秒级），合并会引入额外同步与错误传播复杂度 |
| 真实集群压测与 A/B | **待 lead** | 本分支只写代码/单测/文档，禁止 SSH/部署/压测；§19.4 是预期不是测量 |

## 20. messages L1 缓存实测（lead，2026-11-29）

镜像 `messages:l1-msgopt`（commit 合并后），同参数 30s：

| 指标 | round2 | +L1 | 变化 |
|---|---|---|---|
| 群聊单群 10 并发 | 341.0 msg/s | **380.9 msg/s** | **+11.7%** |
| P50 | 24.7 ms | **21.3 ms** | -14% |
| messages CPU 均值 | 24.3% | **21.9%** | -10% |
| Redis CPU 均值 | 4.8% | **3.6%** | -25% |
| postgres CPU 均值 | 18.6% | 17.7% | -5% |
| 10 群 30 并发 | 348.6 msg/s | 351.3 msg/s | 持平（25×500） |

- L1：群成员/好友关系各 1s TTL、10000 条容量，只缓存正向结果；
- 回滚：`GroupMemberCache.LocalTTLMillis: 0` + `RelationCache.LocalTTLMillis: 0`，重启 messages，不换镜像；
- 归档：`/opt/agents-im/images/messages-l1-msgopt.tar`；
- 语义：踢人/删好友在热实例上最多 1s 陈旧。

## 21. messages Postgres seq 号段预分配（issue #704，默认关闭）

分支 `refactor/claude/issue-704-segment`（从 `8f783e0c` 创建）。§14 的写批量路径每个
批次都要执行一次

```sql
update conversation_threads set max_seq = max_seq + $n, updated_at = now()
where conversation_id = $1 returning max_seq
```

这条语句持有会话行的行锁，是同一会话所有写批次唯一的串行点。本节把这次分配从
**每批一次**降到**每号段一次**：进程一次领 `SegmentSize` 个 seq 放在内存，后续批次
直接从号段里切。思路同 OpenIM 的 Redis 号段，但分配器是内联在写事务里的 Postgres
`update`。**默认关闭（`SegmentSize: 0`）；关闭时 SQL、事务边界与 ACK 语义和 §14
逐字节一致。**

### 21.1 原理

配置项 `WriteBatch.SegmentSize`（`0` = 关闭，默认；`>0` = 开启，必须 `>= MaxBatch`，
建议 `100`）。开启后 `Batcher` 为每个会话维护一份内存号段 `{next, high}`（互斥保护；
同一会话同一时刻只有一个 run goroutine 消费，所以不存在两个批次抢同一段）：

1. 批次需要 `n` 个 seq（`n <= MaxBatch`）时，先看该会话号段的剩余
   `high - next + 1`；够 `n` 就直接切出 `[next, next+n-1]`，**这一批不碰
   `conversation_threads`**。
2. 不够（或第一次写）时，在**本批事务内**调用一次
   `AllocateSeqRange(SegmentSize)`，拿到 `[last-SegmentSize+1, last]`，切出前 `n` 个，
   剩下的留给后续批次。分配和其它写操作同事务：批次回滚，号段分配也一起回滚。
3. 只有批次事务提交成功后，新的 `{next, high}` 才写回内存；回滚的号段绝不对外可见，
   避免发出数据库并未预留的 seq。
4. 号段用完（`next > high`）即从内存删除，下一批重新领段。
5. 防御分支：`n > SegmentSize`（配置层会拒绝这种组合，包内仍兜底）时退回按批分配，
   SQL 与关闭号段时完全一致。

ACK 仍然返回每条消息的真实 seq；`InsertBatchReturning` 的多行插入、幂等键处理、
重试/去重路径都没有改变。新增指标
`agents_im_messages_seq_segment_alloc_total`：每领到一个号段 +1（分配语句成功即计；
批次事务随后回滚不会回减，关闭号段时恒为 0）。

### 21.2 开启方式

yaml（`deploy/k8s/etc/messages.yaml`、`etc/messages.yaml`、`scripts/dev/etc/messages.yaml.tmpl`
都下发默认 0）：

```yaml
WriteBatch:
  WindowMillis: 3
  MaxBatch: 32
  TxTimeoutMillis: 5000
  Attempts: 3
  SegmentSize: 100      # 0=关闭；>0 必须 >= MaxBatch
```

不重建镜像的 A/B 用 env 覆盖 yaml：

```bash
kubectl -n agents-im set env deploy/messages MESSAGES_WRITE_BATCH_SEGMENT_SIZE=100
# 回滚
kubectl -n agents-im set env deploy/messages MESSAGES_WRITE_BATCH_SEGMENT_SIZE=0
```

env 在 yaml 之后解析，校验也在 env 覆盖之后：`MESSAGES_WRITE_BATCH_SEGMENT_SIZE`
必须是 >= 0 的整数，且开启时 `>= MaxBatch`（默认 32；`MESSAGES_WRITE_BATCH_MAX`
可覆盖），否则进程启动失败（`log.Fatalf`），不会带着半开状态跑。

### 21.3 空洞语义（开启前必读）

号段分配后，这些 seq 已经记在 `conversation_threads.max_seq` 上，但消息行要等批次
提交才存在。因此开启后：

- **崩溃/重启会浪费当前号段未用的 seq**：例如号段 `1..100`、写了 `1..30` 后进程退出，
  新进程从 `100` 继续领段，写出 `101..130`，`31..100` 永远不会存在。单次浪费最多
  `SegmentSize-1` 个 seq。
- **正常运行时也可能留小段空洞**：当号段剩余不够下一批（例如剩 4 个、下一批 10 条）时，
  不能把一批拆到两段（会破坏批内 seq 连续），剩余部分直接放弃并领新段，浪费最多
  `MaxBatch-1` 个 seq。
- **多副本**：每个副本各自领段，各段互不重叠，seq 仍唯一；但不同副本的提交顺序可能
  交错，所以「按 seq 排序」和「按提交时间排序」在同会话内不保证一致（未开启时同会话
  的 seq 与提交顺序一致）。
- **客户端必须按 seq 拉取，不假设连续**：ACK / 下行事件里的 seq 都是真实的，但可能
  跳过一段；客户端增量同步用「已拿到的最大 seq」做游标即可，不要用「seq+1 必须存在」
  或「条数 = max_seq」之类的假设。
- **`max_seq` 变成「已预留上界」而不是「最大已写 seq」**。这会直接影响仍按
  `conversation_threads.max_seq` 计算的读路径：未读数（`max_seq - last_read_seq`）
  可能偏大；`UpdateAfterMessage` 的 `max_seq = seq` 守卫可能一直不命中，导致会话列表的
  末条消息/时间停在旧值（新会话甚至没有末条）。`mark_conversation_as_read` 的
  `has_read_seq <= max_seq` 校验、响应里的 `MaxSeq`/`UnreadCount` 也都按这个水位算；
  客户端如果把 `MaxSeq` 当「已见末条」回传，会把尚未写入的预留 seq 标成已读，这些
  消息之后真正写入时不会再计入未读。**本分支只改写入分配，没有改这些读路径**，所以
  `SegmentSize > 0` 目前只适合做吞吐/CPU 的 A/B，不适合直接对用户面开启；A/B 时不要
  让真实客户端参与。若要在生产长期开启，后续需要把「分配水位」拆到独立的计数（新列
  或新表），让 `max_seq` 继续表示最大已写 seq——那是另一个改动，不在本分支。
- **内存**：每个用过号段的会话常驻一条 `{next, high}`（几十字节），号段用尽即删除；
  长期存活且写不满一段的会话会各留一条。

### 21.4 预期与测量

- `update ... max_seq + N` 的调用次数从「每批一次」降到「每号段一次」：按批大小 `b`
  折算，约每 `SegmentSize` 条消息一次（`SegmentSize=100`、每批 10 条时是 1/100）。
  用 `rate(agents_im_messages_seq_segment_alloc_total[1m])` 对照消息速率验证；
  `pg_stat_statements` 里这条 UPDATE 的 `calls` 应同比下降。
- 同会话批次不再每批抢 `conversation_threads` 行锁，热会话的锁等待应减少；预期
  postgres CPU 小幅下降，messages CPU 小幅下降（少一次往返/加锁），吞吐不保证明显
  变化（写路径还受 insert、鉴权校验、管道等支配）。
- A/B 方法同 §19/§20：同一镜像，只切换 `MESSAGES_WRITE_BATCH_SEGMENT_SIZE`，相同
  压测参数各跑 30s，记录吞吐、P50/P99、messages/postgres CPU、以及两个 seq 指标。

### 21.5 回滚

`WriteBatch.SegmentSize: 0`（或 env `MESSAGES_WRITE_BATCH_SEGMENT_SIZE=0`）重启
messages 即回到 §14 的逐批分配，无 schema 迁移、无数据修复。已经产生的空洞不需要
处理：它们只是「不存在的 seq」，`max_seq` 仍是预留上界，回滚后的第一批从它继续
分配，不会复用已发过的号段。

### 21.6 测试

`service/messages/internal/writebatch/batch_test.go`（fake model 统计
`AllocateSeqRange` 调用次数）：

- `SegmentSize=100`、每批 10 条、共 30 条 → `AllocateSeqRange` 只调用 1 次，
  seq 连续 `1..30`，`max_seq=100`；
- 写满 100 条后第 11 批 → 第 2 次分配，seq 从 `101` 开始；
- `SegmentSize=0` → 每批一次分配、seq 连续、`max_seq` 等于最后写入 seq（与现状一致）；
- 模拟进程退出（丢弃内存号段后新建 Batcher）→ 重启后领新段，`31..100` 成为空洞，
  seq 仍唯一、递增；
- 号段剩余不足下一批 → 放弃余量领新段（`1..6` 后 `11..16`）；
- `SegmentSize < MaxBatch` 的防御分支 → 退回按批分配；
- 4 个会话并发写 → 各自独立号段、各自 `1..9`，`-race` 通过；
- 原有 writebatch 测试全部保留并通过。

验收命令：

```bash
go build ./... && go test ./... -count=1 && go vet ./...
go test -race ./service/messages/internal/writebatch -count=1
kubectl kustomize deploy/k8s >/dev/null
```

## 22. PG 号段 A/B 实测（lead，2026-11-29）

镜像 `messages:segment-msgopt`，同一脚本 30s、10 并发、单群：

| 指标 | SegmentSize=0（关） | SegmentSize=100（开） | 变化 |
|---|---|---|---|
| 吞吐 | 389.6 msg/s | **429.1 msg/s** | **+10.1%** |
| P50 | 21.7 ms | **19.5 ms** | -10% |
| P95/P99 | 39.0 / 48.1 | 35.9 / 44.5 | 略降 |
| 500/503 | 364 / 225 | **44 / 24** | 大幅减少 |
| messages CPU | 22.5% | 22.4% | 持平 |
| postgres CPU | 19.9% | 17.9% | -10% |
| maxSeq vs 成功数 | 11696 / 11696（连续） | **13200 / 12880（差 320）** | 出现预留空洞 |

结论：号段把 seq 分配的 DB 往返从"每批一次"降到"每 100 条一次"，吞吐 +10%、PG CPU -10%、shedding 减少。

**但读路径语义被破坏**（子任务已警告）：`conversation_threads.max_seq` 变成"已预留上界"，`unreadCount = maxSeq - last_read_seq` 会偏大（实测 13200 vs 实际 12880），会话列表末条/时间可能停滞，`markRead` 上界放宽。因此：

- 当前**默认关闭**（`SegmentSize: 0`），仅用于压测；
- 生产启用前，必须把"预留水位"拆到独立列（如 `reserved_seq`），让 `max_seq` 继续表示"最大已写 seq"；
  该拆分已由 §23（分支 `refactor/claude/issue-704-reserved-seq`）实现；
- 回滚：`MESSAGES_WRITE_BATCH_SEGMENT_SIZE=0`，无需换镜像。

镜像归档：`/opt/agents-im/images/messages-segment-msgopt.tar`。


## 23. reserved_seq 与 max_seq 拆分（issue #704 读路径修复）

分支 `refactor/claude/issue-704-reserved-seq`（从 `f7575bd0` 创建）。§21/§22 的号段
预分配把 `conversation_threads.max_seq` 变成了「已预留上界」，而读路径全部按它计算：
未读数虚高（实测 13200 vs 实际 12880）、`UpdateAfterMessage` 的 `max_seq = seq` 守卫
打不中导致会话末条/时间停滞、markRead 的上界被放宽。本节把「预留水位」拆到独立列，
**`max_seq` 恢复为「最大已写 seq」**，号段继续只负责吞吐。

### 23.1 拆分原理

`conversation_threads` 现在有两个水位：

| 列 | 含义 | 谁推进 |
|---|---|---|
| `max_seq` | **最大已写 seq**（读路径唯一依据） | 未开启号段：`AllocateSeqRange`；开启号段：每批写完后在同一事务内 `AdvanceMaxSeq(本批最大 seq)` |
| `reserved_seq` | **已预留上界**（每次预留后 `>= max_seq`），只给下一次分配定位 | 开启号段：`ReserveSeqRange`；未开启号段：不推进（可能暂时落后，下次预留用 `greatest` 补齐） |

写路径（`WriteBatch.SegmentSize > 0`）：

1. 号段用尽/首次写：`EnsureConversation`（幂等建行，`ON CONFLICT DO NOTHING`）+
   `ReserveSeqRange(SegmentSize)`，一条
   `update ... set reserved_seq = greatest(reserved_seq, max_seq) + $2 ... returning reserved_seq`
   领段；把 `[reserved-SegmentSize+1, reserved]` 放进进程内。**这一步不碰 `max_seq`。**
2. 后续批次从内存号段切出 `n` 个 seq，这一批不碰 `conversation_threads`。
3. 每个批次在**同一个事务内**写完多行消息后调用
   `AdvanceMaxSeq(本批最大 seq)`（`max_seq = greatest(max_seq, $2)`）。事务提交才生效：
   回滚时本批的 `max_seq` 推进（以及同事务内刚领的号段）一起回滚，失败的批次不消耗
   已写水位，进程内号段指针也只在提交后才前移（`installSeqReservation`）。
4. 号段剩余不够下一批：放弃余量领新段（seq 空洞留在 `reserved_seq` 里）；批次比
   `SegmentSize` 还大（配置层已拒绝，包内兜底）时按批预留 `count` 个，仍然只推进
   `reserved_seq`，写完再 `AdvanceMaxSeq`。

未开启号段（默认）时走原来的 `AllocateSeqRange(n)`：一条语句推进 `max_seq`，
SQL、事务边界、ACK 语义与 §14 逐字节一致；`reserved_seq` 这一列此时不参与分配，
可能暂时小于 `max_seq`，下次开启号段时 `ReserveSeqRange` 的
`greatest(reserved_seq, max_seq)` 会补齐（不需要修数据）。

读路径**没有改动**，继续只读 `max_seq`：`unreadCount = max_seq - last_read_seq`、
`ConversationSeqState.MaxSeq/LastMessage`、`mark_conversation_as_read` 的
`has_read_seq <= max_seq` 校验。`UpdateAfterMessage` 的守卫也保持 `max_seq = seq`：
号段开启后本批末条能命中（这正是之前失效的末条更新）；更晚的批次已推进 `max_seq`
时，旧事件不命中是正确行为（最后一批的末条会覆盖，乱序/重放不会让预览回退）。

### 23.2 迁移

`db/migrations/029_conversation_threads_reserved_seq.sql`：

```sql
ALTER TABLE conversation_threads
    ADD COLUMN IF NOT EXISTS reserved_seq bigint NOT NULL DEFAULT 0;

UPDATE conversation_threads
SET reserved_seq = greatest(reserved_seq, max_seq)
WHERE reserved_seq < max_seq;

COMMENT ON COLUMN conversation_threads.reserved_seq IS
    'seq 号段预分配的已预留上界（每次预留后 >= max_seq）；max_seq 仍表示最大已写 seq';
```

- **在线安全（生产 PG16）**：`add column` 带常量默认值只改元数据、不重写表；
  回填是一条 `where reserved_seq < max_seq` 的条件 UPDATE，存量行各更新一次，
  重跑影响 0 行。
- **幂等**：`if not exists` + 条件回填 + `comment on column` 均可重复执行
  （本地 PG16 集成测试连跑多次验证）。
- **上线顺序**：先迁移再加配置。旧代码不读写 `reserved_seq`，迁移可以先于镜像
  发布；开启 `SegmentSize > 0` 前必须确认列已存在，否则号段分配的 SQL 会报
  `column "reserved_seq" does not exist`。

### 23.3 开关

`WriteBatch.SegmentSize` 默认仍是 `0`（关闭，先压测再决定是否改默认 100）：

```yaml
WriteBatch:
  WindowMillis: 3
  MaxBatch: 32
  TxTimeoutMillis: 5000
  Attempts: 3
  SegmentSize: 0        # 0=关闭；>0 必须 >= MaxBatch
```

A/B 不重建镜像用 env：

```bash
kubectl -n agents-im set env deploy/messages MESSAGES_WRITE_BATCH_SEGMENT_SIZE=100
# 回滚
kubectl -n agents-im set env deploy/messages MESSAGES_WRITE_BATCH_SEGMENT_SIZE=0
```

语义差异只在「预留」这一步：开启后 `reserved_seq` 会超前于 `max_seq`，读路径
不受影响；关闭后两个水位重新同步推进，`max_seq` 依旧等于最后写入的 seq。

### 23.4 空洞语义（reserved 有空洞、max_seq 连续）

- **seq 流有空洞**：号段没用完就退出（崩溃/重启）或剩余不够下一批时，那部分 seq
  永远不会写出。单次浪费最多 `SegmentSize-1`（崩溃）或 `MaxBatch-1`（放弃余量）。
- **`reserved_seq` 有空洞**：同理，预留上界会跳过这些号；它只用于下次分配定位。
- **`max_seq` 连续**：每批提交后都推进到**本批最大已写 seq**，所以
  `max_seq == max(messages.seq)`。客户端按 `seq < max_seq` 增量拉取不会漏消息；
  `pull_messages`/ACK 里的 seq 仍是真实值，可能跳过一段。
- **不做「条数 = max_seq」假设**：空洞是真实的缺失 seq，客户端用「已拿到的最大
  seq」做游标即可。
- **多副本**：各副本号段互不重叠，seq 唯一；提交顺序可能与 seq 顺序交错。旧号段
  的迟到批次仍会写入自己的行，但 `AdvanceMaxSeq` 用 `greatest` 不会把 `max_seq`
  回退，也不会把会话预览回退到更旧的末条（`UpdateAfterMessage` 的 `max_seq = seq`
  守卫只让真正的最大已写 seq 命中）。
- **内存**：每个用过号段的会话常驻 `{next, high}`（几十字节），用完即删。

### 23.5 预期

- 读路径恢复未开启号段时的语义：`unreadCount` 不再包含预留 headroom；会话列表
  末条/时间正常更新；`markRead` 上界回到「最大已写 seq」（客户端传预留上界会被拒）。
- 写路径与 §22 完全一致：预分配仍把 seq 分配的 DB 往返从「每批一次」降到「每
  号段一次」，吞吐 +10% 的收益保留；每批多一条 `AdvanceMaxSeq` UPDATE（同一事务
  内、命中同一行，无额外锁等待），预期对 §22 的 A/B 数字影响在噪声内。
- 指标不变：`agents_im_messages_seq_segment_alloc_total` 仍按领段计数；
  `pg_stat_statements` 里号段 UPDATE 仍是每号段一次，新增的是每批一次的
  `update ... set max_seq = greatest(...)`。

### 23.6 回滚

`WriteBatch.SegmentSize: 0`（或 env `MESSAGES_WRITE_BATCH_SEGMENT_SIZE=0`）重启
messages 即回到逐批分配：`AllocateSeqRange` 同时推进两个水位。已产生的空洞不需要
处理（不存在的 seq 不会复活，`max_seq` 已等于最大已写 seq，新批次从它继续）。
`reserved_seq` 列可以先保留（默认 0，旧代码不读它）；回滚后 `max_seq` 照旧推进、
`reserved_seq` 不再变化（可能暂时小于 `max_seq`，没有读路径依赖它），再次开启号段时
`ReserveSeqRange` 的 `greatest(reserved_seq, max_seq)` 会自愈，无需数据修复。
确认不再启用号段后可以 `alter table conversation_threads drop column reserved_seq`。

### 23.7 测试

单元（fake model，统计两个水位的调用与取值）：

- `SegmentSize=100`、每批 10 条、共 30 条 → 1 次 `ReserveSeqRange`、
  0 次 `AllocateSeqRange`、`max_seq=30`、`reserved_seq=100`；
- 每批之后立即断言 `max_seq == 本批末条 seq`（`TestSegmentMaxSeqTracksEveryBatch`）；
- 号段用尽领第二段 → `max_seq=110`、`reserved_seq=200`；
- 关闭号段 → 每批一次 `AllocateSeqRange`、两个水位同步（`max_seq=reserved_seq=30`）；
- 模拟重启 → 新号段 `101..110`，`max_seq=110` 连续，`reserved_seq=200`，
  `31..100` 只是 reserved/seq 空洞；
- 批次失败（insert 注入错误）→ `max_seq`/`reserved_seq` 都不动，重试仍拿到 `1`；
- 4 个会话并发 → 各自独立号段、各自 `1..9`。

集成（`-tags integration`，真实 Postgres 16 + 已应用迁移）：

- 迁移 `029` 重复执行幂等；`max_seq=42/reserved_seq=0` 的存量行回填为 42，
  再跑不变；新行默认 0；
- `SegmentSize=100` 写 30 条 → `max_seq=30`、`reserved_seq=100`、seq 连续；
  `UpdateAfterMessage(末条)` 命中，重放旧 seq 不改变末条；
- 重启后（新 Batcher）写 5 条 → seq `101..105`、`max_seq=105`、`reserved_seq=200`，
  `max_seq == max(messages.seq)`；
- 读路径：`GetConversationsSeqState` 的 `MaxSeq=7`、`UnreadCount=7`、末条为第 7 条；
  `MarkConversationAsRead(has_read_seq=100)` 被拒，`has_read_seq=7` 成功后未读归零。

验收命令：

```bash
go build ./... && go test ./... -count=1 && go vet ./...
go test -race ./service/messages/internal/writebatch ./service/messages/internal/stateapply -count=1
kubectl kustomize deploy/k8s >/dev/null
# 集成（需本地 Postgres 16 + db/migrations，见 §23.7 的 DSN 约定）
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
  go test -tags integration ./db/ ./service/messages/internal/writebatch/ ./service/messages/internal/logic/ -count=1
```

## 24. reserved_seq 拆分后 A/B（lead，2026-11-29）

迁移 `029_conversation_threads_reserved_seq.sql` 已在生产执行（104 行回填）；镜像 `messages:reserved-msgopt`。

| 指标 | SegmentSize=0 | SegmentSize=100 | 变化 |
|---|---|---|---|
| 吞吐 | 382.5 msg/s | **400.5 msg/s** | +4.7% |
| P50 | 22.1 ms | 20.6 ms | -7% |
| maxSeq vs 成功数 | 11478 / 11478 | **12344 / 12019** | 325 个空洞（2.7%） |
| unreadCount | 11478（正确） | 12344（含空洞） | 虚高 2.7% |
| reserved_seq | 0 | 12400（> max_seq 12344） | 拆分生效 |

结论：

- `reserved_seq` 拆分**生效**：`max_seq` 只反映已写水位（12344），预留水位独立（12400）；
- 但号段开启后，失败/超时的批次会**烧掉**已发出的 seq，形成 325 个空洞，`unreadCount = max_seq - last_read` 仍会把空洞算进去；
- 吞吐提升只有 +4.7%（上一轮未拆分时 +10%，本轮受 667×500/376×503 影响）；
- 因此 **仍默认关闭**（`SegmentSize: 0`），`reserved_seq` 列保留（旧代码不读、可随时再开）。

要安全启用，还需要在以下方案中选一个：

1. 接受空洞，并把未读数改成"按实际消息计数"（需要额外计数列或查询）；
2. 失败批次回收 seq（仅当确定未提交时安全，否则会重复 seq，不建议）；
3. 只对低价值/高吞吐场景开启（如大群广播），单聊保持逐批分配。

镜像归档：`/opt/agents-im/images/messages-reserved-msgopt.tar`。

## 25. DDD 分层改造（Phase 1，issue #704 样板）

### 25.1 范围

- 只改 `service/messages/internal/` 的内部分层：新增 `domain` / `application` / `infrastructure`，
  `logic/` 退化为 gRPC 适配器；
- **行为不变**：proto、DB schema/迁移、`send_message`（批量、seq 号段、幂等）、`pull_messages`、
  `mark_read`、`conversation_seqs` 的语义、错误码、SQL 结果全部保持；现有单测/集成测试通过；
- **不接 outbox / 不发事件**：`domain/event` 只定义 `MessageSent` / `MessageRead`，
  组合根接 `NoopPublisher`；
- **不重写 SQL**：`writebatch`（同会话组提交）、`stateapply`（派生状态合并）、goctl `model`
  原样复用，只是藏到 `infrastructure` 端口后面；
- 设计文档：[ddd-context-map.md](../design-docs/ddd-context-map.md)。

### 25.2 目录（in-place，无大规模移动）

```
service/messages/internal/
├── domain/                          # 纯领域（无 proto/go-zero/pgx/redis/database/sql）
│   ├── model/                       # Message/Content/Conversation/ConversationID/
│   │                                #   MessageID/Seq/SeqRange/ReadProgress/ConversationState
│   ├── repository/                  # MessageRepository/ConversationRepository/StateRepository
│   ├── event/                       # MessageSent / MessageRead（仅定义）
│   ├── service/                     # SeqAllocator 端口 + AssignSeqs 纯逻辑
│   └── errors/                      # Code + ErrNotFound/ErrForbidden/ErrIdempotentConflict
├── application/
│   ├── command/                     # SendMessage / MarkRead
│   ├── query/                       # ListMessages / ConversationSeqs
│   └── port/                        # Clock/IDGenerator/EventPublisher/UnitOfWork/
│                                    #   Admission/StateProjector/DeliveryPublisher/Access
├── infrastructure/
│   ├── persistence/postgres/        # 三个 repository + Store(UnitOfWork) + SeqAllocator
│   ├── cache/                       # L1 适配器（Phase 1 不改变既有缓存行为）
│   ├── rpc/                         # 群成员读访问 ACL 适配器
│   ├── queue/                       # admission / 派生状态投影 / 下行投递适配器
│   ├── idgen/, clock/, event/, errormap/
│   └── ...
├── interfaces/grpc/                 # 领域错误 → gRPC 错误映射（MapError）
├── logic/                           # gRPC 适配器（proto ↔ application，无 SQL/事务）
└── svc/                             # composition root（App() 懒组装）
```

新增/修改文件数量：`domain` 9 个（含测试）、`application` 11 个（含测试）、
`infrastructure` 17 个（含集成测试）、`interfaces` 1 个、`svc` 1 个；`logic` 删除
`access.go` / `reads.go`，其余为改写。

### 25.3 旧路径 → 新路径映射

| 旧位置 | 新位置 | 说明 |
|---|---|---|
| `logic/send_message_logic.go` 的 normalize + ACL | 仍留在 `logic`（proto/ACL 适配） | 好友 / 群成员 / 附件预检仍走既有 fail-open 缓存客户端；Phase 3 随 identity/social 下沉 |
| `logic/send_message_logic.go` 的 persist/pipeline | `application/command/send_message.go` + `infrastructure/{persistence/postgres,queue}` | 准入 → 幂等写 → 状态投影 →（仅新消息）下行；顺序不变 |
| `logic/mark_conversation_as_read_logic.go` + `reads.go` 的 `setHasReadSeqMax` | `application/command/mark_read.go` + `persistence/postgres.StateRepository` | FOR UPDATE 事务改由 `UnitOfWork` 回调持有，不在 logic |
| `logic/pull_messages_logic.go` + `reads.go` 的 `loadMessagesForUser` | `application/query/list_messages.go` + `query/states.go` | visible_start / max_seq 裁剪语义不变 |
| `logic/get_conversations_seq_state_logic.go` + `reads.go` 的 `loadConversationSeqStates` | `application/query/conversation_seqs.go` | 定向修复 / 全量修复 / 无权过滤不变 |
| `logic/access.go` | `infrastructure/rpc/access.go`（实现 `port.ConversationAccessChecker`） | 单聊参与人判定在领域 `ConversationID` |
| `logic/message_rules.go` 的校验规则 | `domain/model/{content,message,conversation,seq}.go` | 文案/错误类别逐条对齐；logic 只留薄封装 |
| `model.IsPostgresUniqueViolation` 分支 | `infrastructure/persistence/postgres/message_repository.go` | 23505 → 重读比对 hash；23514 → InvalidArgument("invalid message") |
| `svc.ServiceContext` 手工 wiring | `svc.Application` + `svc.ServiceContext.App()` | 组合根唯一入口 |
| `logic/message_rules.go messagePayloadHash` | `domain/model.Message.ComputePayloadHash()` | JSON 形状（字段名/顺序/omitempty）保持，历史行 sha256 可继续比对 |

保留的兼容 shim：

- `logic/message_rules.go` 仍保留 `normalizeMessageRequiredID` / `normalizeConversationID` /
  `normalizeMessageContent` / `applyMessageOriginMetadata` / `normalizePullRange`，
  它们只委派给领域值对象（`normalizePullRange` 仅供 admin 只读投影）。
- `logic/convert.go` 仍保留 `messageToPB` / `seqStateToPB`（admin / `get_message_ref` 两个只读投影
  仍直接读 goctl model，无 SQL/事务）；新读写路径用 `domainMessageToPB` / `domainStateToPB`。

### 25.4 依赖门禁

新增 `scripts/verify/verify-ddd-boundaries.sh`，已接入 `scripts/verify-static.sh`：

- `domain/` 禁止 proto / go-zero / pgx / redis / `database/sql` / gRPC / apperror/rpcerror /
  observability / gateway / 任何外向层；
- `application/` 禁止 adapter / framework / DB 驱动 / writebatch / pipeline；
- `infrastructure/` 禁止 import `logic` / `svc` / `interfaces`；
- `logic/` 禁止 `database/sql`、`go-zero/core/stores`、pgx、`Transact(`、`QueryRowCtx` 等，
  也禁止直接 wiring `writebatch` / `stateapply`。

结果：

```
$ bash scripts/verify/verify-ddd-boundaries.sh
ddd boundaries passed (messages context)

$ bash scripts/verify-static.sh
layout verification passed
ddd boundaries passed (messages context)
Migration immutability check passed.
static verification passed
```

### 25.5 测试与验收

新增测试：

- domain：`domain/model/{message,conversation,seq}_test.go` — 空内容、非法 seq、越权、
  单/群形状、`ReadProgress.Advance` 边界、payload_hash 稳定性；
- application：`application/command/{send_message,mark_read}_test.go` — fake repository 下的
  幂等重放/冲突、seq 连续、准入失败、错误映射；mark_read 的 clamp/更新标记/上界/负数/NotFound/Forbidden；
  `application/query/query_test.go` — 可见窗口裁剪、无权过滤；
- 错误映射：`interfaces/grpc/errors_test.go`（domain → gRPC 的 code/message 逐条对齐、
  Internal cause 不泄露）、`infrastructure/errormap/errormap_test.go`（存储/apperror → domain）；
- infrastructure：`infrastructure/cache/l1_test.go`；`infrastructure/persistence/postgres/
  repository_integration_test.go`（`-tags integration`，无 DSN 自动 skip）覆盖 Append/幂等/冲突/
  分页/状态/已读事务/SeqAllocator。

本机执行结果（无本地 Postgres，集成测试 skip）：

```
$ go build ./... && go test ./... -count=1 && go vet ./...
EXIT 0（全量包通过；集成测试因无 DATABASE_URL 而 skip）

$ go test -race ./service/messages/internal/... -count=1
ok  .../application/command  1.026s
ok  .../application/query    1.024s
ok  .../domain/model         1.021s
ok  .../infrastructure/cache 1.058s
ok  .../logic                1.107s
ok  .../writebatch           1.051s
...（全部 ok，含 pipeline/stateapply/svc）

$ kubectl kustomize deploy/k8s >/dev/null
KUSTOMIZE_OK
```

集成测试运行方式：

```bash
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
  go test -tags integration ./service/messages/internal/infrastructure/persistence/postgres/ -count=1
```

### 25.6 未做项（留到 Phase 2/3）

1. **outbox / 事件发布**：`domain/event` 只有类型，`EventPublisher` 接的是 `NoopPublisher`；
   没有 `message_outbox` 表、没有 relay、没有 Kafka 事件；
2. **`RecallMessage`**：proto 已固定但无既有用例，仍返回 `Unimplemented`（不造空 handler）；
3. **读路径缓存**：`infrastructure/cache` 只提供 L1 适配器与单测，既有 member/relation 缓存 wiring
   不变（避免行为变化）；
4. **identity / social / resource / admin / gateway / agent**：不在本阶段；
5. **`logic` 的两处保留**：proto 规范化 + 写路径 ACL 预检（Phase 3 随端口下沉）；
   admin / `get_message_ref` 仍读 goctl model（Phase 4 迁到 query 层）。

### 25.7 风险

- **幂等指纹**：`payload_hash` 的 JSON 形状是跨版本契约，已用测试钉住；改动字段顺序/omitempty
  会让历史消息的幂等重放被判成冲突；
- **懒组装**：`svc.App()` 首次调用构建 adapter（mutex + 构造，微秒级）；测试中若在第一次调用后
  再替换 `svcCtx` 依赖不会生效（现有测试均在首次调用前注入）；
- **错误文案**：domain errors 到 apperror 的映射逐条对齐，新增错误码时必须同时改
  `interfaces/grpc.MapError` 与 `infrastructure/errormap`，否则会出现“服务端有类别、客户端被兜底成
  Internal”的漂移；
- **Phase 2 迁移路径**：outbox publisher 替换 Noop 时，注意 `SendMessage` 的 dedup 分支不应重复发事件
  （Phase 1 已只在 !Deduplicated 时调用 publisher）。

## 26. `-tags no_k8s` 前后对比（lead，2026-11-30）

背景：go-zero 默认注册 Kubernetes resolver（`zrpc/resolver/internal/register.go` 的 `no_k8s` 反向 tag），会引入 `k8s.io/client-go`。我们全部用 `Target`/`Endpoints` 直连 DNS，不使用 k8s/etcd 服务发现，可安全排除。

| 指标 | 之前（默认 tags） | 之后（`-tags no_k8s`） | 变化 |
|---|---|---|---|
| gateway 镜像 | 100 MB | **53.3 MB** | **-47%** |
| messages 镜像 | 107 MB | **60 MB** | **-44%** |
| gateway 空闲内存 | 38.9 MB | **13.7 MB** | **-65%** |
| messages 空闲内存 | 21.8 MB | **13.2 MB** | -39% |
| gateway 压测内存峰值 | 42.3 MB | **19.7 MB** | -53% |
| messages 压测内存峰值 | 31.0 MB | **27.1 MB** | -13% |
| 吞吐（30s/10 并发） | 382.6 msg/s | 396.0 msg/s | +3.5%（噪声范围） |
| P50 | 22.1 ms | 21.8 ms | 持平 |
| 429 削峰 | 2295 | 2527 | 持平 |

结论：

- 镜像体积约减半，容器空闲内存 gateway 降 65%、messages 降 39%；
- 吞吐/延迟在噪声范围内，**这不是吞吐优化**；
- 前提：不使用 k8s/etcd 服务发现；将来若启用，去掉 tag 重新构建即可回滚。

镜像归档：`/opt/agents-im/images/{gateway,messages}-nok8s-msgopt.tar`。

## 27. Redis-Stream 异步写链路（issue #704，默认关闭）

### 27.1 目标与边界

同步写路径的 ACK 延迟 = 一条会话行锁 UPDATE（分配 seq）+ 一条多行 INSERT 的提交时间。
本节实现 OpenIM 形态的**异步写**：SendMessage 通过校验/准入后只做一次 Redis `XADD`，
立即 ACK `{server_msg_id, client_msg_id, send_time, seq: 0}`；持久化、seq 分配、派生状态
与下行推送由进程内 consumer 批量完成。

- 默认关闭（`AsyncWrite.Mode: ""`），关闭时走原有同步路径，**行为逐字节不变**；
- 不改 proto：`SendMessageResponse` 不变，`seq=0` 复用现有字段；
- 不做 SSH/部署/压测（由 lead 执行）。

### 27.2 链路

```
SendMessage (gRPC)
  └─ normalize：单聊好友 / 群成员 / 附件校验（现有 logic.normalize，未改）
  └─ application SendMessageHandler:
       校验 → 雪花 server_msg_id + send_time → producer.Enqueue
       （异步分支不碰 DB、不碰 pipeline admission）
            │
            ▼  Lua 脚本（1 次 Redis RTT，原子）
       XADD msg.persist.{hash(conversation_id)%16}
            │  · 同 (sender_id, client_msg_id) 重试：返回原 server_msg_id，不重复入队
            │  · 分片 XLEN ≥ MaxLen：返回 backlog，调用方 503
            ▼
       ACK seq=0（producer 生成的 server_msg_id / send_time）

persist consumer（每分片 1 个 goroutine）
  XREADGROUP GROUP msg-persist {pod}-{shard} COUNT 128 BLOCK 1000
    → 按 conversation_id 分组（保持 stream 顺序）
    → 每组一次 transaction：writebatch.SubmitBatch
         update conversation_threads set max_seq = max_seq + N returning max_seq
         insert into messages ... values (...),(...)   -- 多行 + 幂等键
    → 提交成功：现有 state lane（可见态/已读态/会话末条）+ delivery lane（BatchPushEvents，真实 seq）
    → XACK
    → 每 15s（min-idle ≥ ClaimMinIdle）XAUTOCLAIM 接管崩溃消费者的 PEL
```

关键点：

- **同会话串行**：`hash(conversation_id) % 16` 固定分片，每分片只有一个 consumer goroutine；
  同一会话的多条消息按 stream 顺序进入同一批/同一次事务，seq 顺序 = 入队顺序；
- **复用现有持久化**：consumer 调用 `SendMessageHandler.PersistBatch` →
  `repository.AppendBatch` → `writebatch.SubmitBatch`，SQL 与同步路径完全同一份
  （seq 区间分配、多行 insert、幂等键、max_seq 推进），没有复制 SQL；
- **ACK 不阻塞持久化**：producer 只依赖 Redis；DB 慢/抖动不会拉高 ACK 延迟。

### 27.3 开关与配置

```yaml
AsyncWrite:
  Mode: ""              # "" = 同步（默认）；"redis-stream" = 异步
  StreamShards: 16
  BatchSize: 128
  MaxLen: 100000
  Group: msg-persist
  ClaimMinIdleMillis: 30000
  DedupeTTLSeconds: 86400
  ReadBlockMillis: 1000
  RetryAttempts: 3
  RetryBackoffMillis: 50
  DrainTimeoutMillis: 20000
```

- env `MESSAGES_ASYNC_WRITE=redis-stream` 覆盖 yaml 的 `Mode`（yaml 保持空，回滚只改 env）；
- 三份 yaml 都已加入该段且默认空：`etc/messages.yaml`、`deploy/k8s/etc/messages.yaml`、
  `scripts/dev/etc/messages.yaml.tmpl`；
- 打开时 Redis 是硬依赖：`CacheRedis`/`REDIS_ADDR` 缺失或 group 建不出来 → 启动失败；
- `Mode` 只接受 `""` / `redis-stream`，拼错启动失败（不会静默走另一条路）；
- 容量参数 0 表示包默认值（16 / 128 / 100000 / 30s / 24h）。

### 27.4 ACK 语义（客户端契约）

| 字段 | 同步路径 | 异步路径 |
|---|---|---|
| `server_msg_id` | 落库后返回 | **producer 侧生成并立即返回**（沿用现有 RoutedFlake） |
| `client_msg_id` | 回显 | 回显 |
| `send_time` | 落库的 client send time | producer 生成时间（落库后不变） |
| `seq` | 真实 seq | **0** |
| `conversation_id` / 内容 | 落库行 | 同左 |

- `seq=0` 表示"尚未分配"，客户端不能拿它排序；真实 seq 随后的 `message_received`
  推送（含发送者多端回显）和 `PullMessages` 到达；
- **幂等重试**：同一 `(sender_id, client_msg_id)` 在 `DedupeTTLSeconds` 内重试时，
  producer 不重复入队，并返回**第一次的 server_msg_id**（不会出现"ACK 了 B、
  但库里只有 A"）；相同 key 不同内容 → `ALREADY_EXISTS`（幂等冲突），与同步路径一致；
- 映射丢失（Redis AOF 窗口/过期）后重试会拿到新的 server_msg_id 并再次入队；
  consumer 的数据库幂等键会把它解析为已存在行（不再写、不再推），此时最早那条
  ACK 的 id 才是库里的 id——客户端按 `client_msg_id` 对账即可（见 27.8）。

### 27.5 落库、seq 与幂等

- 批量：一次 `XREADGROUP` ≤ 128 条，按 conversation 分组。每组通过
  `writebatch.SubmitBatch` 一次性入队，`run` 用一次 `update ... max_seq + N` +
  一条多行 `insert` 提交；组大于 `WriteBatch.MaxBatch`（默认 32）时拆成同一 run 的
  连续事务，seq 仍连续且保序；
- 幂等：`(sender_account_id, client_msg_id)` 唯一键 + `payload_hash`。重投/重放
  （XAUTOCLAIM、XACK 丢失、进程重启）命中已存在行 → 返回原行、**不消耗 seq、
  不重复推送**；内容不同 → 幂等冲突；
- XACK 在**提交之后**，同一 pipeline 里再 `XDEL` 删除已落库条目（否则 XLEN 只增不减，
  MaxLen 背压最终会把分片永久锁死）；XACK/XDEL 失败只会导致 PEL 重投，重投被幂等键吸收；
- 失败重试：单组即时重试 `RetryAttempts` 次；仍失败则留在 PEL，由
  `XAUTOCLAIM(min-idle=ClaimMinIdle)` 再次接管。永久性错误
  （AlreadyExists / InvalidArgument / Forbidden / NotFound）以及无法解码的毒消息
  会 ACK 并计入 failed——否则一条坏消息会永远卡住分片；
- 关停顺序：`consumer.Close()`（等在途组落库）→ pipeline drain（state/delivery）→
  gateway/Redis 关闭。落库使用 `context.WithoutCancel` + 超时：关停不会中止可能
  正在提交的事务。

### 27.6 推送与发送者回显

持久化成功后，`PersistBatch` 对每条新消息调用现有 `StateProjector.Project` 与
`DeliveryPublisher.PublishMessage`：

- 事件里的 `seq` 是**真实 seq**（不是 0）；
- `VisibleUserIDs()` 原本就包含发送者（`add(m.SenderID)`），因此
  `BatchPushEvents` 的收件人集合包含发送者 → 发送端多端回显；单聊还包含对端，
  群聊使用发送时解析出的成员集；
- 幂等重放（`Deduplicated=true`）只重放 state（自愈），**不重复推送**。

`service/messages/internal/application/command/send_message_test.go` 的
`TestPersistBatchAssignsOrderedSeqsAndPushesSender` 直接断言了推送收件人
`[usr_alice, usr_bob]`（sender 在前）。

### 27.7 背压与指标

- 每个分片独立检查 `XLEN ≥ MaxLen`（默认 100000）→ producer 返回 domain
  Unavailable → gRPC Unavailable → gateway HTTP **503**；被拒绝的消息不写入 stream；
- **不做 MAXLEN 裁剪**：裁剪会静默丢掉"已 ACK 但未落库"的消息；consumer 在 XACK 后
  用 `XDEL` 删除已落库条目，所以 `XLEN` 就是真实积压（未读 + 未 ACK）；
- 指标（`pkg/observability/metrics.go`，同一 `/metrics`）：

| 指标 | 类型 | 含义 |
|---|---|---|
| `agents_im_async_write_enqueued_total` | counter | producer 接受（XADD 成功）的消息数 |
| `agents_im_async_write_persisted_total` | counter | consumer 提交到 PG 的新消息数 |
| `agents_im_async_write_deduplicated_total` | counter | 重投被幂等键吸收的消息数 |
| `agents_im_async_write_failed_total` | counter | 落库失败/毒消息/Redis enqueue 失败条数 |
| `agents_im_async_write_lag` | gauge | 16 个分片 `XINFO GROUPS lag` 之和；Redis 无法计算时退回 XLEN |
| `agents_im_async_write_pending` | gauge | 16 个分片 PEL 条数之和（卡住/重试信号） |

### 27.8 可靠性：空洞与丢消息窗口

**已接受的前提**：Redis 使用 AOF `everysec`。因此存在最多约 1 秒的"已 ACK 未落盘"
窗口；用户已接受该窗口。

| 场景 | 结果 | 补偿 |
|---|---|---|
| XADD 成功、AOF 未刷盘时 Redis 崩溃 | 消息丢失（客户端已收到 seq=0 ACK） | 客户端把 ACK 视为"受理"而非"落库"，超时/重连后按 `client_msg_id` pull 对账并重发（重发是新消息或幂等冲突） |
| XADD 后进程崩溃 | 消息在 stream 里，未落库 | 重启/其他副本 `XAUTOCLAIM`（min-idle 30s）后落库 |
| DB 提交后、XACK 前崩溃 | 消息在 PEL | 重投 → 幂等键命中，不重复写/推 |
| 毒消息 / 永久错误 | 该条被 ACK 丢弃（日志 + failed 指标） | 目前无 dead-letter（见 27.11） |
| consumer 长时间不可用 | stream 持续增长（已落库条目会被 XDEL） | 达到 MaxLen 后 produce 503，客户端重试；不会静默丢 |
| 多副本同时消费同一分片 | 同会话可能被不同 pod 并发落库 | seq 仍由行锁保证唯一/单调，但**分配顺序可能与入队顺序不同**；严格同会话串行要求单副本（当前 `deployments.yaml` replicas=1）或未做的分片亲和 |
| 打开/回滚瞬间 | stream 中残留的旧消息会在下次开启时落库 | 回滚前把 lag/pending 排空；否则这些消息的客户端 ACK 已返回、落库延后 |

**seq 空洞**：`SubmitBatch` 的 seq 区间与多行 insert 在同一事务，失败整批回滚，
不会产生空洞；幂等重放不消耗 seq。开启 `WriteBatch.SegmentSize > 0` 时才有预分配
空洞（与同步路径相同，见 §21/§23）。异步路径不会额外制造空洞。

**顺序**：同一会话在 Redis 中的入队顺序 = 单 consumer 的读取顺序 = `SubmitBatch`
的输入顺序 = seq 分配顺序。跨会话没有全局顺序（与同步路径一致）。

### 27.9 回滚

1. 把 `MESSAGES_ASYNC_WRITE` 置空（或删掉 env，或把 yaml `AsyncWrite.Mode` 改回 `""`），
   滚动重启 messages；不需要数据库迁移、不需要改 proto；
2. 回滚前建议观察 `agents_im_async_write_lag` / `pending` 归零，让已 ACK 的消息先落库；
   若直接回滚，stream 里残留的消息会停留在 Redis，直到下次开启异步写才被消费
   （不会丢，但也不会被同步路径写入）；
3. 关闭时 `consumer.Close()` 先于 pipeline drain，已在途的组会完成落库与推送。

同步路径本身不受影响：`AsyncWriter` 为 nil 时 `SendMessageHandler.Handle` 走原来的
"admission → 分配 id → Append → state → delivery"分支，测试 `TestAppWithoutAsyncProducerKeepsSyncPath`
覆盖了 typed-nil 陷阱。

### 27.10 测试与验证（本分支实际执行）

```bash
go build ./...                       # 通过
go test ./... -count=1               # 通过（integration tag 未开，PG 用例 skip）
go vet ./...                         # 通过
kubectl kustomize deploy/k8s >/dev/null   # 通过
bash scripts/verify-static.sh        # passed（layout / ddd / migration / static）
go test -race ./service/messages/internal/asyncwrite/ \
  ./service/messages/internal/writebatch/ ./service/messages/internal/application/... \
  ./service/messages/internal/logic/ ./service/messages/internal/pipeline/ -count=1   # 通过

# 真实依赖集成（本机 Redis 6379/DB15、Postgres 55432）：
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
  go test -tags integration ./service/messages/internal/writebatch/ \
  -run TestPostgresSubmitBatchCommitsGroupInOrder -count=1          # PASS（1 条 6 行 insert）
ASYNC_WRITE_TEST_REDIS_ADDR=127.0.0.1:6379 ASYNC_WRITE_TEST_REDIS_DB=15 \
  go test -tags integration ./service/messages/internal/asyncwrite/ \
  -run TestRealRedisProducerConsumerDrains -count=1                  # PASS
```

新增用例：

- `asyncwrite`（miniredis 起真实 go-redis 客户端，覆盖 XADD/XREADGROUP/XACK/
  XAUTOCLAIM/XPENDING/XINFO GROUPS）：
  - `TestProducerEnqueueIsShardedAndIdempotent`：分片路由、重试返回原 id、不重复入队、
    entry 字段与 payload 可解码；
  - `TestProducerRejectsWhenShardIsFull`：XLEN 达阈值 → domain Unavailable（503），
    不追加；
  - `TestConsumerPersistsContiguousSeqAndAcks`：同会话 3 条 → seq 1/2/3、单组一次
    PersistBatch、XACK 后 pending=0、推送收件人含 sender；
  - `TestConsumerPerConversationOrdering`：同分片交错 A/B 两条会话，各自 seq 保序；
  - `TestConsumerReclaimsPendingWithoutDuplicates`：消费者崩溃后的 PEL 被
    XAUTOCLAIM 接管，二次 sweep 不产生重复行/重复推送；
  - `TestConsumerRedeliveryIsIdempotent`：同一批 entries 重放 → 不新增行、不重复推送、
    seq 不变；
  - `TestConsumerRetriesThenLeavesEntriesPending`：落库失败留在 PEL，随后 reclaim 成功；
  - `TestConsumerAcksPermanentPersistenceFailure` / `TestConsumerAcksPoisonEntryWithoutBlockingShard`：
    永久错误与毒消息被 ACK，不阻塞分片；
  - `TestConsumerStartDrainsAndStops`：真实 run loop + Close 幂等；
  - `-tags integration` 的 `TestRealRedisProducerConsumerDrains`：真实 Redis 全链路；
  - `TestWireRoundTrip` / `TestParseModeAndShardRouting` / `TestNewProducerAndConsumerValidateConfig`。
- `writebatch`：`TestSubmitBatchCommitsGroupInOrder`（一次事务、保序）、
  `TestSubmitBatchIdempotentReplay`、`TestSubmitBatchRejectsMixedConversations`、
  `TestSubmitBatchEmptyIsNoOp`；`-tags integration` 增加
  `TestPostgresSubmitBatchCommitsGroupInOrder`（真实 PG：1 条多行 insert + 重放不写）。
- `command`：`TestAsyncSendAcksWithoutPersisting`（seq=0 / id / send_time，不落库）、
  `TestAsyncSendRejectsBackpressureAndDedupe`（503 透传、重试复用原 id）、
  `TestPersistBatchAssignsOrderedSeqsAndPushesSender`、`TestPersistBatchRejectsCrossConversationBatches`。
- `svc`：`TestResolveAsyncWriteConfig`（env/yaml 开关与参数映射）、
  `TestAppWithoutAsyncProducerKeepsSyncPath`（typed-nil 安全）。

说明：miniredis 不实现真实 Redis 7 的 `XINFO GROUPS lag`（返回 entries 总数），
因此 lag 断言不在单测里；生产使用真实 Redis 时 lag 为真实未投递数，无法计算时
自动退回 XLEN。`-tags integration` 的 `TestRealRedisProducerConsumerDrains` 在真实
Redis 上跑通了 producer → consumer → 落库 → XACK+XDEL → Close 全链路；
`TestPostgresSubmitBatchCommitsGroupInOrder` 在真实 Postgres 上验证了一条 6 行多行
insert 与重放不写。

### 27.11 未做项

- **多副本分片亲和**：当前每个副本都消费全部分片；replicas ≥ 2 时同会话可能被
  不同 pod 并发处理。严格同会话串行需要按副本数分配分片/重平衡（未做）；
- **dead-letter stream**：永久失败/毒消息目前 ACK + 日志 + 指标，没有可回放的重试队列；
- **生产级 Redis 拓扑**：未验证 cluster/sentinel、未压测 AOF 重写对 XADD 延迟的影响
  （压测由 lead 负责）；
- **producer 侧完整 payload 去重**：Redis 只存 `server_msg_id|payload_hash` 映射，
  不存消息体；映射丢失后的重试依赖 DB 幂等键兜底；
- **客户端适配**：seq=0 的乐观消息、按 client_msg_id 对账、推送到达前不可排序等
  由另一个任务适配（本次只保证服务端返回契约）；
- 每分片独立 lag/pending 指标、consumer group 的 consumer 级监控。

### 27.12 改动文件

- 新增：`service/messages/internal/asyncwrite/{config,wire,producer,consumer}.go`、
  `asyncwrite_test.go`、`service/messages/internal/svc/servicecontext_asyncwrite_test.go`；
- 应用层：`application/command/send_message.go`（prepare/persist 拆分 + 异步分支）、
  `application/port/ports.go`（`AsyncWriter`）；
- 持久化：`domain/repository/repository.go`、`infrastructure/persistence/postgres/message_repository.go`、
  `writebatch/batch.go`（`SubmitBatch`；组批不等待增长窗口）；
- 装配/配置：`svc/servicecontext.go`、`svc/application.go`、`config/config.go`、
  三份 `messages.yaml`、`go.mod`（miniredis 测试依赖）；
- 指标：`pkg/observability/metrics.go`。

## 28. Web 客户端异步写状态机（issue #704，seq-less ACK + 推送回填）

分支 `refactor/claude/issue-704-async-client`（从 `a3308488` 创建，只改 `web/`；
编号按 lead 的切片约定，§27 留给服务端异步写）。
服务端异步写上线后，发送 ACK 可能不再带权威 seq：`seq=0` 或直接缺失，真实 seq
由 WS `message_received` 推送（发送者也会收到自己的消息）或之后的 `pull_messages`
回填。客户端因此需要一条显式的本地消息状态机，同时**保持同步模式（ACK 带真实
seq）行为不变**，便于服务端开关随时切回。

### 28.1 本地消息模型

```ts
type MessageStatus = 'sending' | 'accepted' | 'sent' | 'failed';

type ChatMessage = {
  clientMsgId?: string;   // 本地占位/重试的稳定身份
  serverMsgId?: string;   // ACK/推送/拉取带回的服务端身份
  seq?: number;           // 只有 >0 才是权威 seq；0/缺失归一为 undefined
  status: MessageStatus;
  // ...
};
```

| 状态 | 含义 | seq | 是否参与已读/排序水位 |
|---|---|---|---|
| `sending` | 已插入本地占位，HTTP 发送未返回 | 无 | 否 |
| `accepted` | 服务端已受理（ACK 到达），但还没有权威 seq | 无 | 否 |
| `sent` | 已拿到权威 seq（同步 ACK / WS 推送 / pull） | >0 | 是 |
| `failed` | 发送失败；保留 `clientMsgId`，可用同一 id 重试 | 无 | 否 |

### 28.2 状态机

```
发送        → sending        appendMessage(createPendingMessage)
ACK(seq>0)  → sent           confirmSentMessage(acknowledgedChatMessage)
ACK(seq=0/缺失) → accepted   confirmSentMessage：写 serverMsgId，不写 seq
推送         → sent          upsertLiveServerMessage：按 clientMsgId/serverMsgId
                             命中占位 → 回填 seq + status=sent；否则按新消息插入
pull        → sent          loadConversation → mergeConversation（按身份键合并）
发送失败     → failed         updateMessage(pending → failed)
重试         → sending       复用同一 clientMsgId 再发（幂等由服务端保证）
```

关键点：

- ACK 只负责"服务端已受理"。`seq=0`/缺失**不写入**本地 seq，也不推进
  `maxSeq`/已读水位；占位保持 `accepted` 并排在末尾，等待推送或之后的 pull。
- 推送/拉取到达时，`messageIdentityKeys` 同时用 `server:<id>` / `client:<id>` /
  `local:<id>` 做别名合并，任一身份命中都会收敛成一条。
- 推送可能**先于** HTTP ACK 到达（同一发送者 fanout）。`chooseCanonicalMessage`
  把权威 seq 当成单向水位：已 `sent` 的消息不会被迟到的 `accepted` ACK 降级，
  也不会丢掉 seq / 让 `maxSeq` 回退。

### 28.3 两种服务端兼容

| 服务端模式 | 发送 ACK | 本地落点 | 行为 |
|---|---|---|---|
| 同步（现状） | `seq > 0` | `sent` | 与改造前逐字节一致：占位被 ACK 消息替换、按 seq 排序、单勾/已读逻辑不变 |
| 异步（新） | `seq = 0` 或缺失 | `accepted` | 占位留在末尾，气泡显示单勾"已发送"；真实 seq 由推送/pull 回填后变 `sent` |

`serverMessageToChatMessage` 是所有入口（ACK/推送/pull）共用的归一化点：

- `seq` 只在 `> 0` 时保留，`0`/缺失变成 `undefined`（`authoritativeSeq` 因此不会
  把它当权威序号）；
- `id` 优先 `serverMsgId`，其次 `clientMsgId`（异步 ACK 可能暂时没有 server id），
  最后才用 `conversationId:sendTime` 兜底，避免空 id 破坏 React key/合并；
- `serverMsgId`/`clientMsgId` 的空串归一成 `undefined`。

### 28.4 去重与合并

- `canonicalMessageEntries` / `upsertCanonicalMessage` 以身份键去重：同一
  `clientMsgId` 或同一 `serverMsgId` 只保留一条；重复推送、推送与 pull 重叠都不会
  重复渲染。
- `chooseCanonicalMessage` 的优先级：有权威 seq > 无 seq；`sent` > `accepted` >
  `sending`；`failed` 只在没有服务端记录时保留。
- `upsertLiveServerMessage` 对发送者自己的推送：`direction=outgoing`，不增加未读；
  对方消息仍按原逻辑 +1。
- `confirmSentMessage` 改为走 `upsertCanonicalMessage`（原先是按 `id` 的 map），
  这样 ACK 晚到、推送已把占位替换成 server id 时也能正确收敛到同一条。

### 28.5 排序与补洞

- `orderedChatMessages`：有 seq 按 seq 升序；无 seq 的本地占位（`sending`/
  `accepted`）统一排末尾、彼此按插入顺序，不阻塞之后到达的 seq 消息。
- **pull 逻辑保持不变**：仍然只在会话加载时 `pullMessages(fromSeq=1, limit=50,
  order=asc)`，没有新增轮询/重连拉取。seq 空洞沿用现状——用"已拿到的最大 seq"
  做游标、下次加载时按 seq 合并；不假设 seq 连续，也不按条数推断 max_seq。
- 接受"空洞"是真实缺失 seq：异步 ACK 期间本地没有 seq 的消息只按占位排序，
  不会被误认为历史中间消息。

### 28.6 UI 状态

`ChatWindow.renderOutgoingMessageStatus`：

- `sending` → 文案"发送中"；
- `accepted` → 单勾，`aria-label="已发送"`（服务端已受理，seq 待回填）；
- `sent` + 权威 seq → `aria-label="发送成功"`；`seq <= hasReadSeq` 时双勾"对方已读"；
- `failed` → 文案"发送失败"。

`accepted` 仍允许继续发送下一条（`conversationHasInFlightSend` 只挡 `sending`），
因此异步写不会像旧实现那样"等 seq 才解锁输入"。

### 28.7 测试

新增/更新：

- `web/src/features/messages/utils/asyncSend.test.ts`（9 个用例）：
  seq=0/缺失 ACK → `accepted` 且无 seq；同步 ACK → `sent` 不变；ACK 后推送回填
  seq/status 且只有一条；推送先于 ACK 不降级；仅 serverMsgId 命中也能去重；
  推送 + pull 合并只有一条；无 seq 占位排末尾；失败保留 clientMsgId 且推送可恢复。
- `web/src/features/messages/MessagesPage.test.tsx`：
  更新原 seq=0 用例为"ACK 后 accepted（单勾已发送）→ 推送后 sent（发送成功）、
  按 seq 排序、只有一条气泡"；新增"推送先于 ACK 时不降级"的集成用例。

执行结果（本地，2026-12-01）：

```bash
$ npm --prefix web run build
✓ built in 284ms

$ npm --prefix web run test:run
Test Files  22 passed (22)
     Tests  179 passed (179)

$ npm --prefix web run lint
# eslint . --max-warnings=0，无输出（通过）
```

### 28.8 回滚

**无需客户端回滚**：改造向后兼容。

- 服务端切回同步写（ACK 带真实 seq）→ ACK 落点仍是 `sent`，与改造前行为一致；
- 客户端不做增量 pull、不改 proto/后端，`accepted` 只是新增的中间态；
- 如需彻底回退本次前端改动：`git revert <commit>` 即可，无 schema/配置/迁移依赖
  （本次不涉及 `VITE_WS_BINARY` 等既有开关）。

### 28.9 未做项 / 边界

- **没有新增增量/重连 pull 触发**：按"现有 pull 逻辑保持不变"，只在会话加载时
  拉取；WS 断线期间漏掉的推送要等下一次加载/刷新才补。若后续要"重连即补洞"，
  应复用 `pullMessages` 以 `maxReadableSeq+1` 为游标，属于独立改动。
- `accepted` 消息若推送丢失且用户不重新加载会话，会一直停留在"已发送"；不会
  重复渲染或误判已读，但也不会自动变成 `sent`。
- 未改后端/proto，也未做 SSH/部署/压测（由 lead 负责）。

## 29. 异步写实测（Redis Stream，seq-less ACK）

镜像：`messages:async2-msgopt`、`web:async-msgopt`；开关 `MESSAGES_ASYNC_WRITE=redis-stream`（已开启）。

| 指标 | 同步写 | 异步写 | 变化 |
|---|---|---|---|
| ACK P50（顺序 200 条） | 4.27 ms | **3.0 ms** | -30% |
| ACK P95 / P99（顺序） | 15.8 / 33.5 ms | 13.4 / 19.1 ms | -15% / -43% |
| 30s/10 并发吞吐 | ~382–400 msg/s | **483.4 msg/s** | **+21~26%** |
| P50（并发） | 21–22 ms | **15.5 ms** | -27% |
| ACK seq=0 | 0 | **200/200** | 符合设计 |
| 后台落库 | 同步 | 200 条全部落库，等待 0.32s | — |
| stream 残留 | — | **0** | 消费干净 |
| seq 一致性 | 连续 | **14509 行 = 14509 distinct seq** | 无空洞/重复 |

实现要点：

- Redis Stream 16 分片（按 conversation 哈希），每分片一个 consumer，批量 ≤128；
- ACK 返回 `{server_msg_id, client_msg_id, send_time, seq:0}`；
- 真实 seq 由 consumer 在 PG 事务里分配，随后走 state/delivery lane 推送（含发送者，多端回显）；
- 幂等：`(sender_id, client_msg_id)` + Redis dedupe（重试返回首次 server_msg_id）；
- 修复：Redis 连接池默认 10×GOMAXPROCS，容器 CPU limit 下 GOMAXPROCS=1 导致 16 个 BLOCK 消费者占满池、producer EVAL 超时；显式 `PoolSize=128` 解决。

回滚：`kubectl set env deploy/messages MESSAGES_ASYNC_WRITE=` 并重启；客户端兼容两种模式，无需回滚 web。

镜像归档：`/opt/agents-im/images/messages-async2-msgopt.tar`。

## 30. 收件人状态行懒写（lazy state，issue #704）

分支 `refactor/claude/issue-704-state-lazy`（从 `68fc9967` 创建）。本分支只改
`service/messages` 的代码/测试与本文件；**未 SSH/部署/压测**，集群 A/B 由 lead 执行。

### 30.1 写放大与目标

生产实测（lead）：每条消息平均写 **1 行 `messages` + 3.6 行 `user_conversation_states`
更新 + 0.35 行 `conversation_threads`**，写放大约 **5×**；群聊更差——N 个成员就是
每条消息 N 行状态更新。

根因是 §18.1 的 round2 形状：每个可见成员每批一条
`insert ... on conflict do update`。行已存在时 `DO UPDATE` 仍然写一个**新元组**
（`updated_at = now()`），所以收件人即使没读、没变，也每条消息被重写一次。

本轮目标：**发消息不再更新所有收件人的状态行**，只做两件事：

1. 首次插入（`ON CONFLICT DO NOTHING`）；
2. 发送者已读推进（一条 `UPDATE`）。

未读数仍从同样的列、同样的公式计算。

### 30.2 新写入规则

`stateapply.ApplyBatch` 在一个事务里按顺序执行：

1. `UserConversationStatesModel.InsertStates`：一条**多行**
   `insert into user_conversation_states (account_id, conversation_id, last_read_seq,
   visible_start_seq) values (...), (...), ... on conflict (account_id, conversation_id)
   do nothing`。值固定为 `(account, conversation, 0, visible_start_seed)`：
   - `last_read_seq` 插入恒为 0（发送者随后由第 2 步推进）；
   - 已存在的行**不更新**——没有新元组、没有新 WAL、没有 `updated_at` churn。
   - 每条语句最多 5000 行（3 个绑定参数/行 ≈ 15000，远低于 Postgres 65535 上限），
     超出的批在同一事务里拆成多条语句；仍从 O(rows) 条语句降到 O(rows/5000)。
2. `AdvanceReadSeq`：每个 `(conversation, sender)` 一条
   `update ... set last_read_seq = greatest(last_read_seq, $seq), updated_at = now()
   where account_id = $sender and conversation_id = $conv`。
   `greatest` 保证重放/乱序不回退；保留 `updated_at` 只是让**发送者自己**的会话列表
   最近活跃时间继续前进（收件人的不再重写）。
3. 批内合并（保留 round2 的 coalesce）：同一 `(conversation, user)` 只保留一行；
   `visible_start_seq` 取该用户在本批**首次出现**事件的种子（群聊 `seq-1`、单聊 0），
   发送者已读取批内该用户作为发送者的**最大 seq**。
4. 仍是每条事件一次 `UpdateAfterMessage`（`max_seq = seq` 守卫），与状态行同事务提交。

**为什么 `visible_start_seq` 不用「批内最大 seq」**：设计草稿里写过「新行设为当前批次
最大 seq」，但那样会把**同一批内更早的消息**划出可见边界。例：群聊批内 seq 3/4/5，
新成员若从 3 开始可见，`visible_start = 2` 才是「从哪条开始可见」；取 5 会让 unread
从 3 条变 1 条，属于未读语义回退（§18.1 已明确记录过这个回归）。因此这里取
「该用户首次出现事件之前的最大 seq」（群聊 `seq-1`、单聊 0），与线上现有语义一致：
**新成员不计入历史未读，但本批消息仍在其可见窗口内**。

### 30.3 未读语义（读路径不变）

- 公式仍是 `unread = max_seq - greatest(last_read_seq, visible_start_seq)`，下限 0；
  `QuerySeqState` / `LockReadState` / `AdvanceLastReadSeq` / `UserScopedBounds` 一字未改。
- **老成员**：`last_read_seq` 是已读水位，未读从它起算。
- **新成员**：首次被某条消息纳入 `VisibleUserIDs` 时建行，`visible_start_seq` =
  该消息 `seq-1`（群聊）；因此只把「加他进群的那条」算未读，不继承历史。
- **发送者**：同一事务里 `last_read_seq` 推进到本条 seq，未读为 0。
- 会话列表查询未改：首次消息仍会为所有参与者建行；只是后续消息不再重写这些行。

### 30.4 markRead 对缺失行

读路径没有新增分支，沿用现有行为：

- 单聊：`RepairDirect` 先按 `conversation_threads` 补建 `(last_read_seq=0,
  visible_start_seq=0)` 行，再 `FOR UPDATE` 读 + `AdvanceLastReadSeq`，未读归零；
- 群聊：状态行由发送路径保证存在；若因历史数据缺失，`markRead` 仍按原逻辑返回
  `NotFound`（与改动前一致，不在本轮扩大范围）。

集成测试 `TestMarkReadCreatesMissingStateRow` 覆盖「单聊缺失行 → markRead 建行并归零」。

### 30.5 迁移

**无**。复用现有列（`last_read_seq` / `visible_start_seq`），无 DDL、无回填、无新迁移。
已有行（包括历史 `visible_start_seq`）保持原值；新代码只跳过对它们的写入。

### 30.6 回滚

- 代码级回滚：revert 本分支 commit 即可。没有 schema/数据迁移需要撤销。
- 新旧代码**读写同一张表、同一组列**：新路径写入的行就是普通状态行
  （`last_read_seq` 为已读水位、`visible_start_seq` 为可见边界），旧代码可正常读取；
  旧代码回滚后会恢复「每条消息重写收件人行」的行为，但不会产生错误数据。
- 镜像级回滚：按 §11 回退 `messages` 镜像 tag；无需回滚 web / 其它服务。

### 30.7 验证与实测

单测（全绿）：

```bash
go test ./service/msg/... -count=1
go test -race ./service/msg/... -count=1
```

新增/加强的单测：

- `stateapply`：一次发送 = 1 条 `InsertStates`（每个参与者一行）+ 1 条发送者
  `AdvanceReadSeq`；**第二次发送不新增/不更新任何收件人行**（fake 计数
  `insertedRows` / `updatesByUser`）；批内同一用户合并、首发 `visible_start`、
  乱序不回退、重放幂等、单事务。
- `model`：多行 INSERT 占位符、`last_read_seq=0`、`ON CONFLICT DO NOTHING`
  （不含 `DO UPDATE`）、`greatest` 已读推进 SQL、5000 行分块边界。
- `logic`：发送路径的 fake 改为 `InsertStates` + `AdvanceReadSeq`，原有
  「两个参与者只写一次可见位 / 发送者推进到 seq」断言保留。

集成测试（本地 `postgres:16`，非集群）：

```bash
DATABASE_URL='postgres://agents_im:agents_im@127.0.0.1:55432/agents_im?sslmode=disable' \
  go test -tags integration ./service/msg/... -count=1
```

`TestApplyBatchLazyStatePostgres`（`stateapply`）断言：

| 断言 | 结果 |
|---|---|
| 首次发送建行 | 每个参与者 1 行，群聊 `visible_start=seq-1`、单聊 0 |
| 第二次发送收件人行 | **xmin 不变**（无新元组）、audit 触发器无收件人更新 |
| 第二次发送 `pg_stat` 增量 | `n_tup_ins = 0`、`n_tup_upd = 1`（仅发送者） |
| 发送者已读 | 第二次发送后 `last_read_seq = 2` |
| 未读 | 老成员 = 2；新成员（seq 3 加入，`visible_start=2`）= 1；发送者 0 |
| 重放同一事件 | 不新增行、新成员行 `xmin` 不变 |
| 一个批内 3 条事件 | 每个用户 1 行、发送者只 UPDATE 1 次 |
| 5001 行分块 | 一次 `InsertStates` 全部写入（2 条语句） |

`TestInsertStatesPostgres`（`model`）另外验证 SQL 形状：冲突行 `DO NOTHING` 后
`xmin` 不变、`AdvanceReadSeq` 单调且不创建缺失行、分块边界。

`TestMarkReadCreatesMissingStateRow`（`logic`）验证缺失行 markRead 建行并归零。

**写量对比（本地实测，100 人收件群的第 2 条消息）**：

| 形状 | `n_tup_ins` | `n_tup_upd` |
|---|---|---|
| 新（lazy）：多行 INSERT DO NOTHING + 发送者 UPDATE | 0 | **1** |
| 旧（round2）：每个收件人一条 `ON CONFLICT DO UPDATE` | 0 | **100** |

（同一脚本、同一张表；`pg_stat_force_next_flush()` 后读 `pg_stat_user_tables`。
集成测试里 3 人群的第 2 条消息同样断言 `ins=0 / upd=1`。）

**注意**：`service/messages/internal/infrastructure/persistence/postgres/` 的既有集成
测试 helper 原来给第 1、2 条消息用了同一个 `message_id`（主键冲突），在基线上也会
失败；本分支顺手改为第二条用 `uniq+1`，未改动被测逻辑。

### 30.8 预期收益与风险

- 每条消息的 `user_conversation_states` 元组写入：从「N 个收件人各 1 行」
  降为「0 行（行已存在）+ 1 行发送者」；WAL、autovacuum、PG CPU 随群规模从
  O(N)/消息降到 O(1)/消息。按生产 3.6 行/消息的均值，稳态约 **1 行/消息**，
  写放大从 ~5× 降到 ~2.35×（messages + threads + 1 状态行）。
- 风险/未做：
  - 收件人的 `updated_at` 不再前进，`ListConversationIDs`（按 `updated_at desc`）
    对「不带 conversation_ids 的全量列表」排序会停在首次建行时间；客户端带显式 id
    的同步路径不受影响，发送者自己的行仍会前进。若需要全量列表也按最新活跃排序，
    后续可改成按 `conversation_threads.last_message_at` 排序（本轮不改读路径）。
  - 多行 INSERT 仍会为批内每个成员带一行参与冲突判断（CPU ≈ 成员数×批大小），
    但没有行版本产生；进一步优化需要「成员集合 diff / 只插入新成员」，留待下一轮。
  - 真实集群 A/B（吞吐、PG CPU、WAL 量）由 lead 执行；本节数字是本机实测与设计预期。

## 31. P0–P3 写放大优化实测

镜像 `messages:p0-msgopt`（懒状态 + BatchSize 512），PG：`wal_compression=zstd`、`fillfactor=100`、`checkpoint_completion_target=0.9`。

### 写入量（10s 压测，6,006 条）

| 指标 | 优化前 | 优化后 |
|---|---|---|
| `user_conversation_states` 更新 | ~3.6 次/消息 | **0.26 次/消息（-93%）** |
| WAL 生成 | — | 4.93 MB / 6,006 条 ≈ **820 B/条** |
| 收件人 `updated_at` | 每条消息推进 | 不再推进（列表改按 `conversation_threads.last_message_at` 排序） |

### 吞吐

| 场景 | 优化前 | 优化后 |
|---|---|---|
| 30s / 10 并发 | 483.4 msg/s | 478.6 msg/s（噪声内） |
| 10s / 10 并发（无削峰） | — | **599.8 msg/s，0 错误，P50 15.5ms** |

### 结论

- 写放大从 ~5 行/消息降到 ~1.3 行/消息，状态表更新降 93%，WAL 约 820B/条；
- **吞吐没有明显提升**：PG 已不是瓶颈，瓶颈转到 CPU（gateway 序列化/推送、messages 消费与编码）；
- 下一步优化应针对 CPU（pprof），而不是继续压 DB。

回滚：`git revert` 对应 commit；无迁移。

## 32. email-only 迁移上线记录

- 迁移 `030_drop_account_identifier.sql`：email 唯一索引确认、300 个账号回填（无邮箱用 `<identifier>@test.local`）、`identifier` 降为可空并删除唯一约束；
- 契约 `agents_im_protocol v0.6.0`：Login/TestAccount/AdminUser 改 email，新增 GetUserByEmail/ExistsByEmail，旧 identifier RPC deprecated；
- 已部署：identity-rpc、admin、gateway、web（`email-msgopt`）；
- 冒烟：`admin@test.local` 登录 200，旧 `identifier=amin` 登录 400，建群/发消息 200（异步写 ACK seq=0）；
- 事故与修复：gateway 启动时因 **routes ConfigMap 仍是旧版**（含已删除的 `user.get_user_by_identifier`）进入 CrashLoop；用仓库 `deploy/k8s/routes.yaml` 重建 `agents-im-routes` 并重启后恢复；
- 回滚：回退镜像 + `identifier` 恢复 not null/唯一索引；协议回 v0.5.0。

## 33. 头像上传 "Failed to fetch" 修复

现象：浏览器上传头像时报 `头像上传失败：Failed to fetch`。

定位：

- `POST /media/uploads` 正常返回 presigned PUT（resource 日志可见 1.7ms 成功）；
- 浏览器随后直传 COS，失败在 **CORS preflight**；
- 媒体桶 `agents-im-oss-prod-1258497695` **没有 CORS 配置**（`NoSuchCORSConfiguration`），此前只给静态站桶配过；
- presigned PUT 把 `Content-Type` 和 `x-amz-checksum-sha256` 签进 SigV4，浏览器必须带这两个头，预检直接被拒。

修复：给媒体桶配置 CORS：

```
AllowedOrigin: https://agtim.io, https://agtim.io, https://agtim.io, http://localhost:5173, http://127.0.0.1:5173
AllowedMethod: PUT, GET, HEAD, POST
AllowedHeader: *
ExposeHeader: ETag, x-cos-request-id
MaxAgeSeconds: 600
```

验证（服务端 curl）：

- OPTIONS 预检返回 `Access-Control-Allow-Origin: https://agtim.io`、`Allow-Methods: PUT,...`；
- 带 `x-amz-checksum-sha256` 的 PUT → 200；
- `POST /media/uploads/{id}/complete` → 200。

注意：换域名时要同步更新 CORS 的 AllowedOrigin。

## 34. public_id 上线记录

- 迁移 `031_public_ids.sql`：accounts 304、groups 316、messages 335,310、media_objects 8 行全部回填 `public_id`；
- 服务重建并滚动：identity/social/msg/resource/admin/gateway（`publicid` tag），协议 `v0.7.0`；
- 配置：ConfigMap `agents-im-etc`、`agents-im-routes` 重建，`ingress-agtim` 去重后重新 apply；
- 冒烟：
  - `/me` → `user_id=hum_...`；
  - 建群 → `group_id=grp_...`；
  - 发消息 → `serverMsgId=msg_...`，`senderId=hum_...`；
  - 拉取消息 → `serverMsgId=msg_...`，seq 正常；
  - 旧数字 ID 入站仍兼容（按 email 查询的 `/users/:id` 除外，这是去 identifier 后的既有行为）。
- 已知小偏差：发送响应里的 `conversationId` 仍是内部 `group:<internal>`，而文档规划为对外 public 组件；前端 `group:${publicGroupId}` 入站可用，但出站不一致，列为 Phase 2 修正项。

补充（同上，已修复）：`domainMessageToPB` 现在使用 `ConversationPublicID`，发送与拉取响应统一返回 `group:grp_...` / `single:hum_...:hum_...`；入站两种写法继续兼容。`messages:convpub` 已部署并冒烟通过。

## 35. gateway 拆分上线（api-gateway / msg-gateway）

- 服务：`api-gateway:8080`（REST BFF）+ `msg-gateway:8084/9101`（WS、presence、push gRPC）；旧 `gateway` 已删除；
- 配置：`agents-im-etc` 重建（新增 api-gateway/msg-gateway 配置），`routes.yaml` 只挂 api-gateway；
- messages push target 改为 `msg-gateway-headless:9101`，重启后 gRPC 连接 ESTABLISHED；
- ingress：`/ws` → msg-gateway，其余 → api-gateway；Cloudflare Tunnel 指向本机 Traefik 不变；
- 冒烟：登录 200、`/ws` 101、发消息 200、WS 收到二进制 push（`msg_...`）；
- 部署顺序：先缩容旧 gateway 释放 hostNetwork 8080/8084/9101，再起新 Deployment，最后删旧资源；
- 注意：`deploy/k8s/deployments.yaml` 的镜像 tag 是 `__IMAGE_TAG_REQUIRED__` 占位符，直接 `kubectl apply` 会把所有服务打成无效镜像；本次改为只 apply 两个新 Deployment 并替换 tag。

## 36. admin 对齐上线

- 删除 Task Reports 全链路、Observability 死链接、测试账号 identifier 入参；
- 保留 Dashboard / Conversation Inspector / Users / Feedback；
- 用户搜索 `query=` 支持 email 与 `hum_`；列表/详情/好友展示 public id；
- 会话/消息展示 `group:grp_...`、`msg_...`；
- 新增 `admin.agtim.xyz` Ingress（复用 agtim 路由）并把该 host 加进 cloudflared ingress，修掉 404；
- ingress 补 `/admin/conversations`，会话详情不再 404；
- 冒烟：admin 页面 200、新 JS、搜索 email、dashboard、会话消息均正常。

## 37. Agent 身份 P0 上线

- 迁移 `032_agent_identity.sql`：expression unique `(account kind, email_normalized)`，保留 `account_type` 0/1/2/3 语义；新增 `agent_profiles` / `agent_credentials`；
- 重建 identity-rpc、api-gateway、web；
- 冒烟：
  - 人类 `admin@test.local` 登录 200；
  - Agent 注册 `agentp0@example.com` → `agt_...` + 一次性 `client_secret`；
  - 未验证登录 401；验证后登录 200，JWT `typ=agent`；
- 路由修复：ingress 增加 `/agent/auth`、`/agent/credentials`（不能占用 `/agent`，否则 SPA 页面被 API 抢走）；web 增加 SPA fallback `try_files ... /index.html`，`/agent` 深链 200。

## 38. MCP P1 + 组织上线

- OAuth 2.1 AS（oauth:8089）：`/.well-known/oauth-authorization-server`、`/oauth/token`（client_credentials/PKCE/refresh）、`/oauth/revoke`；
- MCP gateway（mcp-gateway:8090）：go-sdk v1.9.0、`Stateless: true`、仅 2026-07-28；8 个 tools；
- 迁移 034（oauth_* + mcp_tool_calls，无 mcp_sessions）；
- 组织（迁移 033）：organizations / organization_members / groups.org_id，默认上限 200，人类+Agent 同权；
- ingress（issue #719 起）：`agtim.io/mcp` 与 `agtim.io/api/mail/v1` → mcp-gateway，`agtim.io/.well-known/oauth-protected-resource` → mcp-gateway，`agtim.io/.well-known/oauth-authorization-server` 与 `/oauth` → oauth，`/organizations` → api-gateway；旧 `mcp.agtim.xyz` 已退役；
- Cloudflare：mcp host 加 tunnel 规则；HTTP-01 期间临时把 tunnel origin 切到 80，证书签发后切回 443；
- 冒烟：OAuth client_credentials 换 token、server/discover、tools/list、tools/call（list_groups/list_contacts 返回 structuredContent）；组织创建/详情/列表正常。

## 39. Google 登录 + 人类授权 MCP + 旧版 MCP 兼容

- Google 登录上线：`/auth/google/start|callback|exchange`，Google OAuth 客户端已配置并发布到 Production；`w344686925@gmail.com` 登录成功，落库为 human `hum_...`，`account_identities(provider=google)` 已绑定；
- 大陆出口无法直连 accounts.google.com，新增 Cloudflare Worker 代理（`cimd.agtim.xyz/fetch`，支持 GET/POST），oauth 通过 `GOOGLE_FETCH_PROXY` 走代理完成 discovery/token/JWKS；
- MCP 授权改为人类授权：`/oauth/authorize` 校验 `agents_im_session` Cookie，无 Cookie 302 `/login?return_to=`；授权页无密码，首次授权自动创建同邮箱 `agt_`；
- 实测：admin@test.local 授权后自动创建 `agt_4a15hPRR9ozpslUXVJ7N6E`，code/token `account_id=agt_...`、`act_account_id=hum_...`；
- MCP 协议兼容：`SupportedProtocolVersions = 2026-07-28 / 2025-11-25 / 2025-06-18`，Codex 0.162 默认 legacy `initialize` 可用，无需环境变量；
- Codex E2E：`codex mcp login agents-im --oauth-client-registration dcr` → 人类 cookie 授权 → `list_groups` 返回 `{"groups":[]}`；
- CIMD 默认不对外声明（`OAUTH_CIMD_ENABLED` 未设置）；Worker 对 chatgpt.com 返回 403，Codex 使用 DCR。

## 40. Redis seq 分配器（issue #704 方案 B）

- 新增可配置 `SeqAllocator`（默认 `postgres`，行为不变）：`redis` 时每批一次
  `INCRBY agents_im:seq:{conversation_id} N`，批量仍走 `writebatch` 3ms/32。
- seq 不重号（INCRBY 原子，多实例安全）；失败/回滚不回滚 Redis → 允许空洞；
  `max_seq` 仍由同事务 `AdvanceMaxSeq` 推进到已写水位，读路径不漏消息。
- 幂等重放不消耗新 seq；默认 fail-closed，可选 `fallback_postgres`（回退前必须把
  Redis 计数器抬到 PG 水位，`SyncAtLeast`，否则拒绝回退）。
- 指标 `agents_im_seq_allocator_{redis,fallback,errors,wasted_seqs}_total`；
  messages probe 新增只读 `/metrics`（集群内）。
- **未消除行锁**：`AdvanceMaxSeq` 仍锁 `conversation_threads` 行；本机 c50/c200
  压测未观察到可重复提升（详见 `docs/qa/msg-seq-allocator-redis.md` §8）。
