# Gateway 拆分：api-gateway 与 msg-gateway

> Issue #704。把原先单个 `service/gateway`（一个进程同时承载 REST、WebSocket、下行 push gRPC）
> 拆成两个独立可部署的服务，行为、协议、HTTP 路由、错误码与 WS close code 保持不变。
>
> 本文只描述**拆分后的运行边界与迁移步骤**；REST/WS 的业务契约仍以
> [`gateway-message-contract.md`](./gateway-message-contract.md)、
> [`websocket-gateway.md`](./websocket-gateway.md)、
> [`gateway-push-delivery.md`](./gateway-push-delivery.md) 为准。

## 1. 为什么要拆

合并版 gateway 把三种生命周期完全不同的东西绑在一个进程里：

| 面 | 状态 | 扩缩容 | 故障影响 |
| --- | --- | --- | --- |
| REST BFF（8080） | 无状态（只依赖 Redis 会话） | 可多副本 | 影响全部 HTTP API |
| WebSocket / presence（8084） | 有状态（进程内连接注册表） | 单实例 | 只影响实时连接 |
| 下行 push gRPC（9101） | 有状态（必须与 WS 连接同进程） | 跟随 WS | 影响在线投递 |

拆开后：

- `api-gateway` 是纯无状态 REST BFF，可以独立发布、独立扩容，不再因为 WS 连接表而被迫单实例；
- `msg-gateway` 只保留有状态实时面，push gRPC 与 WS 连接仍在同一进程（下行投递必须看到本地连接）；
- 两边共享鉴权/会话语义，避免“HTTP 已登出、WS 还活着”这类分叉。

## 2. 职责边界

### `service/api-gateway`（REST BFF，无状态）

- 现有全部 HTTP 路由：`auth` / `user` / `friends` / `groups` / `messages` /
  `conversations` / `media` / `admin` / `api/*` / `healthz` / `readyz` / `metrics`；
- JWT 中间件、jti 活跃会话校验（含进程内正向缓存）、CORS / 路由限流 / 错误映射；
- 网关自身产生的错误（鉴权、角色、限流、超时）统一经 `response.GoZeroErrorHandlerCtx` 输出 `{code,message,data}` JSON envelope 和对应 HTTP 状态（鉴权失败为 401），不得回退到 go-zero 默认的 400 `text/plain`；
- 路由表未匹配返回 JSON envelope：404 `NOT_FOUND`，方法不匹配返回 405 `METHOD_NOT_ALLOWED` 并保留 `Allow` 头；未显式配置 `OPTIONS` 路由时沿用方法不匹配语义；
- 请求解析/校验失败（非法 JSON、字段类型错误、缺少必填字段）由 `response.GoZeroErrorHandlerCtx` 归类为 400 `INVALID_ARGUMENT`，真实内部错误仍为 500 `INTERNAL`；
- 配置驱动路由表 `routes.yaml`（ConfigMap `agents-im-routes` 挂载 + fsnotify 热加载）；
- 下游 RPC 客户端（identity/social/msg/admin/resource）；
- **不**持有 WS 连接、presence 或 push gRPC server。

### `service/msg-gateway`（实时网关，有状态，单实例）

- `GET /ws` 握手、JWT 鉴权（Bearer 或按配置允许的 query token）、Origin 精确匹配；
- 握手阶段拒绝（配置错误/后端未就绪 503 `SERVICE_UNAVAILABLE`、鉴权失败 401 `UNAUTHENTICATED`）在升级前返回 `{code,message,data}` JSON envelope；
- 连接注册表、presence 心跳 / TTL、内部下行与 presence HTTP 路由：
  - `/internal/delivery/conversation`
  - `/internal/presence/user`
- 二进制 `ws.v1` 帧、命令代理（send/pull/seqs/read/heartbeat）、下行 fanout、
  合并写（coalesce）、优先级队列、命令限流；
- 下行推送 gRPC：`gateway.v1.GatewayService`（`BatchPushOneMsg` / `BatchPushEvents`），
  接收 messages 的下行广播；
- 8084 上的 `/healthz`、`/readyz`、`/metrics`；
- **不**装配任何 REST BFF 域、不读 `routes.yaml`。

## 3. 端口与入口

| 服务 | 端口 | 用途 |
| --- | --- | --- |
| api-gateway | 8080 | REST API + healthz/readyz/metrics |
| msg-gateway | 8084 | WebSocket `/ws` + 内部下行/presence + healthz/readyz/metrics |
| msg-gateway | 9101 | `gateway.v1.GatewayService` push gRPC |

Ingress：

- `/ws` → `msg-gateway:8084`；
- 其余 API 路径（`/auth`、`/me`、`/users`、`/friends`、`/groups`、`/messages`、
  `/conversations`、`/media`、`/admin/*`、`/api/*`）→ `api-gateway:8080`；
- `/` → `web:80`（不变）。

K8s Service：

- `api-gateway`（ClusterIP，8080）
- `msg-gateway`（ClusterIP，8084）
- `msg-gateway-headless`（headless，9101；`publishNotReadyAddresses: true`）

## 4. 目录结构

```text
service/api-gateway/
  main.go                      # REST 进程入口（-f etc/api-gateway.yaml）
  http_routes.go               # handler 注册 + upstream catalog
  api/*.api                    # 原 service/gateway/api 的 REST 契约
  etc/api-gateway.yaml         # 服务自带本地配置
  internal/config/             # 只含 REST/Auth/Redis/RoutesFile/域配置
  internal/http/{user,auth,friends,groups,msg,admin,media}/...
  internal/routes/             # 路由表加载、校验、转码、限流

service/msg-gateway/
  main.go                      # WS + push gRPC 进程入口（-f etc/msg-gateway.yaml）
  etc/msg-gateway.yaml
  internal/config/             # Auth/Redis/Presence/MsgRPC/GatewayWS/GatewayGRPC
  internal/ws/                 # 握手、连接表、wire、delivery、outbound、命令代理
  internal/ws/backend/         # messages 命令后端
  internal/push/               # gateway.v1 下行推送 gRPC server

pkg/gateway/
  contract.go                  # ws 命令/帧共享常量与 DTO
  config.go                    # SessionCacheConfig（两个服务共享默认值/env key）
  auth/                        # JWT + jti Authenticator（HTTP middleware / WS handshake）
  delivery/                    # 下行事件与 Dispatcher 契约
  gatewayclient/               # messages 侧的 push 广播客户端（headless fan-out）
```

`service/gateway` 已删除，不保留第二入口。

## 5. 共享包与边界

拆分**不复制**鉴权/客户端代码，以下代码下沉到 `pkg/gateway/`：

- `pkg/gateway/auth`：`Authenticator`、`HTTPMiddleware`、`AuthenticateRequest`、
  jti 正向缓存。两个服务使用**同一份 JWT 配置语义与同一个 Redis 会话键**，
  因此一次登录换 jti 会同时让旧 token 的 HTTP 请求和 WS 连接失效。
- `pkg/gateway/config.go`：`SessionCacheConfig`（`GATEWAY_SESSION_CACHE_TTL_MS` /
  `GATEWAY_SESSION_CACHE_MAX_ENTRIES`）；`api-gateway` 与 `msg-gateway` 各自
  embed 该类型，默认值/回滚开关只维护一处。
- `pkg/gateway/gatewayclient`：messages 使用的 push 广播客户端（原先挂在
  `service/gateway/gatewayclient`，因为调用方是 messages，不属于边缘服务二进制）。
- `pkg/gateway/delivery`、`pkg/gateway/contract.go`：已有共享契约。
- 其余共享能力继续复用现有 `pkg/`：`ctxuser`、`apperror`、`rpcerror`、
  `response`、`middleware`、`observability`、`presence`、`health`。

`pkg/` 仍然不允许反向 import `service/`（`verify-layout` 强制）。

## 6. 配置

### 6.1 ConfigMap `agents-im-etc`

新增两个 key，替换原来的 `gateway.yaml`：

- `api-gateway.yaml`：`Name/Host/Port(8080)`、`RoutesFile: /config/routes.yaml`、
  `Auth`、`Redis`、`SessionCache`、七个域的下游 RPC 客户端、`Telemetry`；
- `msg-gateway.yaml`：`Name/Host/Port(8084)`、`Auth`、`Redis`、`SessionCache`、
  `Presence`、`MsgRPC`、`GatewayWS`、`GatewayGRPC: 0.0.0.0:9101`、`Telemetry`。

`agents-im-routes` 只挂给 `api-gateway`；`msg-gateway` 不挂载、不读取。

### 6.2 messages 的 Gateway push target

`messages` 的下行客户端从 `gateway-headless:9101` 改为
**`msg-gateway-headless:9101`**（集群内完整 DNS：
`msg-gateway-headless.agents-im.svc.cluster.local:9101`）。同步更新：

- `deploy/k8s/etc/messages.yaml`
- `etc/messages.yaml`（本地默认 `127.0.0.1:9101`）
- `scripts/dev/etc/messages.yaml.tmpl`（`127.0.0.1:${GATEWAY_GRPC_PORT}`）

`gatewayclient` 的解析/广播逻辑不变：headless A 记录 → 每个实例一条 gRPC 长连 →
`BatchPushEvents` 广播，每个 msg-gateway 只投递本进程连接。

## 7. 契约不变项

- REST 路径、方法、请求/响应 DTO、`{code,message,data}` 包封、错误码完全不变；
- `routes.yaml` 的 route id / handler 名 / upstream 别名不变；
- `ws.v1` 二进制帧、命令集合、ACK error envelope 不变；
- WS close code `4001`（session replaced）/ `4002`（session invalid）不变；
- JWT claim 注入（`user_id` / `public_user_id` / `session_id` / `device_type`）不变；
- Redis key（presence / session）与 TTL 语义不变；
- push proto `gateway.v1` 与 `BatchPushOneMsg` / `BatchPushEvents` 语义不变。

## 8. 迁移步骤

1. **构建两个镜像**：`api-gateway`、`msg-gateway`（Dockerfile 仍按
   `scripts/services.json` 的 `package` 单服务构建，单 Go module 不变）。
2. **准备配置**：确保 `agents-im-etc` 含 `api-gateway.yaml` / `msg-gateway.yaml`，
   `agents-im-routes` 不变；确认 `messages.yaml` 的 `Gateway.Target` 指向
   `msg-gateway-headless`。
3. **先删旧入口再起新进程**：旧的 `gateway` Deployment/Service 使用 hostNetwork，
   会占住节点上的 8080/8084/9101。`scripts/deploy-k3s.sh` 的
   `cleanup_obsolete_resources` 会先删除 `deployment/gateway`、
   `service/gateway`、`service/gateway-headless`，再 apply 新清单。
4. **按依赖顺序滚动**：provider RPC → auth → 其余应用。
   `msg-gateway` 与 `api-gateway` 属于应用波次；`messages` 启动时对
   `msg-gateway-headless` 有 30×2s 的重试等待，短暂 NXDOMAIN 不会 crashloop。
5. **验证**：
   - `kubectl kustomize deploy/k8s` 同时包含 `api-gateway`、`msg-gateway`，
     且 `/ws` backend 为 `msg-gateway:8084`；
   - `api-gateway` 的 `/healthz`、`/readyz` 200；
   - `msg-gateway` 的 `/healthz`、`/readyz` 200；
   - 浏览器 `wss://<host>/ws?token=...` 握手成功，heartbeat 正常；
   - 发一条消息，在线端收到 `message_received`，离线端可 pull 补齐；
   - messages 日志无 `gateway push client not ready` 持续刷屏。

## 9. 回滚

拆分是部署形态变化，代码契约未变，回滚不需要数据库迁移：

1. 重新部署旧的合并版 `gateway` 镜像与清单（Deployment `gateway`、Service
   `gateway` / `gateway-headless`、`deploy/k8s/etc/gateway.yaml`）；
2. 把 ingress 的 `/ws` 与其余 API 路径改回 `gateway`（8084 / 8080）；
3. 把 `messages` 的 `Gateway.Target` 改回 `gateway-headless:9101`；
4. 删除 `api-gateway` / `msg-gateway` Deployment 与 Service（hostNetwork 端口需要释放）。

由于 `api-gateway` 与 `msg-gateway` 共享同一 Redis 会话键与 JWT 配置，回滚过程中
登录态不需要迁移；旧进程接管后，jti 校验结果一致。

## 10. 测试与验收

```bash
go build ./...
go test ./... -count=1
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/tmp/kustomize.yaml
```

新增的拆分边界测试：

- `service/api-gateway/internal/config`：api-gateway 配置必须能加载，且不得出现
  `WSPort` / `Presence` / `GatewayWS` / `GatewayGRPC` / `MsgRPC` 字段；
- `service/msg-gateway/internal/config`：msg-gateway 配置必须能加载，且不得出现
  REST 域字段 / `RoutesFile`；
- `service/api-gateway/gateway_routes_test.go`：路由表仍从
  `deploy/k8s/etc/routes.yaml` 加载，且与 `deploy/k8s/routes.yaml` 完全一致。

## 11. 风险与未做项

- **单节点 + hostNetwork**：`api-gateway` 进程本身无状态，但当前清单沿用
  `hostNetwork: true`，单节点只能跑一个 8080 副本。要提高副本数需多节点，
  或把 `api-gateway` 改为 pod network（Service/Ingress 不需要改）。
- **msg-gateway 仍单实例**：连接注册表在进程内，扩副本需要跨实例连接路由
  （与拆分前一致，不在本任务范围）。
- **滚动重启会断开 WS**：`msg-gateway` Recreate 期间现有 WS 连接断开，客户端
  走既有的 reconnect sync（`get_conversation_seqs` / `pull_messages`）补齐。
- **历史文档**：部分早期设计文档仍按合并版 gateway / 更早的 apigateway、
  msggateway 描述，属于历史记录；以本文和新目录为准。
