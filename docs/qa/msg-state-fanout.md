# messages 群消息扇出状态写优化 + 指标（issue #704 state-fanout）

> 状态：已实现。只改代码/测试/配置/文档，未部署、未 push。
> 相关代码：`service/messages/internal/stateapply`、`service/messages/internal/model`、
> `service/messages/internal/pipeline`、`service/messages/internal/svc`、`pkg/observability`。
> 相关配置：`etc/messages.yaml`、`deploy/k8s/etc/messages.yaml`、`deploy/chaos/app/etc/messages.yaml`。

## 1. 问题

一条群消息要为每个可见成员写一行 `user_conversation_states`（200 人群 = 200 行），
另外还要推进一次 `conversation_threads` 的末条消息投影。stateapply 已经把状态行
合并成一条 multi-row `INSERT ... ON CONFLICT DO NOTHING`，但
`UpdateAfterMessage` 仍然是**每个 event 循环一次**：

```go
for _, event := range events {
    threads.UpdateAfterMessage(ctx, event.ConversationID, event.ServerMsgID, event.Seq, event.SendTime)
}
```

32 个 event 的批次 → 32 条只命中 1 条的 guarded UPDATE（同一会话同一行锁），
高扇出时这些空 UPDATE 占掉可观的数据库往返和事务时间。

## 2. 改动

### 2.1 `UpdateAfterMessage` 按会话合并

`stateapply.ApplyBatch` 先把 event 按 `conversation_id` 折叠成
`coalesceConversationUpdates`：每个会话只保留**最大 seq** 及其
`server_msg_id` / `send_time`，然后每个会话只执行一次
`UpdateAfterMessage`。

- 32 event / 1 会话：32 条 UPDATE → **1 条**；
- C 个会话的批次：最多 **C 条** UPDATE，与 event 数无关；
- 仍使用原 SQL 的 `where conversation_id = $1 and max_seq = $2` 守卫：
  批次里的最大 seq 恰好等于 `max_seq` 时才写投影，因此重放/乱序不会把
  `last_message_id` / `last_message_at` 回退。选取最大 seq 等价于
  `greatest(max_seq, ...)` 的“只前进”语义，但保留了更强的幂等守卫；
- 相同 seq 的重复 event（幂等发送重放）保留先出现的那条，结果确定。

### 2.2 `InsertStates` 批量 UPSERT（确认并保留）

- 仍然是 multi-row `INSERT ... ON CONFLICT DO NOTHING`，已存在的行不写新版本、
  不产生新 WAL；
- 单条 SQL 行数上限 `stateInsertChunkRows = 5000`（3 bind/row = 15000 参数，
  低于 Postgres 65535 限制）；超过上限在**同一事务**内拆成多条语句；
- 拆行逻辑抽成 `stateInsertChunks`，并有边界单测（0/1/5000/5001/12000 行）；
- (user, conversation) 去重仍由 `coalesceStateRows` 保证（首次出现决定
  `visible_start_seq`）。

### 2.3 state lane 配置

`Pipeline.State*` 之前只存在于 yaml，没有接入 `pipeline.Config`（实际一直跑包内
默认值）。本次接入并支持 env 覆盖：

| yaml | env | 默认值 |
| --- | --- | --- |
| `Pipeline.StateBuffer` | `MESSAGES_PIPELINE_STATE_BUFFER` | 8192 |
| `Pipeline.StateWorkers` | `MESSAGES_PIPELINE_STATE_WORKERS` | 4 |
| `Pipeline.StateBatchSize` | `MESSAGES_PIPELINE_STATE_BATCH_SIZE` | **64**（原 32） |
| `Pipeline.StateEnqueueTimeoutMs` | `MESSAGES_PIPELINE_STATE_ENQUEUE_TIMEOUT_MS` | 2000 |

`StateBatchSize` 从 32 提到 64：合并 UPDATE 后每批成本是「1 次提交 + 分段
INSERT + C 条 UPDATE」，把批翻倍可再减少提交次数。它是配置项，回滚到 32 不需要
改代码。队列满仍走同步 `ApplyOne` 兜底，不丢状态。

## 3. 指标

`/metrics`（messages probe，仅集群内可抓）新增：

| 指标 | 类型 | 含义 |
| --- | --- | --- |
| `agents_im_messages_state_depth` | gauge | state admission 队列当前深度 |
| `agents_im_messages_state_batch_events` | histogram | 每次 ApplyBatch 的事件数 |
| `agents_im_messages_state_batch_rows` | histogram | 去重后写入的 state 行数 |
| `agents_im_messages_state_apply_duration_seconds{result}` | histogram | ApplyBatch 尝试耗时（applied/failed） |
| `agents_im_messages_fanout_recipients` | histogram | 每条消息 `VisibleUserIDs` 数 |
| `agents_im_messages_state_update_conversations` | histogram | 每批 `conversation_threads` UPDATE 条数 |

已有 `agents_im_messages_state_apply_total{result}` 保留。每次 ApplyBatch 记录
events / rows / UPDATE 数 / duration / result。

## 4. 测试

```bash
go test ./service/msg/... -count=1
go build ./...

# 状态写集成测试（本地 Postgres 需先 apply db/migrations）
DATABASE_URL='postgres://agents_im:agents_im@127.0.0.1:55455/agents_im?sslmode=disable' \
  go test -tags integration ./service/messages/internal/stateapply/ ./service/messages/internal/model/ -count=1
```

覆盖：

- 同一会话 32 event → 1 次 `UpdateAfterMessage`，且携带最大 seq；
- 多会话 → 每会话 1 次；
- 乱序 event → 仍取最大 seq，不回退；
- 幂等 replay → 每批仍只 1 次 UPDATE，结果不变；
- 200 recipients → 200 行 / 一条 INSERT / 一次 UPDATE；
- 超 5000 行拆分（单测 + 现有 integration bulk 用例）；
- 新增/保留指标有值（`pkg/observability` 文本断言 + stateapply 端到端断言）；
- yaml 绑定 + env 覆盖（`internal/svc`）。

## 5. 基准

### 5.1 stateapply（本地 Postgres，2026-12-06）

同一份和实现无关的 benchmark：32 event / 1 个 200 人群会话，
`300x` × 3 轮，报告各轮中位数。before = 优化前 commit `f7c1f51f`，
after = 本分支。

| 指标 | before | after | 变化 |
| --- | --- | --- | --- |
| UPDATE / batch | 32 | **1** | **32× 更少** |
| ns/op | 18.03 ms | **4.13 ms** | **4.4× 更快** |
| p50 | 17.62 ms | **4.04 ms** | **4.4×** |
| p95 | 20.37 ms | **5.00 ms** | **4.1×** |
| p99 | 22.96 ms | **5.96 ms** | **3.9×** |
| events/s | 1,773 | **7,748** | 4.4× |
| rows/s | 11,078 | **48,428** | 4.4× |

（rows/s 按每批 200 行去重后的状态行计；首轮建行，后续 `ON CONFLICT DO NOTHING`，
即稳定态成本。）

复现：

```bash
DATABASE_URL='postgres://agents_im:agents_im@127.0.0.1:55455/agents_im?sslmode=disable' \
  go test -tags integration ./service/messages/internal/stateapply/ \
  -run '^$' -bench BenchmarkApplyBatchGroupFanout -benchtime 300x -count 3
```

### 5.2 单聊直连 gRPC（2 用户，`tools/msgsendbench`）

本地 macOS arm64、Go 1.26.4、Docker Postgres 16、messages 本地单进程
（postgres seq allocator、state lane 8192/4/64）、gateway stub、每轮 12s
（另有 3–5s warmup），错误数 0。

| 场景 | before（f7c1f51f，batch 32） | after（本分支，batch 64） |
| --- | --- | --- |
| c50 msg/s | ~1,850（1889 / 1815） | **3,699** |
| c50 p50 / p95 | 30.3 ms / 39 ms | **12.7 ms / 16.2 ms** |
| c200 msg/s | 1,777 | **4,288**（c400 4,194，饱和） |
| c200 p50 / p95 | 106.6 ms / 142.7 ms | **43.4 ms / 60.2 ms** |

补充对照：after 在 `MESSAGES_PIPELINE_STATE_BATCH_SIZE=32` 下 c50 = 3,701 msg/s、
p50 12.9 ms，与 batch=64 基本一致 → **本次单聊吞吐提升几乎全部来自 UPDATE
折叠，而不是 batch 32→64**。批大小保留 64 作为高扇出下更少提交的默认值。

> 注意：以上是本机 loopback 数据，机器与线上 2C4G k3s 不同，绝对值不可直接和
> 线上 980/2000 fanout/s 对比；before/after 是同一台机器、同一 DB、同一压测工具
> 的严格 A/B。

### 5.3 线上负载的指标快照

本地单聊压测累计 276,520 条消息后：

| 指标 | 值 |
| --- | --- |
| `state_apply_total{result="applied"}` | 17,230 |
| `state_batch_events_sum / count` | 276,520 / 17,230（平均 16.05 event/批） |
| `state_batch_rows_sum` | 34,460（单聊每批仅 2 个 distinct user） |
| `state_update_conversations_sum` | 17,230（每批 1 条 UPDATE） |
| `state_apply_duration_seconds_sum / count` | 55.68s / 17,230（平均 3.23 ms） |
| `fanout_recipients_sum / count` | 553,040 / 276,520（每条 2 人） |
| `state_depth` | 空闲时 0，运行中随队列变化 |

按优化前实现，同一流量会产生 276,520 条 `conversation_threads` UPDATE；
现在 17,230 条（≈16× 更少）。

## 6. 回滚

- 功能回滚：`StateBatchSize: 32`（或 env）只影响批大小，不改变 SQL 语义；
- UPDATE 折叠是纯写路径优化，无 schema/协议变更；回滚代码即可；
- 状态正确性兜底不变：队列满 → 同步 `ApplyOne`；批次失败 → 整批重试
  （最多 3 次），重试从批次开头重放，依靠 `ON CONFLICT DO NOTHING` 与
  `max_seq = seq` 守卫保持幂等。
