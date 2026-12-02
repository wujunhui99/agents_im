# Rust WebSocket Fanout 原型（Phase 1）

Status: Prototype / draft
Owner: Gateway / IM backend
Related: issue #704（gateway 合并与下行性能）, [`gateway-message-contract.md`](./gateway-message-contract.md), [`websocket-gateway.md`](./websocket-gateway.md), [`message-delivery-reliability.md`](./message-delivery-reliability.md)

## 1. 背景与目标

Go gateway 目前同时承担 HTTP API、WebSocket 连接管理、命令处理与下行 fanout。issue #704 的下行优化（二进制 `ws.v1` 帧、10ms/128 事件合并、`BatchPushEvents`）已经把单实例下行成本压低，但连接数继续增长时，Go GC、goroutine 调度和每连接写锁仍会影响尾延迟。

本原型只实现**下行 WebSocket 面**：

1. 接受 WebSocket 连接，子协议 `agents-im.ws.v1`，二进制帧；
2. 校验 HS256 JWT 与 Redis 中的活跃 `jti`；
3. 实现 `gateway.v1.GatewayService/BatchPushEvents`（以及兼容的 `BatchPushOneMsg`）；
4. 本地 `user_id -> connections` 注册表与 per-connection writer；
5. 10ms / 128 事件合并，单事件立即 flush，慢客户端队列上限；
6. Prometheus 指标、结构化日志、TOML + env 配置、SIGTERM 优雅关闭。

**明确不做客户端命令**：`send_message`、`pull_messages`、`get_conversation_seqs`、`mark_conversation_read`、应用层 heartbeat 仍走 Go gateway。Phase 1 的客户端只连接本服务收推送。

## 2. 非目标

- 不替代 Go gateway 的 HTTP API、presence、路由、离线推送、二段式 `toOfflinePush`。
- 不做多实例注册表/跨实例 fanout（Phase 2 讨论）。
- 不做 TLS、Origin 白名单、命令限流、命令幂等。
- 不改 Go 代码、不改现有 gateway 行为；本分支只新增 `rust/wsfanout`、部署清单和文档。
- 不在本分支部署、SSH 或跑集群压测（由 lead 执行）。

## 3. 架构

```text
                       ┌──────────────────────────────┐
  client ── WS ───────▶│ wsfanout :8085               │
   (subprotocol        │  /ws        axum + tungstenite│
    agents-im.ws.v1)   │  /metrics   /healthz /readyz  │
                       │                               │
                       │  Authenticator                │
                       │   JWT HS256 + Redis HGET jti  │
                       │                               │
                       │  Registry                     │
                       │   user_id -> {conn_id -> Conn}│
                       │   per-conn bounded event queue│
                       │   per-conn writer task        │
                       │     10ms / 128 / 1MiB         │
                       └──────────▲────────────────────┘
                                  │ BatchPushEvents (gRPC :9102)
                                  │
                       msg-rpc / bench / future push path
```

进程内只有一个 tokio runtime；HTTP/WS 与 gRPC 共享 `AppState`（配置、指标、认证器、注册表、shutdown 标志）。

关键模块：

| 文件 | 职责 |
| --- | --- |
| `src/protocol.rs` | `ws.v1` 帧编解码、`gateway.v1.PushEvent` → `ServerEvent` 映射 |
| `src/auth.rs` | JWT 校验、Redis jti 会话校验、fail-open |
| `src/registry.rs` | 连接注册表、fanout、队列溢出策略、drain |
| `src/ws.rs` | `/ws` 升级、reader/writer、合并窗口、心跳、指标 |
| `src/push.rs` | `GatewayService` gRPC 实现 |
| `src/server.rs` | 监听器组合、`AppState`、优雅关闭 |
| `src/config.rs` | TOML + env 配置 |
| `src/metrics.rs` | Prometheus 指标 |
| `src/bin/wsfanout-bench.rs` | N 连接 + M 事件的 bench 客户端 |

## 4. 协议与线兼容

### 4.1 帧格式

与 Go gateway 完全一致：

```text
一条 WebSocket binary message = uint32 大端长度 N + N 字节 protobuf ws.v1.ServerFrame
```

- 子协议必须是 `agents-im.ws.v1`；缺失时 HTTP 400，不升级。
- 单帧 protobuf payload 上限 1 MiB（`server.max_frame_bytes`）；超限时 writer 把事件拆成多个有序子帧。
- `ServerFrame.events` 是一个 repeated `ServerEvent`；顺序即产生顺序。
- 编码时直接写 field 1 的 tag `0x0a` + varint 长度 + `ServerEvent`，不构造中间 `ServerFrame`，字节结果与 prost 编码 `ServerFrame { events }` 一致（有 round-trip 单测）。

### 4.2 `PushEvent` → `ServerEvent`

gRPC `PushEvent` 字段与 Go 侧一致：`event_type`、`conversation_id`、`push_to_user_ids`、`event_json`、`trace_id`。

`event_json` 是 `delivery.Event` 的 JSON：

```json
{"type":"message_received","data":{"server_msg_id":"...","conversation_id":"...","seq":42,...}}
```

映射规则（与 Go `decodePushEvent` / `serverEventFromDelivery` 对齐）：

1. `event_json.type` 优先；为空时用 `PushEvent.event_type`；两者都空 → 该 event 报错，不影响同批其他事件。
2. `data.conversation_id` 为空时回填 `PushEvent.conversation_id`；`data.trace_id` 为空时回填 `PushEvent.trace_id`。
3. `message_received` → `ServerEvent.message_received`；`message_delivered` → `ServerEvent.message_delivered`。
4. 其他类型 → `ServerEvent.raw { type, data_json }`；`data_json` 保留原始 `data` JSON。
5. `content_metadata` 对象序列化为 `content_metadata_json` 字符串（空对象/缺失 → 空字符串），与 Go `protoMessageFromDelivery` 一致。
6. 二进制帧里的 `Message` 字段名与 Go `delivery.Message` 的 JSON tag 一一对应；`seq`/`send_time`/`created_at` 为 int64。

### 4.3 投递语义

- 与 Go 相同：at-least-once；整批 RPC 失败由调用方重试，客户端按 `server_msg_id` 幂等。
- `BatchPushEvents` 一条 event 失败只让该条 `PushEventResult.error` 非空，不拖垮同批。
- 返回 `PushEventResult.index` 与请求下标对齐；每个 recipient 返回 `delivered` / `offline` / `failed`。
- `BatchPushOneMsg` 保留，内部转成单条 `PushEvent`，便于现有调用方灰度。

### 4.4 客户端命令

Phase 1 **不实现**任何命令。收到 binary `ClientFrame` 会解码校验但不执行；收到 text frame 忽略。应用层 heartbeat 不会得到 ACK；WS 层 ping/pong 正常工作。

这是明确的产品边界：需要命令的客户端仍连 Go gateway；Phase 2 再决定“命令代理”还是“完全迁移”。

## 5. 鉴权

连接 URL：`ws://host:8085/ws?token=<JWT>`；也接受 `Authorization: Bearer <JWT>`。

1. HS256 验签，secret 来自 `WSFANOUT_JWT_SECRET` 或共享 `JWT_ACCESS_SECRET`。
2. 校验 `exp`（jsonwebtoken 自带，leeway=0），要求 `exp` 存在。
3. 用户：优先 `sub`，回退 `user_id`；必须非空。
4. `identifier` 必须非空（与 Go `token.Manager.Parse` 一致）。
5. `jti`：优先 `jti`，回退 `session_id`；必须非空。
6. Redis 会话校验，复用 Go 约定：

```text
HGET user_active_sessions:{user_id} {device_type}  ->  active jti
```

   `device_type` 为空时字段为空字符串，与 Go 行为一致。匹配则通过；key 缺失或值不匹配 → 401。
7. Redis 不可用/超时：默认 fail-open（允许连接）并记录
   `wsfanout_redis_auth_total{result="unavailable"|"timeout"}` 与 warn 日志；
   可通过 `auth.redis_fail_open=false` 改为 fail-closed。**注意**：Redis 密码错误也会表现为不可用，生产建议 fail-closed 或加告警。
8. 未配置 Redis（`redis.addr = ""`）时跳过 jti 校验，仅用于本地 smoke/bench，记录 `result="disabled"`。

失败返回 HTTP 401（升级前），指标 `wsfanout_auth_total{result=...}`。

## 6. Fanout 设计

### 6.1 注册表

`Registry` 使用 `RwLock<HashMap<user_id, HashMap<connection_id, Arc<Connection>>>>`：

- 支持一个用户多条本地连接；每条连接都收到事件（**与 Go 当前“同用户新连接替换旧连接”不同**，见 §11）。
- `max_connections_per_user` 可限制；0 表示不限。
- 连接注册/注销维护 `wsfanout_connections_active`。
- `unregister` 幂等，只有真正删除时才减 gauge。

### 6.2 每连接 writer

每条连接一个 tokio task 独占 `SplitSink`，避免多任务写同一 socket：

```text
event queue (bounded mpsc, default 4096)
        │
        ▼
writer: recv first ──► try_recv more
        │                 │
        │                 ├─ 单条且队列空：立即 encode+write（不等窗口）
        │                 └─ 多条：最多等 coalesce_window (10ms) 或 128 条
        ▼
encode ServerFrame ──► length prefix ──► WS binary
```

- **单事件立即 flush**：不额外等 10ms，保证在线消息的尾延迟。
- **突发合并**：窗口内最多 128 条；达到 128 立即写。
- **1MiB 拆分**：一个窗口 batch 超过 payload 上限时递归二分，保持顺序。
- **写超时**：默认 10s；超时视为坏连接，kick 并关闭。
- **队列溢出**：`try_send` 非阻塞。默认 `disconnect`：kick 连接并计数
  `wsfanout_dropped_events_total{reason="queue_full"}`。客户端重连后经 Go gateway 拉取补齐；也可配置 `drop`（丢事件、保留连接，仅建议测试）。
- **慢客户端**：写超时/队列满都会断开，避免拖垮 gRPC push 调用方。

### 6.3 心跳

- writer 每 `ping_interval_seconds`（默认 30s）发送 WS Ping。
- 收到 Pong 更新 `last_pong_ms`；超过 `heartbeat_timeout_seconds`（默认 75s）未收到 Pong 则 1008 关闭。
- 客户端 Ping 由 axum/tungstenite 自动回 Pong；reader 同时更新活跃时间。
- 应用层 `heartbeat` 命令不在 Phase 1 范围。

### 6.4 优雅关闭

SIGTERM/SIGINT：

1. `/readyz` 返回 503，axum 停止接受新连接；gRPC `serve_with_shutdown` 停止新 RPC。
2. `Registry::shutdown` 对每条连接 `graceful.cancel()` + `Control::Shutdown`。
3. writer 先 drain 事件队列（最多 `shutdown_flush_timeout_ms`，默认 5s），逐帧写出，再发 Close 1001。
4. reader 退出，handler 注销连接；超时未完成的 writer 被 kick/abort。
5. 等待 HTTP/gRPC task；总预算 `shutdown_timeout_seconds`（默认 15s）+ 5s grace。

## 7. 可观测性

`/metrics`（Prometheus text）：

| 指标 | 类型 | 说明 |
| --- | --- | --- |
| `wsfanout_connections_active` | gauge | 当前注册连接数 |
| `wsfanout_connections_total{result}` | counter | accepted / rejected |
| `wsfanout_ws_frames_total{direction,encoding}` | counter | inbound/outbound 帧 |
| `wsfanout_ws_events_total{direction,event_type}` | counter | ServerEvent 数 |
| `wsfanout_frame_events` | histogram | 每帧事件数（1…128） |
| `wsfanout_write_duration_seconds` | histogram | 单帧写耗时 |
| `wsfanout_dropped_events_total{reason}` | counter | queue_full / connection_closed |
| `wsfanout_auth_total{result}` | counter | 鉴权结果 |
| `wsfanout_redis_auth_total{result}` | counter | ok / mismatch / unavailable / timeout / disabled |
| `wsfanout_grpc_push_events_total` | counter | 接受的 PushEvent 数 |
| `wsfanout_grpc_push_recipients_total{status}` | counter | delivered / offline / failed |
| `wsfanout_grpc_push_errors_total{reason}` | counter | decode / empty_batch / batch_too_large / missing_conversation |
| `wsfanout_grpc_inflight` | gauge | 进行中的 BatchPushEvents |
| `wsfanout_build_info{version}` | gauge | 版本 |

日志：`tracing`，`WSFANOUT_LOG_FORMAT=json` 输出结构化 JSON；连接建立/断开、鉴权拒绝、Redis 降级、队列溢出、心跳超时、gRPC 解码失败均有字段化记录。**不记录 token/secret**。

## 8. 配置

完整示例见 `rust/wsfanout/etc/wsfanout.toml`。优先级：默认值 < TOML < env。

核心默认值：

| 字段 | 默认 | env |
| --- | --- | --- |
| `server.listen` | `0.0.0.0:8085` | `WSFANOUT_LISTEN` |
| `server.grpc_listen` | `0.0.0.0:9102` | `WSFANOUT_GRPC_LISTEN` |
| `fanout.coalesce_window_ms` | 10 | `WSFANOUT_COALESCE_WINDOW_MS` |
| `fanout.max_events_per_frame` | 128 | `WSFANOUT_MAX_EVENTS_PER_FRAME` |
| `fanout.queue_capacity` | 4096 | `WSFANOUT_QUEUE_CAPACITY` |
| `fanout.overflow_policy` | disconnect | `WSFANOUT_OVERFLOW_POLICY` |
| `auth.jwt_secret` | dev default | `WSFANOUT_JWT_SECRET` / `JWT_ACCESS_SECRET` |
| `auth.redis_fail_open` | true | `WSFANOUT_REDIS_FAIL_OPEN` |
| `redis.addr` | `127.0.0.1:6379` | `WSFANOUT_REDIS_ADDR` / `REDIS_ADDR` |
| `redis.password` | empty | `WSFANOUT_REDIS_PASSWORD` / `REDIS_PASSWORD` |
| `redis.db` | 0 | `WSFANOUT_REDIS_DB` / `REDIS_DB` |

`jwt_secret` 使用内置开发默认值会启动时 warn；生产必须注入 `JWT_ACCESS_SECRET`。

## 9. 部署

`deploy/k8s/wsfanout.yaml`：

- Deployment 1 replica，`strategy: Recreate`（内存注册表不能滚动双活）。
- 端口：`8085` HTTP/WS/metrics，`9102` gRPC；**不与 gateway 的 8080/8084/9101 冲突**。
- 资源 requests `50m/96Mi`，limits `500m/512Mi`，与 gateway 同量级。
- 环境变量复用 `agents-im-config` 的 `REDIS_ADDR/REDIS_DB` 和 `agents-im-secrets` 的 `JWT_ACCESS_SECRET/REDIS_PASSWORD`。
- distroless 非 root，`readOnlyRootFilesystem`，drop ALL capabilities。
- Service `wsfanout` ClusterIP 暴露 8085/9102；**未接 Traefik/Ingress**，集群内访问。
- 已加入 `deploy/k8s/kustomization.yaml`，`kubectl kustomize deploy/k8s` 渲染通过。

Phase 2 若要多实例广播，需要额外 headless Service（类似 `gateway-headless`），让 push 方能枚举所有实例；当前单副本不需要。

## 10. 构建、测试与 bench

验收命令：

```bash
cd rust/wsfanout
cargo build --release
cargo test
cargo clippy --all-targets -- -D warnings
```

测试覆盖：

- `protocol`：帧 round-trip、1MiB 上限、`message_received`/未知类型/fallback 字段映射；
- `auth`：有效/过期/错签名/缺 jti/缺 identifier、host:port 解析；
- `registry`：多连接 fanout、离线、队列溢出断连、用户连接上限、注销；
- `ws`：子协议匹配、Bearer 解析、单事件立即 flush、突发合并到上限；
- `push`：gRPC 路由、坏 event_json 隔离、空 batch、BatchPushOneMsg；
- `tests/e2e.rs`：真实 axum/tonic 监听 + 两个 WS 客户端 + `BatchPushEvents`，验证二进制帧内容与优雅关闭。

本地 smoke（4 连接 / 4 用户 / 100 events / batch 16，非容量结论）：

```text
received_events=400 frames=4 reader_errors=0
recipient_statuses={"delivered": 400} push_errors=0
latency_us p50=11586 p95=13437 p99=13480
fanout_throughput_events_per_second=16087.9
```

bench 用法见 `rust/wsfanout/README.md`；支持 `--redis-url` 预置 `user_active_sessions:{user}` 的 device→jti，便于对真实 Redis 环境的服务压测。

## 11. 与 Go gateway 的边界和差异

Phase 1 的边界是**同一份 proto、同一份 Redis 会话约定、不同的进程**：

| 能力 | Go gateway | wsfanout Phase 1 |
| --- | --- | --- |
| HTTP API | 全部 | 无（仅 metrics/health） |
| WS 命令 | 全部 | 无 |
| WS 下行 | `ws.v1` 二进制 | 相同 |
| `BatchPushEvents` | 实现 | 实现 |
| presence/路由/离线 | 有 | 无 |
| 同用户多连接 | 新连接替换旧连接 | 全部保留并 fanout |
| Redis jti | 有（可带 session cache） | 有（无 cache） |
| Origin/限流/TLS | 有/有/由入口 | 无 |
| 多实例 | headless 广播 | 单实例本地注册表 |

**已知差异（需产品/客户端确认）**：Go 当前同用户只保留一条连接；本原型保留多条并都推送。若客户端依赖“单设备单连接”，应在 Phase 2 对齐，或明确多端在线语义。文档不假设哪种行为是最终目标。

## 12. Phase 2 集成方案

### 12.1 命令代理 / gRPC 转发

目标：客户端只连 wsfanout 也能收发命令。

- 方案 A（推荐先做）：wsfanout 解析 `ClientFrame`，通过 gRPC 调 msg-rpc / 对应 RPC，把结果编码成 `CommandAck`；需要把 `user_id`、`trace_id`、限流、幂等键从 WS 上下文传入。
- 方案 B：wsfanout 作为反向代理，把命令帧转发给 Go gateway 的内部 WS/HTTP 面；多一跳，但复用现有命令实现最快。
- 必须先补：命令级限流（Go 当前 20/s burst 40）、`ServerEvent` priority lane（heartbeat/error 不排队）、错误映射、ACK 顺序。

### 12.2 跨实例 fanout

- 方案 A：沿用现有 push 广播模型。msg-rpc 的 `BatchPushEvents` 目标从 `gateway-headless` 扩展为 `gateway-headless + wsfanout-headless`；每个实例只 fanout 本地连接。灰度期同一用户可能同时连着 Go/Rust，客户端按 `server_msg_id` 幂等。
- 方案 B：Redis PubSub / Kafka 作为跨实例总线；wsfanout 订阅 `user_id` 或广播频道。多一跳延迟、需要去重和背压。
- 方案 C：共享 presence 路由（Redis），push 按 `user_id -> instance` 定向，不再广播；最省带宽，但要维护 presence 一致性和实例故障清理。

### 12.3 迁移/灰度顺序

1. 保留 Go gateway 为默认；wsfanout 独立部署，客户端通过开关/灰度域名连接。
2. 双写观测：同一批事件分别走 Go 和 Rust 的 bench/影子连接，对比 p50/p99、丢帧、内存、CPU。
3. 按用户/租户灰度；先只读推送，不接管命令。
4. 命令代理稳定后再考虑把 `/ws` 主入口切到 wsfanout；Go gateway 保留 HTTP API 和回滚路径。
5. 最后再评估多实例与 presence 路由。

### 12.4 预期收益

- 无 Go GC 停顿，连接数大时尾延迟更稳；Rust 每连接内存可控。
- 单 writer + 有界队列把慢客户端隔离在连接级，不阻塞 push 调用方。
- 10ms/128 合并与 Go 现网参数一致，便于横向对比。
- 二进制 `ws.v1` 零协议变更，客户端无需改代码（只需换 URL/子协议）。

### 12.5 风险

- **协议漂移**：proto 是 vendored 副本；上游 `agents_im_protocol` 升级需同步更新并跑兼容测试。
- **鉴权重复实现**：JWT/Redis 约定与 Go 有两份代码，secret/字段变更可能不一致；Phase 2 应抽公共测试向量。
- **Redis fail-open**：Redis 故障时允许连接，可能绕过“单活跃会话”；生产建议 fail-closed + 告警，或明确降级策略。
- **Redis 启动期不可用不会自动重连**：原型在启动时建立 `ConnectionManager`，失败后 jti 校验保持 fail-open/disabled 直到进程重启；Phase 2 应加后台重连与健康检查。
- **无 presence/路由**：多实例时只能广播；bandwidth 随实例数增长。
- **单 writer 瓶颈**：单连接极高吞吐时一个 task 可能成为瓶颈；可评估批量写/多 writer，但会引入顺序问题。
- **队列溢出**：默认断开是安全但用户体验有抖动；需要客户端重连补齐。
- **运维成本**：多一个 Rust 服务、镜像、告警、依赖升级路径；需要团队接受。
- **安全面**：Phase 1 无 Origin 校验/TLS/命令限流，不能直接暴露公网；必须走集群内或入口网关。
- **同用户多连接语义**：与 Go 当前行为不同，需产品确认。

## 13. 未做项（明确）

- 客户端命令：`send_message` / `pull_messages` / `get_conversation_seqs` / `mark_conversation_read` / 应用层 heartbeat ACK。
- presence 注册、Redis 路由、离线推送、`toOfflinePush` 二段式。
- 多实例注册表、跨实例 PubSub/Kafka、headless Service。
- TLS、Origin 白名单、命令限流、连接数全局限流。
- JWT session cache（Go 有 `SessionCache`）。
- 命令级指标、审计日志、trace 导出（OTel）。
- 集群部署、镜像构建推送、生产压测（lead 执行）。
- 自动化协议同步（proto 升级脚本/CI 校验）。
- 与 Go 的 A/B 对比报告（本分支只给 bench 工具和本地 smoke 数字）。

## 14. 协议来源与 crate 结论

- 上游仓库：`github.com/wujunhui99/agents_im_protocol`，tag `v0.5.0`，commit `bafbeb9bf83c24a4ce6efbb1d7c0d73b0ea26532`。
- 复制文件：`proto/ws/v1/ws.proto`、`proto/gateway/v1/gateway.proto` 到 `rust/wsfanout/proto/`，由 `build.rs` 用 `tonic-build` 生成 `ws.v1` 与 `gateway.v1` 同名消息/服务。
- 为什么没有直接用上游 Rust crate：`agents_im_protocol/rust` 的 crate 名为 `agents-im-protocol` v0.1.0，`build.rs` 确实编译了 `ws.proto`，但 `src/lib.rs` 没有 `pub mod ws;`，因此 `ws.v1` 类型不可用；该 crate 也尚未发布到 crates.io。为保证 `ws.v1` 可用且 Docker 构建自包含，本原型 vendored 两份 proto 并用 `tonic-build` 生成。若上游补上 `pub mod ws` 并发布，可改为 git/tag 依赖，删除 vendored proto。
- 兼容性验证：`protocol` 单测 round-trip；`tests/e2e.rs` 用真实 WS 客户端解码 `ServerFrame` 并断言 `message_received` 字段；bench 客户端也走同一解码路径。

## 实测对比（Phase 1，loopback）

客户端：`service/wsbench`（N 个用户各 1 条 WS 连接，直接调 `BatchPushEvents` 推 M 条事件，每条事件 fanout 给全部 N 个用户）。

| 场景 | Rust wsfanout | Go gateway | 倍数 |
|---|---|---|---|
| 100 用户 × 200 事件 = 20,000 次投递 | **71 ms（281,042 events/s）** | 649 ms（30,806 events/s） | **9.1x** |
| 200 用户 × 500 事件 = 100,000 次投递 | **437 ms（228,774 events/s）** | 3,011 ms（33,213 events/s） | **6.9x** |

- 两边都 0 丢失（`received == want`）；
- Rust 进程内存 ~2.5 MB、镜像 128 MB（debian-slim 运行时）；
- Rust 每帧合并约 40 个事件（20,000/500 帧），写耗时 < 0.5 ms。

### 口径说明

- Rust 是 Phase 1，只做下行 fanout，不含客户端命令/TLS/鉴权之外的路由；
- Go gateway 的推送路径包含 presence/路由查询与每连接锁，且同时承担 HTTP/WS 全量职责；
- 该对比说明的是"纯 fanout 路径"的差距，不等于整体替换后 gateway 的吞吐。

### 结论

Rust fanout 在纯下行场景快 7–9 倍，值得进入 Phase 2：

1. 命令代理（上行帧转发给 Go gateway 内部接口）；
2. 接入 `wsfanout-headless` 作为 msg-rpc 推送目标之一，灰度分流；
3. 影子对比后再决定是否接管 `/ws`。
