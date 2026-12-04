# Go WebSocket Fanout：一次编码 + 共享帧

Status: Implemented
Owner: Gateway / IM backend
Issue: #704
Related:
- [`rust-ws-fanout.md`](./rust-ws-fanout.md)
- [`gateway-push-delivery.md`](./gateway-push-delivery.md)
- [`websocket-gateway.md`](./websocket-gateway.md)
- [`websocket-production-runbook.md`](./websocket-production-runbook.md)

## 1. 背景

`service/msg-gateway/internal/ws` 的下行已经使用 `ws.v1` protobuf：

```text
one WebSocket binary message = uint32 big-endian payload length + ws.v1.ServerFrame
```

在这个版本之前，`BatchPushEvents` 的一批事件会按 user 分组，然后对每个连接调用
`writeEvents`：

```text
connections := UserConnections(userID)
for _, conn := range connections {
    connEvents := ...                    // 每连接转换一次 delivery.Event
    conn.writeEvents(connEvents)        // 事件入队
}
writer goroutine per connection:
    encodeServerFrame(events)           // 每连接 proto.Marshal 一次
    ws.WriteMessage(frame)
```

也就是说，同一批事件广播给 N 个连接时，protobuf payload 被序列化 N 次；N 个连接的
writer 还会各自把 `delivery.Event` 转成 `wspb.ServerEvent`。在 fanout 连接数达到数百
之后，这部分 CPU 和分配会随 N 线性增长，而实际 wire bytes 完全相同。

目标是在**不改变 wire 契约**的前提下：

1. 同一批事件只编码一次 `ServerFrame`；
2. 同一个不可变 `[]byte` 入队到 N 个连接；
3. writer 直接写共享 frame，不再逐连接 `proto.Marshal`；
4. 保留 JSON fallback、binary subprotocol、顺序、背压、队列上限和 1 MiB 分片行为；
5. 对 per-connection / 不同事件集合的回退路径不做错误共享。

## 2. 设计

### 2.1 队列 item：事件批次或已编码帧

`outboundItem` 现在二选一：

```go
type outboundItem struct {
    events      []*wspb.ServerEvent // writer 负责编码
    rawFrame    []byte              // 已经编码，只读，可跨连接共享
    eventsCount int                 // 背压计数（事件数，不是 item 数）
}
```

- `events` 路径用于命令响应、JSON 回退、以及无法共享的 fanout batch；
- `rawFrame` 路径用于 fanout 快路径；
- `pendingEvents` 仍按**事件数**计数，所以 `maxOutboundQueue = 4096` 的语义不变；
- `enqueue` / `enqueueEncodedFrame` 都不阻塞 socket，只入队并唤醒 writer；
- writer 用自己的 `outboundScratch` 复用 `take` 的 batch slice，稳定状态下每次 flush
  不再分配队列/批次的临时切片。

### 2.2 一次编码：按有序事件集合缓存

`InMemoryDeliveryDispatcher.DeliverEvents` 先构造 `byUser[userID] = []deliveryUserEvent`
（request index + event，保持 push 请求顺序）。每个用户的事件集合用**有序 request index
序列**作为 key：

```text
user A: [0,1,2]  ─┐
user B: [0,1,2]  ─┼─► sharedDeliveryFrame{frame}  ─► N 个 binary 连接共享
user C: [0,1,2]  ─┘

user D: [1,2]    ───► 另一个 sharedDeliveryFrame{frame}
```

- key 只包含 request index；索引在一次 `DeliverEvents` 调用内唯一，因此相同 key
  一定对应相同顺序的 `delivery.Event` 值。
- 缓存是**单次调用局部**的；调用结束后 map 丢弃，已入队的连接各自持有 frame 引用。
- 只有存在 binary 连接时才触发编码；纯 JSON 用户永远不会因为这次优化产生 protobuf。
- 同一个 user 的多个连接（多端；当前 Go `ConnectionManager` 会按 user 替换旧连接，
  通常只有一条）也共享同一个 frame。

### 2.3 writer：直接写共享帧

writer 每次 `take` 出一个有序 `[]outboundItem`：

- `rawFrame != nil`：`writeEncodedFrame(rawFrame, eventsCount)` 直接
  `ws.WriteMessage(BinaryMessage, rawFrame)`；
- `events != nil`：沿用原来的 `writeBinaryFrame`（编码、1 MiB 二分、逐事件计数）。

`writeEncodedFrame` 只加连接写锁、设置 write deadline 并写 socket。它**不会修改**
frame；`gorilla/websocket` 会把数据复制到连接自己的写缓冲，所以同一 `[]byte` 可以被
多个 writer 并发读取。

### 2.4 帧合并与顺序

- 事件 item 仍按 `CoalesceWindowMS`（默认 10ms）合并；`take` 会把相邻的事件 item
  合并成一个 item，最多 `CoalesceMaxEvents` 个事件。
- 已编码 frame 不能被二次合并（两个 length-prefixed frame 直接拼接会破坏 wire
  格式），因此它是**顺序屏障**：前后的 event item 不会跨过它合并。
- 已编码 frame 本身就是上游 batch 的完整帧；writer 在写它之前不再等待 10ms 窗口，
  避免多个 batch 排队时每个 frame 额外延迟一个窗口。
- `priority` lane（heartbeat ACK / error）仍然优先；`rawFrame` 不会进入 priority lane。

### 2.5 回退路径

| 场景 | 行为 |
| --- | --- |
| 连接是 JSON / 未协商 binary subprotocol | 完全保持旧的逐事件 `WriteJSON` 路径 |
| 用户事件集合不同（例如 receiver 不同） | key 不同，各自编码，不会错误共享 |
| batch 超过 1 MiB frame cap | 共享编码失败 → 回退到每连接 `writeEvents`，由 writer 递归二分 |
| 队列满 / 已关闭 | 与旧实现一致：返回 overflow/closed，投递结果记为 failed 并注销连接 |
| 命令响应 | 仍走 per-connection `enqueueServerEvents`，由 writer 编码并与事件合并 |

### 2.6 编码器的一次分配

`encodeServerFrame` 从“`proto.Marshal` 到临时 payload，再 `make` + `copy` 到 frame”
改成：

```go
size := proto.Size(frame)
raw := make([]byte, 4+size)
binary.BigEndian.PutUint32(raw[:4], uint32(size))
proto.MarshalOptions{}.MarshalAppend(raw[4:4], frame)
```

即直接在最终 frame 的 payload 区域 marshal，只分配一次。返回值视为不可变：不池化、
不复用，避免共享 frame 还在 N 个队列里时被下一次编码覆盖。

## 3. 正确性测试

新增 `fanout_shared_test.go`：

- `TestOutboundQueueSharesEncodedFrameAcrossConnections`：N 个队列里的
  `rawFrame` 与源 frame 是同一个 backing array（指针相等），证明没有复制。
- `TestDeliverySharesEncodedFrameAcrossRecipients`：16 个不同 user 收到同一有序
  事件集合时，所有连接共享同一个 frame，解码后事件顺序正确。
- `TestDeliveryKeepsDistinctEventSetsOnSeparateFrames`：两个 user 的 receiver /
  事件集合不同，frame 指针不同且内容各自正确。
- `TestDeliveryFallsBackForOversizeSharedBatch`：超过 1 MiB 的 batch 回退为事件
  item，交由 writer 二分。
- `TestOutboundQueuePreservesOrderAroundSharedFrames`：event → raw → event 的顺序
  与合并边界。
- `TestOutboundQueueRejectsEncodedFrameWhenFull`：共享帧仍按事件数计入 4096 上限。
- `TestWebSocketMixedJSONAndBinaryFanout`：同一批事件同时发给 JSON 连接和 binary
  连接，JSON 仍逐事件文本帧，binary 收到一个合并 frame。

## 4. 基准

基准文件：`service/msg-gateway/internal/ws/fanout_bench_test.go`

```bash
go test -run '^$' -bench 'BenchmarkFanout' -benchmem \
  ./service/msg-gateway/internal/ws
```

三种模式：

1. `naive-json`：每连接、每事件 `json.Marshal` + 写；
2. `per-conn-pb`：每连接 `encodeServerFrame` + 写；
3. `shared-pb`：编码一次，N 个连接写同一个 `[]byte`。

说明：这是**编码/分配微基准**，mock sink 不复制 payload；`msg/s` 用于横向比较编码
路径，不代表真实网络吞吐。`BenchmarkFanoutSharedQueue` 额外覆盖真实
`outboundQueue` 的 enqueue/take 成本。

### 4.1 结果

环境：Apple M1 Pro / macOS / Go 1.26.4，`-count=1`；mock sink 不复制 payload。表中
`µs/wave` 是“向 N 个连接各发 events 个事件”的一次 fanout 波次耗时。

**纯编码 / 分配（`BenchmarkFanoutEncode`）**

| N | events | naive JSON µs/wave | per-conn pb µs/wave | shared pb µs/wave | naive allocs/op | per-conn allocs/op | shared allocs/op | shared B/op | shared msg/s |
|---|---|---|---|---|---|---|---|---|---|
| 100 | 1 | 81.0 | 67.5 | 0.95 | 200 | 200 | 2 | 224 | 105,115,394 |
| 100 | 16 | 1425.1 | 825.2 | 8.57 | 3202 | 200 | 2 | 2752 | 186,607,940 |
| 100 | 128 | 10215.5 | 6770.2 | 62.28 | 25619 | 200 | 2 | 20544 | 205,511,370 |
| 500 | 1 | 420.8 | 330.2 | 2.01 | 1000 | 1000 | 2 | 224 | 248,511,283 |
| 500 | 16 | 7570.6 | 4495.5 | 9.46 | 16013 | 1000 | 2 | 2752 | 845,441,574 |
| 500 | 128 | 59279.7 | 37495.3 | 75.74 | 128098 | 1000 | 2 | 20544 | 845,020,916 |
| 1000 | 1 | 894.2 | 737.4 | 3.03 | 2001 | 2000 | 2 | 224 | 330,438,444 |
| 1000 | 16 | 14419.5 | 8101.2 | 11.99 | 32025 | 2000 | 2 | 2752 | 1,334,616,745 |
| 1000 | 128 | 111714.6 | 65904.6 | 72.67 | 256196 | 2000 | 2 | 20544 | 1,761,311,724 |

相对 shared 的耗时倍数：

| N | events | naive JSON | per-conn pb |
|---|---|---|---|
| 100 | 1 | 85.1x | 70.9x |
| 100 | 16 | 166.2x | 96.2x |
| 100 | 128 | 164.0x | 108.7x |
| 500 | 1 | 209.1x | 164.1x |
| 500 | 16 | 800.0x | 475.1x |
| 500 | 128 | 782.7x | 495.1x |
| 1000 | 1 | 295.5x | 243.7x |
| 1000 | 16 | 1202.8x | 675.8x |
| 1000 | 128 | 1537.2x | 906.9x |

`allocs/op` 从 per-conn pb 的 `N` 次（每连接一次 frame）降到常数 2（frame + protobuf
wrapper）；`msg/s` 是纯编码吞吐，数字很大是因为 sink 不写网络，只用于横向比较。
`per-conn-pb` 只计 `encodeServerFrame`，不含旧实现里每连接一次的
`serverEventFromDelivery` 转换；`naive-json` 也只计 `json.Marshal`，不含
`gorilla/websocket.WriteJSON` 的 encoder 开销，所以真实旧路径的差距只会更大。

**真实队列路径（`BenchmarkFanoutSharedQueue`）**

| N | events | µs/wave | allocs/op | B/op | msg/s |
|---|---|---|---|---|---|
| 100 | 1 | 6.67 | 2 | 224 | 14,983,828 |
| 100 | 16 | 13.00 | 2 | 2752 | 123,080,397 |
| 100 | 128 | 68.41 | 2 | 20544 | 187,118,686 |
| 500 | 1 | 27.29 | 2 | 225 | 18,322,209 |
| 500 | 16 | 30.47 | 2 | 2753 | 262,586,895 |
| 500 | 128 | 94.47 | 2 | 20548 | 677,496,442 |
| 1000 | 1 | 49.46 | 2 | 228 | 20,216,948 |
| 1000 | 16 | 56.31 | 2 | 2757 | 284,115,348 |
| 1000 | 128 | 113.64 | 2 | 20556 | 1,126,377,915 |

这一组包含 N 次 enqueue + N 次 `take`，仍然只有 2 allocs/op（writer 的
`outboundScratch` 复用了 batch slice），说明共享帧路径没有引入每连接编码或每连接
payload 分配。

### 4.2 Rust `wsfanout` 参考

本机运行 `rust/wsfanout` release 构建（localhost，Redis 仅用于 jti 会话校验，不参与
fanout）：

```text
connections=100 users=100 events=1000 batch=16 expected_events=100000
push_rpc_seconds=0.121946 wall_seconds=0.134445
received_events=100000 frames=1580 reader_errors=0
recipient_statuses={"delivered": 100000} push_errors=0
latency_us min=313 p50=7570 p95=13298 p99=14608 max=16298 mean=7594.7
fanout_throughput_events_per_second=743798.6
```

解读：

- 任务背景里 Rust 原型报告的 7–9x 是对旧 Go 服务级基线的对比；本分支没有重跑旧
  Go 服务的端到端基线，因此这里记录的是 Rust 在当前机器上的参考吞吐，而不是复现
  该倍数。
- Rust 端到端 **0.744M events/s**，1580 帧 / 100 连接 ≈ 15.8 帧/连接。Rust 的 writer
  仍然在每个连接上调用 `protocol::encode_server_frame`，没有跨连接共享帧，所以它
  更接近本文的 `per-conn-pb` 基线，而不是新的 `shared-pb` 路径。
- 按相同形状（100 连接 × 16 events）缩放，`per-conn-pb` 纯编码为
  `825.2µs / 1600 events ≈ 1.94M events/s`；`shared-pb` 为
  `8.57µs / 1600 events ≈ 186.6M events/s`。
- 因此 **编码侧** Go shared 已经远高于 Rust 端到端吞吐，编码不再是瓶颈；但 Go 的
  端到端服务吞吐没有在本分支测量（本分支只做 microbench），不能直接宣称 Go 服务
  吞吐超过 Rust。Rust 的 0.744M events/s 还包含 WS/gRPC/调度/网络，而 Go shared
  的 186.6M 只是编码微基准。
- 帧数差异：Rust 用 10ms 窗口把多个 batch 合并成更大的帧（15.8 帧/连接）；Go
  shared 路径按上游 batch 成帧（batch=16 时每个 batch 一帧，约 63 帧/连接），
  wire bytes 相同但帧头/系统调用次数更多。上游生产路径的 `BatchPushEvents` 上限是
  128 events，实际帧数会明显低于 batch=16 的 bench 形状。

### 4.3 结论

- 对同一 fanout 波次，shared pb 相对 naive JSON 提升 **85x–1537x**，相对 per-conn
  pb 提升 **71x–907x**（纯编码/分配微基准；N=1000/events=128 时分别为 1537x /
  907x）。
- 每波次分配从 `O(N)` 降到常数 2；真实队列路径同样保持 2 allocs/op。
- 相对 Rust：编码侧已不再是瓶颈，Rust 端到端 0.744M events/s 的参考值远低于 Go
  shared 的编码吞吐；端到端 Go vs Rust 仍需单独的服务级压测，不能用 microbench
  代替。


## 5. 风险与边界

- **共享 buffer 不可变**：`rawFrame` 一旦入队就不能修改。当前实现只在
  `encodeServerFrame` 返回后读取它，没有池化复用；如果以后引入 `sync.Pool`，
  必须使用引用计数或 copy-on-write，不能把仍在队列里的 frame 归还池。
- **per-connection 事件**：共享的前提是“相同有序事件集合”。当前 dispatcher 的
  `delivery.Event` 对同一 request 的所有 recipient 是同一个值；如果未来出现按连接
  定制 payload（例如每个 receiver 写不同字段），必须为它使用不同的 request index /
  单独编码，不能复用这个缓存。
- **跨 batch 不再合并 encoded frame**：10ms 合并仍作用于事件 item；上游 batch 的
  raw frame 各自成帧。上游 `BatchPushEvents` 已经按 128 事件批量，因此正常路径的
  frame 数不会退化到 per-event。
- **内存**：每个不同事件集合只保留一份 frame；N 个队列各持有一个 slice header
  （24B）指向同一底层数组。队列上限仍按事件数限制，最坏情况下每连接最多 4096
  个事件引用；共享帧本身受 1 MiB cap 限制。
- **`CoalesceMaxEvents` 与 raw frame**：raw frame 是上游 batch 的完整编码（push
  batch 上限 128），writer 不会再拆分；`CoalesceMaxEvents` 只约束 writer 自己
  合并的事件 item。若把该配置调小于 push batch 上限，需要同时限制上游 batch 或
  接受“单帧可能大于 CoalesceMaxEvents”。

## 6. 复现

```bash
go build ./...
go test ./service/msg-gateway/... -count=1
go test -bench . -benchmem ./service/msg-gateway/internal/ws
bash scripts/verify-static.sh
```

Rust 参考（localhost，N=100，events=1000，batch=16）：

```bash
cd rust/wsfanout
cargo build --release --bins
WSFANOUT_REDIS_ADDR= \
WSFANOUT_LISTEN=127.0.0.1:18085 \
WSFANOUT_GRPC_LISTEN=127.0.0.1:19102 \
WSFANOUT_JWT_SECRET=dev-auth-secret-change-me \
  ./target/release/wsfanout -f etc/wsfanout.toml

./target/release/wsfanout-bench \
  --connections 100 --users 100 --events 1000 --batch 16 \
  --jwt-secret dev-auth-secret-change-me \
  --ws-url ws://127.0.0.1:18085/ws \
  --grpc-url http://127.0.0.1:19102
```
