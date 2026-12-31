# Rust WebSocket Fanout 原型（Phase 1）

Status: Prototype / draft
Owner: Gateway / IM backend
Related: issue #704（gateway 合并与下行性能）, [`gateway-message-contract.md`](./gateway-message-contract.md), [`websocket-gateway.md`](./websocket-gateway.md), [`message-delivery-reliability.md`](./message-delivery-reliability.md)

> 阅读提示：§1–§14 描述 Phase 1 的纯下行原型；Phase A（本分支）新增客户端命令代理，见
> [§15](#15-phase-a客户端命令代理)。Phase 1 的下行、鉴权、注册表与部署约束在 Phase A 中不变。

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
                       messages / bench / future push path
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

Phase A 已实现命令代理，见 [§15](#15-phase-a客户端命令代理)。本节保留 Phase 1 的历史行为说明。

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
| `msg_rpc.addr` | `messages.agents-im.svc.cluster.local:9098` | `WSFANOUT_MSG_RPC_ADDR` |
| `msg_rpc.timeout_ms` | 5000 | `WSFANOUT_MSG_RPC_TIMEOUT_MS` |
| `commands.rate_limit_per_second` | 20 | `WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND` |
| `commands.rate_limit_burst` | 40 | `WSFANOUT_COMMAND_RATE_LIMIT_BURST` |
| `server.instance_id` | pod `HOSTNAME` | `WSFANOUT_INSTANCE_ID` |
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
- `tests/e2e.rs`：真实 axum/tonic 监听 + 两个 WS 客户端 + `BatchPushEvents`，验证二进制帧内容与优雅关闭；
- `tests/commands.rs`（Phase A）：真实 WS 客户端 + mock `msg.v1.Msg` gRPC server，覆盖四条命令的请求/响应映射、sender 强制、gRPC 错误码、协议错误、响应顺序与命令限流。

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
| WS 命令 | 全部 | Phase A：5 条 binary 命令；JSON 仍走 Go |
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

- 方案 A（推荐先做）：wsfanout 解析 `ClientFrame`，通过 gRPC 调 messages / 对应 RPC，把结果编码成 `CommandAck`；需要把 `user_id`、`trace_id`、限流、幂等键从 WS 上下文传入。
- 方案 B：wsfanout 作为反向代理，把命令帧转发给 Go gateway 的内部 WS/HTTP 面；多一跳，但复用现有命令实现最快。
- 必须先补：命令级限流（Go 当前 20/s burst 40）、`ServerEvent` priority lane（heartbeat/error 不排队）、错误映射、ACK 顺序。

### 12.2 跨实例 fanout

- 方案 A：沿用现有 push 广播模型。messages 的 `BatchPushEvents` 目标从 `gateway-headless` 扩展为 `gateway-headless + wsfanout-headless`；每个实例只 fanout 本地连接。灰度期同一用户可能同时连着 Go/Rust，客户端按 `server_msg_id` 幂等。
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

## 13. 未做项（明确，Phase 1 视角）

> Phase A 已完成客户端命令代理；Phase A 自身的未做项见 [§15.13](#1513-未做项)。

- 客户端命令（Phase A 已完成）：`send_message` / `pull_messages` / `get_conversation_seqs` / `mark_conversation_read` / 应用层 heartbeat ACK。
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
- 复制文件：`proto/ws/v1/ws.proto`、`proto/gateway/v1/gateway.proto`（Phase 1）以及 `proto/msg/v1/msg.proto`（Phase A）到 `rust/wsfanout/proto/`，由 `build.rs` 用 `tonic-build` 生成 `ws.v1`、`gateway.v1`、`msg.v1` 同名消息/服务。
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
2. 接入 `wsfanout-headless` 作为 messages 推送目标之一，灰度分流；
3. 影子对比后再决定是否接管 `/ws`。


## 15. Phase A：客户端命令代理

Status: Implemented on `refactor/claude/issue-704-ws-commands`
Scope: 让只连 wsfanout 的二进制客户端完成收发闭环；不改 Go 代码、不改 proto、不做 presence/离线/跨实例。

### 15.1 目标与边界

Phase A 在 Phase 1 的下行 fanout 之上增加上行命令：

1. 解析 `ws.v1.ClientFrame`（binary，`agents-im.ws.v1` 子协议）；
2. `send_message` / `pull_messages` / `get_conversation_seqs` / `mark_conversation_read` 通过 gRPC 调 messages；
3. `heartbeat` 本地应答，不产生 gRPC 调用；
4. 命令响应优先于普通 fanout 事件，同一连接的响应顺序等于请求顺序；
5. 每连接命令限流；
6. 错误语义对齐 Go gateway 的 binary WS 路径。

下行 fanout、`BatchPushEvents`、连接注册表、JWT/Redis 鉴权、优雅关闭均保持 Phase 1 行为。Go gateway 继续可用，本分支不修改它。

### 15.2 执行路径

```text
client ── ws.v1.ClientFrame (u32 len + protobuf) ──▶ wsfanout read_loop
                                                         │
                                      1. Redis 活跃 jti 复核（每帧）
                                                         │
                                      2. len/protobuf 解码 + command 名
                                                         │
                                      3. 命令限流（token bucket）
                                                         │
                                      4. request_id / command 校验
                                                         │
                    ┌────────────────────────────────────┴─────────────────────────┐
                    │ heartbeat：本地构造 HeartbeatAck                            │
                    │ 其余：msg.v1 RPC（共享 tonic channel，5s deadline）          │
                    └────────────────────────────────────┬─────────────────────────┘
                                                         │
                                     ws.v1.ServerEvent（CommandAck / Error）
                                                         │
                                     priority mpsc ──▶ writer（biased select）
                                                         │
                                     ServerFrame（可与其它 ACK 合并，仍保序）
```

每个连接只有一个 reader 顺序执行命令（与 Go 的 read loop 一致），因此：

- 同一连接的响应顺序 = 请求顺序，无需额外序号重排；
- 一个慢 messages 调用会阻塞该连接后续命令，但不会阻塞其它连接或下行 fanout writer；
- 命令响应进入独立 priority lane，writer 永远先取 priority，再取普通事件。

### 15.3 `ClientFrame` → `msg.v1` 映射

`sender_id` / `user_id` 一律来自握手时 JWT 的 `user_id`。`SendMessageCommand` 没有 sender 字段，客户端无法伪造；这与 Go `MapSendMessageRequest(conn.UserID, req)` 一致。

| ClientFrame | msg.v1 RPC | 字段映射 |
| --- | --- | --- |
| `heartbeat` | 无 | 本地 `HeartbeatAck{request_id, trace_id, connection_id, user_id, instance_id, server_time}` |
| `send_message` | `SendMessage` | `sender_id` ← JWT user_id；`chat_type`/`receiver_id`/`group_id`/`client_msg_id`/`content_type`/`content` 原样；`message_origin`/`agent_*` 留空、`allow_recursive_trigger=false` |
| `pull_messages` | `PullMessages` | `user_id` ← JWT user_id；`conversation_id`/`from_seq`/`to_seq`/`limit`/`order` 原样 |
| `get_conversation_seqs` | `GetConversationsSeqState` | `user_id` ← JWT user_id；`conversation_ids` 原样 |
| `mark_conversation_read` | `MarkConversationAsRead` | `user_id` ← JWT user_id；`conversation_id`/`has_read_seq` 原样 |
| `raw` | 无 | 一律 `VALIDATION_ERROR: unsupported command type`（Phase A 不解释 `payload_json`） |

“原样”指 WS 层不做 trim/大小写/内容校验，全部交给 messages 的 `normalize`（`chat_type` 小写、`content` 校验、好友/群成员预检等）。这与 Go gateway 的 WS→messages 适配层完全一致。

### 15.4 响应映射

| msg.v1 响应 | ws.v1 事件 | 映射 |
| --- | --- | --- |
| `SendMessageResponse` | `CommandAck{status:"ok", command:"send_message"}` | `result.send_message.message`、`deduplicated` |
| `PullMessagesResponse` | `CommandAck{... "pull_messages"}` | `messages`、`is_end`、`next_seq` |
| `GetConversationsSeqStateResponse` | `CommandAck{... "get_conversation_seqs"}` | `states[]`（含 `last_message`） |
| `MarkConversationAsReadResponse` | `CommandAck{... "mark_conversation_read"}` | `conversation_id`、`has_read_seq`、`max_seq`、`unread_count`、`updated` |
| 本地 heartbeat | `HeartbeatAck` | 见 15.3 |

`msg.v1.Message` → `ws.v1.Message` 逐字段拷贝共有字段。差异：

- `content_metadata_json`：`msg.v1.Message` 没有该字段，置空（Go 的 `protoMessageFromSnapshot` 同样置空）；
- `trace_id` / `request_id` / `traceparent` / `tracestate`：命令 ACK 链路不经过 delivery event，置空（与 Go 一致）；
- `media_url` / `media_url_expires_at`：`ws.v1.Message` 没有对应字段，丢弃；客户端仍走既有媒体下载接口；
- `seq` / `send_time` / `created_at` 为 int64 原样。

`CommandAck.command` 使用固定命令名（`send_message` 等），`request_id` / `trace_id` 回填 `ClientFrame` 的同名字段；空 `trace_id` 保持空。

### 15.5 错误码

Go binary 路径区分两类错误，Phase A 保持同样形状：

1. **命令错误**：`ServerEvent.command_ack{status:"error", error:{code,message}}`；
2. **协议错误**（帧无法解码、oneof 为空）：`ServerEvent.error{code,message}`，不关闭连接。

`error.code` 使用 `gateway-message-contract.md` 对客户端暴露的 frontend 码，而不是 gRPC 状态名：

| 来源 | gRPC code（如有） | Go `apperror` | WS `error.code` |
| --- | --- | --- | --- |
| messages 参数非法 | `InvalidArgument` | `INVALID_ARGUMENT` | `VALIDATION_ERROR` |
| 会话/令牌无效 | `Unauthenticated` | `UNAUTHENTICATED` | `UNAUTHORIZED` |
| 无权限（非好友/非群成员） | `PermissionDenied` | `FORBIDDEN` | `FORBIDDEN` |
| 目标不存在 | `NotFound` | `NOT_FOUND` | `NOT_FOUND` |
| 幂等键冲突 | `AlreadyExists` | `ALREADY_EXISTS` | `CONFLICT` |
| messages 背压/限流 | `ResourceExhausted` | `RATE_LIMITED` | `RATE_LIMITED` |
| messages 不可达 | `Unavailable` | `SERVICE_UNAVAILABLE` | `INTERNAL`（保留上游 message） |
| 超时 / Internal / Unknown | `DeadlineExceeded` 等 | `INTERNAL` | `INTERNAL`（`internal server error`） |
| 本连接命令限流 | 无 | `RATE_LIMITED` | `RATE_LIMITED` |
| 缺 `request_id` | 无 | `INVALID_ARGUMENT` | `VALIDATION_ERROR`（`request_id is required`） |
| 空 oneof | 无 | `INVALID_ARGUMENT` | `ErrorEvent VALIDATION_ERROR`（`type is required`） |
| 帧解码失败 | 无 | `INVALID_ARGUMENT` | `ErrorEvent VALIDATION_ERROR`（`binary frame is invalid`） |
| `RawCommand` / 未知命令 | 无 | `INVALID_ARGUMENT` | `VALIDATION_ERROR`（`unsupported command type`） |
| 每帧 Redis 会话复核失败 | 无 | `UNAUTHENTICATED` | 直接 4002 关闭，不发 ACK |

**与 Go 现有实现的一处差异（需在 Phase B 对齐）**：`service/gateway/internal/ws/server.go` 的
`frontendErrorCode` 没有 `CodeForbidden` 分支，所以 Go 当前把 `PermissionDenied` 渲染成
`INTERNAL`；契约文档 `gateway-message-contract.md` 明确写的是 `FORBIDDEN`。Phase A 按文档返回
`FORBIDDEN`，避免客户端拿到误导性的 `INTERNAL`。灰度前应二选一：修 Go 的 helper，或确认客户端
只依赖 `INTERNAL`。`Unavailable` 则保留 Go 的行为（`INTERNAL` + 上游 message）。

### 15.6 ACK 顺序与 priority lane

- 每条连接有两条 mpsc：`events`（fanout，容量 4096）与 `priority`（命令/心跳响应，容量 64）。
- writer 使用 `tokio::select! { biased; ... }`，顺序固定为：cancel → graceful → control →
  priority → 普通事件 → ping。
- 若普通事件 batch 已经开始 coalescing（最多 10ms），在写它之前会先 `try_recv` 清空 priority
  lane，再写普通 batch；因此“已经产生的响应”不会被普通事件插队。
- 同一连接的响应顺序由单 reader 顺序执行保证；多条 ACK 可以合并进同一个 `ServerFrame`，帧内顺序
  仍是请求顺序。
- 命令响应全部走 priority（比 Go 更严格：Go 的 `isPriorityResponse` 只把 heartbeat 和 error 放
  优先道，成功命令与事件同队）。这是 Phase A 的显式要求，客户端只会观察到“ACK 更早”，不会破坏
  既有语义。
- priority lane 满（writer 卡住）时断开连接，避免 ACK 静默丢失；命令限流使这种情况在正常流量下
  不会出现。

### 15.7 限流

- 每连接独立 token bucket，参数 `commands.rate_limit_per_second` / `rate_limit_burst`，默认
  20/40，与 Go `GatewayWS.CommandRateLimitPerSecond/Burst` 对齐。
- `rate_limit_per_second = 0` 关闭限流；`rate_limit_burst = 0` 回退为 rate（与 Go 相同）。
- 限流在 `request_id` / command 校验**之前**执行，与 Go 顺序一致；因此恶意空帧也会消耗 token。
- 超限返回 `CommandAck{status:"error", error.code:"RATE_LIMITED", message:"command rate limit exceeded"}`；
  若该帧没有命令上下文（空 oneof）则返回 `ErrorEvent`。gRPC 语义上对应 `ResourceExhausted`。
- 指标：`wsfanout_command_rate_limited_total`。

### 15.8 鉴权

1. 握手阶段沿用 Phase 1：HS256 JWT + Redis `HGET user_active_sessions:{user_id} {device_type}` 的
   `jti` 校验，失败 401，不升级。
2. Phase A 在**每个 binary 帧**执行前再次调用 `Authenticator::validate_session(user_id, device, jti)`；
   这与 Go read loop 的每帧 `ValidateSession` 对齐。会话被顶替/登出后，连接以 close code **4002**
   关闭（Go 的 `CloseCodeSessionInvalid`），不再执行命令。
3. Redis 不可用仍按 `auth.redis_fail_open` 处理：fail-open 时记录 metric 并继续；fail-closed 时关闭。
4. `sender_id` / `user_id` 只取连接上下文，从不读取客户端字段。

### 15.9 gRPC 客户端

- 一个进程一个 tonic `Channel`，所有 WebSocket 连接共享；HTTP/2 多路复用，不需要“每条 WS 一条
  gRPC 连接”。
- `Endpoint::connect_lazy()`：messages 滚动/启动期不可用不会阻塞 wsfanout 启动；首个命令得到
  `Unavailable` 并按错误表返回。
- 每次 RPC 有 5s 硬超时（`msg_rpc.timeout_ms`）；超时映射为 `INTERNAL`。
- `msg_rpc.addr` 接受 `host:port`、`http://`、`https://`；默认
  `messages.agents-im.svc.cluster.local:9098`。
- 未做：把 `trace_id`/`traceparent` 注入 gRPC metadata；ACK 只回填 WS 帧的 `trace_id`。

### 15.10 配置

```toml
[msg_rpc]
addr = "messages.agents-im.svc.cluster.local:9098"
timeout_ms = 5000

[commands]
rate_limit_per_second = 20
rate_limit_burst = 40

[server]
instance_id = "" # 空则 WSFANOUT_INSTANCE_ID → HOSTNAME → "wsfanout"
```

| env | 默认 | 说明 |
| --- | --- | --- |
| `WSFANOUT_MSG_RPC_ADDR` | `messages.agents-im.svc.cluster.local:9098` | messages 地址 |
| `WSFANOUT_MSG_RPC_TIMEOUT_MS` | 5000 | 单命令超时 |
| `WSFANOUT_COMMAND_RATE_LIMIT_PER_SECOND` | 20 | 每连接 QPS，0 关闭 |
| `WSFANOUT_COMMAND_RATE_LIMIT_BURST` | 40 | 每连接 burst |
| `WSFANOUT_INSTANCE_ID` | pod `HOSTNAME` | HeartbeatAck.instance_id |

### 15.11 测试

单元（`cargo test --lib`）：

- `commands::tests`：四条命令的字段映射、sender 强制、`make_message` 字段映射、
  gRPC code→frontend code 全表、token bucket 的 burst/refill/0 语义、缺 `request_id`、空 oneof、
  `RawCommand`、限流错误；
- `ws::tests`：priority lane 先于普通事件且保持顺序；
- 既有 protocol/auth/registry/push/config/metrics 测试全部保留。

集成/端到端（`tests/commands.rs`，真实 WS + mock `msg.v1.Msg` gRPC server）：

- send/pull/seqs/mark_read 的请求字段、响应字段与 `sender_id` 强制；
- `InvalidArgument` → `VALIDATION_ERROR`、`PermissionDenied` → `FORBIDDEN`、
  `Unauthenticated` → `UNAUTHORIZED`，以及 messages 不可达/超时 → `INTERNAL`；
- 坏帧 → `ErrorEvent` 且连接可继续用；未知 `RawCommand` → 命令错误；heartbeat → `HeartbeatAck`；
- 8 条连续命令的 ACK 顺序 = 请求顺序（mock 侧也验证 RPC 调用顺序）；
- rate 1/burst 1 时第二条命令 `RATE_LIMITED`。

未覆盖（需要真实依赖）：Redis 会话被顶替后的 4002 关闭（单测只能覆盖 Redis disabled 路径）；
真实 messages 的字段规范化/好友/群成员校验（属主域测试已覆盖）。

### 15.12 兼容性

- 下行 fanout、`BatchPushEvents`/`BatchPushOneMsg`、注册表、合并窗口、关闭流程不变；
- Go gateway 不改动、可继续承接旧客户端与 JSON 命令；
- 二进制客户端只换 URL/子协议即可从 Go 切到 wsfanout；
- 文本帧仍被忽略（Phase A 只代理 binary），依赖 JSON 命令的客户端继续走 Go；
- proto 只新增 vendored `proto/msg/v1/msg.proto`（与上游 v0.5.0 逐字节一致），没有改任何现有
  proto 定义。

### 15.13 未做项

- **presence**：Go 的 heartbeat 会刷新 presence/连接元数据，Phase A 的 heartbeat 只回 ACK；
  不做 Redis presence 注册。
- **JSON/text 命令**：仍由 Go gateway 处理。
- **RawCommand 兼容执行**：Go 会按 `raw.command` 分发已知命令；Phase A 一律拒绝，避免出现第二条
  无类型命令路径。
- **trace 传播到 messages**：只回填 WS ACK 的 trace_id，不注入 gRPC metadata/OTel span。
- **媒体 URL**：`ws.v1.Message` 没有 `media_url` 字段，命令 ACK 不带 presigned URL。
- **命令并发**：每连接顺序执行；没有 per-connection 并发/取消。
- **跨实例路由 / 离线推送 / `toOfflinePush`**：仍不在范围内。
- **JWT session cache**：每帧 Redis 查询，没有 Go 的 `SessionCache`。
- **命令级审计/细粒度指标**：只有命令计数、耗时、错误码、限流计数。
- **K8s 清单更新**：本分支只改代码/文档；`msg_rpc.addr` 默认值已可在集群内解析，部署时仍以
  lead 的清单为准。
- **Go 侧 `PermissionDenied` 映射对齐**：见 §15.5，需要单独决策。

### 15.14 Phase B 灰度方案

1. **默认关闭命令代理**：给 `commands.enabled` 增加开关（默认 false），先只灰度下行；确认
   messages 连接、错误率、超时后再按用户/客户端版本打开。
2. **双入口并存**：Go gateway 保持 `/ws` 默认入口；wsfanout 用独立 Service/域名；客户端按灰度
   开关或新版本切换，回滚只需把 URL 切回 Go。
3. **影子对比**：用 bench/shadow 客户端分别连 Go 与 wsfanout，比较 ACK 状态分布、p50/p95/p99、
   `RATE_LIMITED`/`INTERNAL` 比例与 messages 调用量。**不要对同一条 `send_message` 双写**；若必须
   对比写路径，复用同一 `client_msg_id` 依赖 messages 幂等。
4. **按用户/租户灰度**：5% → 25% → 50% → 100%，每步观察：
   - `wsfanout_commands_total{status="error"}` 与 `wsfanout_command_errors_total{code}`；
   - `wsfanout_command_duration_seconds` p99 与 messages 超时；
   - `wsfanout_command_rate_limited_total`（确认 20/40 适合真实客户端心跳频率）；
   - 连接数、重连率、4002 关闭数。
5. **容量与依赖**：wsfanout 共享 messages，灰度前确认 messages QPS/连接数余量；gRPC channel 是
   进程级复用，不需要按连接扩容。
6. **回滚**：客户端切回 Go gateway；wsfanout 可保留只做下行。无数据迁移、无协议变更。
7. **对齐项**：先决定 §15.5 的 `PermissionDenied` 映射；再决定是否实现 presence 刷新与
   `commands.enabled` 开关，然后才把 `/ws` 主入口切到 wsfanout。
8. **多实例**：Phase B 之后再做 `wsfanout-headless` + presence 路由；当前仍是单实例本地注册表。

## 端到端 msg/s 对比（Phase A 命令代理，loopback）

客户端：`cmd/wsmsgbench`，每个用户一个 WS 连接，用 binary `ClientFrame.send_message` 发消息，统计 `command_ack.status=ok`。

| 场景 | Rust wsfanout | Go gateway | 差异 |
|---|---|---|---|
| 50 用户 × 50 条，单会话 | **1,053 msg/s** | 964 msg/s | +9% |
| 50 用户 × 50 条，每用户独立会话（限流关闭） | 669 msg/s | 680 msg/s | 持平 |
| 同上，Rust 进程 CPU | **6.18%** | 34.24%（gateway） | 约 5.5x 更省 |

结论：

- **发送吞吐由 messages/DB 决定**，两个 gateway 的 msg/s 基本持平（±10% 噪声）；
- Rust 的优势体现在 **fanout（7–9x）和 CPU/内存占用（约 5x 更低）**，不是发送路径；
- 命令限流默认 20/s burst 40，未关闭时 Rust 会出现 `RATE_LIMITED`（实测 18 条），Phase B 需与 Go 对齐；
- 影子推送开启时 messages 会推两份，测得的 gateway CPU 包含这部分成本。

### 复现

```bash
/tmp/wsmsgbench -http http://127.0.0.1:8080 \
  -ws "ws://<wsfanout-ip>:8085/ws" -users 50 -messages 50
```
