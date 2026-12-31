# agents_im v2：按业务域收敛的 7 单元架构（契约与需求）

> 状态：已定稿，作为本轮重构的实施契约。
> 适用范围：`refactor/issue-704-gateway-consolidation` 之后的下一次结构收敛。

## 1. 目标与范围

**目标**：按业务域而不是 api/rpc 分层来组织服务，最终只有 7 个部署单元。

**明确不做**：

- 不做 MCP gateway（未来需要时再加第 8 个单元）。
- 不做 agent 域：`service/agent` 全部删除，相关契约、事件、后台页面一并移除。
- 不使用 Kafka / Redpanda：消息投递改为 `messages` 进程内 channel。
- 不做离线推送（FCM/APNs）：原 `push` 的 offline pusher 一并删除。
- 可观测性只保留日志（Loki + Alloy + Grafana，保留 7 天）。

## 2. 部署单元（7）

| # | 单元 | 端口 | 职责 | 副本 |
|---|---|---|---|---|
| 1 | `gateway` | 8080 HTTP / 8084 WS | 验签、jti 会话、限流、HTTP→gRPC 路由；WebSocket 长连接、presence、下行广播 | 1（可扩，WS 需连接排空） |
| 2 | `identity` | 9090 | 账号、凭据、登录/注册、验证码、令牌签发 | 1 |
| 3 | `social` | 9092 | 好友关系、群与成员 | 1 |
| 4 | `messages` | 9098 | 会话、消息读写、seq 分配、进程内异步投递管道 | **必须 1** |
| 5 | `resource` | 9096 | 媒体对象生命周期、对象存储、邮件 | 1 |
| 6 | `admin` | 9097 | 后台只读聚合 | 1 |
| 7 | `web` | 80 | 前端静态站 | 1 |

依赖的外部服务：PostgreSQL、Redis、对象存储（腾讯云 COS）、邮件（腾讯云 SES）。

## 3. 代码结构与契约

```
service/
├── gateway/            # HTTP + WS 同一二进制
│   ├── gateway.go
│   └── internal/{http,ws,routes,auth,clients}
├── identity/rpc/       # 一个二进制，注册 user.v1.User + auth.v1.Auth
├── social/rpc/         # 一个二进制，注册 friends.v1.Friends + groups.v1.Groups
├── messages/rpc/       # msg.v1.Msg + 进程内投递管道
├── resource/rpc/       # media.v1.Media + mail.v1.Mail（现状）
├── admin/rpc/          # admin.v1.Admin
└── …
```

- 合并为多 service 的域沿用 `resource-rpc` 的做法：**一个进程注册多个 gRPC service，契约包名不变**。
- 契约仓库 `agents_im_protocol` 保留 user/auth/friends/groups/msg/media/mail/admin/gateway 九个包，删除 `agent` 包。
- 每个域拥有自己的表；跨域只读通过 gRPC，不直连对方表。

## 4. gateway 契约

### 4.1 入口与鉴权

- `/*`：HTTP；`GET /ws`（Upgrade）：WebSocket。同一进程、两个端口。
- JWT 校验（当前 HS256，后续可换非对称）+ Redis `jti` 会话校验，全部在 gateway 完成；下游不再验签。
- 身份通过 gRPC metadata 透传：`x-user-id`、`x-jti`、`x-device`、`x-request-id`；下游只信任来自 gateway 的流量（NetworkPolicy）。
- 公开路由白名单：`/auth/login/email-code`、`/auth/login/with-email-code`、`/auth/login/admin-password`（仅 admin 账号；独立管理控制台）、`/auth/login/reviewer`（#796 默认关闭；仅 env 配置的单个 `account_type=test` 评审账号）、`/auth/register`、`/auth/register/email-code`、`/auth/validate`、`/healthz`、`/readyz`、`/metrics`（普通用户通用密码登录 `/auth/login` 已移除，#729）。
- WebSocket：`Authorization: Bearer` 优先，`?token=` 需显式开启；校验一次连接，命令级鉴权仍在 `messages`。

### 4.2 路由配置（配置中心）

- 配置源：K8s ConfigMap `agents-im-routes`，挂载为 `/config/routes.yaml`。
- 热加载：fsnotify 监听文件，1s 防抖；解析 + 校验通过后原子替换内存路由表；失败保留上一份有效配置并打点告警。
- 指标：`gateway_config_reload_total{result}`、`gateway_config_version`。

```yaml
version: 1
defaults:
  timeout: 5s
  auth: required
  emit_default_values: true
routes:
  - id: friends-list
    method: GET
    path: /friends
    kind: rpc
    upstream: { service: social, call: friends.v1.Friends/ListFriends }
    auth: { required: true }
  - id: media-download-url
    method: GET
    path: /media/:media_id/download-url
    kind: handler          # 需要跨域编排时的逃生口
    handler: media.download_url
    auth: { required: true }
```

字段约束：

- `path` 支持 `:param`，同一 method 下不允许前缀冲突；加载时校验。
- `kind: rpc`：按 protojson 做通用 HTTP↔gRPC 转码（字段 lowerCamel，默认值可通过 `emit_default_values` 控制）。
- `kind: handler`：注册表里已存在的 Go handler 名，否则加载失败；用于少量聚合端点（如带资料补全的会话列表）。
- `upstream.service` 必须是已知域，`upstream.call` 必须在该域的契约白名单内。
- 路由表不包含任何密钥。

### 4.3 WebSocket 契约

- 握手成功返回 101；服务端按配置发送 ping；客户端 `heartbeat` 刷新 presence。
- 命令：`heartbeat`、`send_message`、`pull_messages`、`get_conversation_seqs`、`mark_conversation_read`。
- 下行事件：`message_received`、`message_delivered`。
- 单设备单连接（`user_id + device + jti`），踢下线逻辑沿用 Redis session。
- 重启会断开所有长连接：客户端指数退避重连并靠 `pull_messages` 补洞；运维上 WS 与 HTTP 一起发布，发布窗口避开高峰。

## 5. messages 域契约

### 5.1 写路径（同步持久化 + 异步投递）

1. 校验：会话成员/群成员、附件归属与状态。
2. 事务：分配 `seq`、插入 `messages`、更新 `conversation_threads`。
3. 背压准入：`len(ch) >= 90% cap` → 返回 `503 SERVICE_UNAVAILABLE`（带 `Retry-After`），**不写库**。
4. 入队：`select` 阻塞最多 2s；超时则记录 `messages_pipeline_dropped_total`，消息已持久化，仍返回成功（客户端靠拉取补齐推送）。
5. ACK 返回真实 `seq`（不再使用 0 占位）。

### 5.2 管道

- 缓冲区：**4096**，进程内 `chan deliveryEvent`。
- Worker：N=8，按 `conversation_id` 哈希固定分片，保证同会话有序、不同会话并行。
- 投递：worker 调 gateway 的 `gateway.v1.GatewayService/BatchPushOneMsg`（headless 全实例广播），每个 gateway 只投自己持有的连接。
- 约束：`messages` 必须 `replicas: 1`；扩副本前必须把投递改成跨实例通道（Redis Pub/Sub 或重新引入队列），这是显式架构升级。
- 指标：`messages_pipeline_depth`、`messages_pipeline_enqueued_total`、`messages_pipeline_dropped_total`、`messages_delivery_total{result}`。

### 5.3 读路径

- `PullMessages` 按 seq 拉取，并为图片/文件附件批量签发 presigned URL（沿用现有 `media_url` 契约）。
- 客户端断线重连：`get_conversation_seqs` + `pull_messages` 补齐。

## 6. 数据所有权

| 域 | 表 |
|---|---|
| identity | `accounts`、`profiles`、`auth_credentials`、`auth_email_verification_tokens` |
| social | `friendships`、`groups`、`group_members` |
| messages | `messages`、`conversation_threads`、`user_conversation_states` |
| resource | `media_objects` + 对象存储 |
| admin | 无（只读聚合） |
| gateway | 无 |

## 7. 调用关系（只允许向下）

```
admin → messages → social → identity → resource
gateway → 全部域（HTTP/WS 转发）
messages → gateway（下行广播 gRPC）
```

禁止：反向边、同层互调、域服务直连对方的表。

## 8. 配置与环境变量

新增：

- `GATEWAY_ROUTES_FILE`（默认 `/config/routes.yaml`）
- `MESSAGES_PIPELINE_BUFFER`（默认 4096）、`MESSAGES_PIPELINE_WORKERS`（默认 8）
- `OBJECT_STORAGE_BUCKET_LOOKUP=virtual`（COS 必需）

删除：`KAFKA_BROKERS` 及全部 Kafka 配置、agent 相关配置（`DEEPSEEK_*`、`PYTHON_EXECUTOR_*`、`TAVILY_API_KEY`、LLM 观测）。

保留：`DATABASE_URL`、`REDIS_*`、`JWT_ACCESS_SECRET`、`OBJECT_STORAGE_*`、`TENCENT_SES_*`。

## 9. 迁移步骤

1. **删除 agent 域**：代码、契约包、事件、后台路由、配置。
2. **social 合并**：friends + groups → `social`（一进程两 service）。
3. **identity 合并**：user + auth → `identity`。
4. **messages 管道**：删除 Kafka/msgtransfer/push，写路径改同步 + channel。
5. **gateway 合并**：msggateway 并入 gateway，路由表迁移到 ConfigMap。
6. **清单与脚本**：7 单元、去掉 middleware Kafka、Inress 三条路由。
7. **E2E**：登录、发消息（真实 seq）、拉取、WS 下行、图片直传 COS、改 ConfigMap 路由热生效。

每一步独立可回滚；`messages` 管道切换需要一次短暂停机（避免新旧写路径并存导致 seq 冲突）。

## 10. 验收标准

- `go build ./...`、`go test ./...`、`make verify` 全绿。
- 7 个 Deployment，`kubectl kustomize` 渲染通过，无 Kafka/agent 工作负载。
- E2E：注册/登录、单聊与群聊发送、历史拉取、WS 收到 `message_received`、图片 presigned 直连 COS、ConfigMap 新增路由后无需重启即生效。
- 压测：channel 打满时返回 503 而不是静默阻塞；`messages` 单副本约束写入部署注释。

## 11. 已知风险

| 风险 | 处理 |
|---|---|
| gateway 重启断开 WS | 客户端指数退避重连 + 拉取补洞；发布避开高峰 |
| messages 单副本 | 写入部署注释与监控；扩容需先做跨实例投递 |
| 路由配置写错 | 加载校验 + 保留上一份有效配置 + 告警 |
| 泛化转码与现有 DTO 不一致 | 契约字段按 protojson lowerCamel 对齐；复杂端点用 `kind: handler` |
| COS 兼容性 | 已加 `BucketLookup=virtual` 与 checksum 回读兜底，上线前跑探针 |

## 12. 与 `AGENTS.md` 分层规则的关系

默认规则是「跨域聚合放 BFF，rpc 保持叶子」。v2 只有 gateway 一个 BFF，因此：

- **默认**：网关负责跨域编排（例如会话列表补全资料）。
- **例外（单向、无环，沿用现有 keystone 例外，需在 CI 分层白名单登记）**：
  - `messages → social`：群成员/好友鉴权是写路径的必要前置。
  - `messages → resource`：附件校验与 URL 签发。
  - `social → identity`：好友/群展示需要用户资料。
  - `admin → 各域`：后台只读聚合。

任何新增反向边（如 `social → messages`）一律拒绝，改为事件或网关编排。
