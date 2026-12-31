# 适配器层框架选型调研

> 状态：Draft（调研结论，待评审）
> 调研截止：**2026-11-30**
> 基线 commit：`ba163b1d`；分支 `refactor/claude/issue-704-adapter-research`；worktree `/tmp/wt-adapter-research`
> 性质：纯调研。未改 `go.mod`、未改业务代码、未部署、未 push。
> 关联：issue #704（按 DDD 收敛）；Phase 1 messages 进行中

## 目录

- [0. 结论速览（TL;DR）](#0-结论速览tldr)
- [1. 背景、目标与非目标](#1-背景目标与非目标)
- [2. 现状与约束（基于 ba163b1d 实测）](#2-现状与约束基于-ba163b1d-实测)
- [3. 候选与版本（截至 2026-11-30）](#3-候选与版本截至-2026-11-30)
- [4. 候选对比矩阵](#4-候选对比矩阵)
- [5. 关键差异说明](#5-关键差异说明)
- [6. 必答问题](#6-必答问题)
- [7. 三种方案对比](#7-三种方案对比)
- [8. 推荐方案](#8-推荐方案)
- [9. 迁移路径（分阶段、可回滚、可灰度）](#9-迁移路径分阶段可回滚可灰度)
- [10. 风险与未验证项](#10-风险与未验证项)
- [11. 参考资料](#11-参考资料)
- [附录 A：版本与日期（截至 2026-11-30）](#附录-a版本与日期截至-2026-11-30)
- [附录 B：本仓库实测数据与命令](#附录-b本仓库实测数据与命令)
- [附录 C：一句话结论（给决策者）](#附录-c一句话结论给决策者)

---

## 0. 结论速览（TL;DR）

| 必答问题 | 结论 |
|---|---|
| go-zero 是否真的“不适合 DDD”？ | **不是硬约束，但默认路径确实反 DDD。** `rest`/`zrpc` 本身只是 transport；问题出在 goctl 的 `handler → logic → model` 分层：业务写在 `logic`，`logic` 结构体嵌入 `logx.Logger` 并持有 `*svc.ServiceContext`，没有 domain/repository 概念。换 transport 框架不会自动修复这一点。 |
| 保留 go-zero 只做 transport，domain 能干净吗？ | **能，但要主动对抗生成器。** 只要 `domain` 零框架依赖、`application` 只依赖自己定义的 port 接口、把 `logic` 降级为 `interfaces` 里的薄适配，go-zero 类型可以完全不进 domain/application。代价是长期和 goctl 模板拔河。 |
| 换的话推荐什么组合？ | **`net/http`（保留现有 YAML 路由表）+ `grpc-go` + 自研薄中间件 + OTel + `log/slog`**；`chi` 可选，仅当需要通用路由器时。**不推荐** fiber / goframe / kratos（对本仓库现状而言）。 |
| 先 gateway 还是先内部 RPC？ | **transport 层面：先内部 RPC（zrpc → grpc-go），后 gateway（rest/httpx → stdlib）。** 但两者都应排在 messages 的 `domain/application` 拆分之后，避免同一批文件三方冲突。 |
| 换框架能带来多少性能收益？ | **net/http 系之间约 4%；Fiber 在纯 JSON 微基准高约 21%，但牺牲 HTTP/2 与 net/http 兼容。** 按本仓库“每请求 1 次 gRPC + protojson 转码”的画像，预期端到端收益 **0–3%**，不值得为性能换。真正立竿见影的是构建标签：gateway 二进制 **63MB → 26MB（-59%）**、包依赖 **1089 → 642**，只需 `-tags no_k8s`。 |

### 推荐的三档方案

| 方案 | 范围 | 工作量（估） | 风险 | 收益 | 建议 |
|---|---|---|---|---|---|
| **A. 保持现状** | 不动 transport | 0 | 低 | 0（性能无变化） | 仅作为回退基线；必须同时做 DDD 包拆分，否则 domain 永远不干净 |
| **B. 只换 gateway** | `rest/httpx/pathvar` → stdlib；gateway 的 zrpc client → grpc-go | 1.5–2.5 周 | 中 | 边缘层去框架、绑定/错误显式化、依赖显著下降 | ✅ **推荐作为 gateway 阶段的形态**（顺序见 §9：先内部 RPC） |
| **C. 全换** | B + 5 个 RPC 服务的 zrpc → grpc-go；logx → slog；config 去 go-zero | 4–6 周 | 中高 | 完全去 go-zero、单一栈、依赖面最小 | ⚠️ **按服务分阶段做，不要一次性切换** |

> 注意：上表是“**范围**”选择，不是“**顺序**”。推荐顺序见 §9：先内部 RPC，再 gateway（理由见 Q4）。

---

## 1. 背景、目标与非目标

### 1.1 背景

仓库正按 DDD 重构（Phase 1 messages 进行中）。目标依赖方向是：

```
interfaces (入站适配)  ──▶  application (用例)  ──▶  domain (模型/规则)
        │                        │
        └── 依赖注入 ────────────┘
infrastructure (出站适配) ──▶ 实现 application/domain 定义的 port
```

框架只应出现在 `interfaces` 与 `infrastructure`。当前 transport 全部基于 go-zero：

- gateway：HTTP（52 条路由）+ WebSocket（8084）+ 内部下行 push gRPC（9101），一个进程三张面；
- 内部服务：identity / social / messages / resource / admin，gRPC（go-zero zrpc）；
- 已用 protobuf（`protoc-gen-go` / `protoc-gen-go-grpc`）、go-zero 的 breaker/telemetry/tracing、Redis、Postgres；
- 部署：2C4G 单机 k8s，所有服务 `replicas: 1`、`hostNetwork: true`；TLS 由 Traefik 终止；服务间明文 gRPC。

### 1.2 目标

回答四个问题，并给出可执行路径：

1. 是否需要换 transport 框架？
2. 换什么？
3. 怎么换（顺序、灰度、回滚）？
4. 换框架到底能带来多少收益（尤其是性能）？

### 1.3 非目标

- 不在本任务里改 `go.mod`、不改业务代码、不跑长时间 benchmark、不部署。
- 不重新设计 HTTP/WS 契约（52 条路由、`{code,message,data}` 包封、snake_case 字段保持不变）。
- 不评估前端、数据库、消息队列选型。
- 不评估 agent 域（已删除）。

### 1.4 调研方法与数据口径

| 数据 | 来源 | 采集日期 |
|---|---|---|
| 版本号 | GitHub Releases API + `proxy.golang.org/<module>/@latest` 交叉核对 | 2026-11-30 |
| Star / 最近 push | GitHub REST API `GET /repos/{owner}/{repo}` | 2026-11-30 |
| 依赖包数 / 二进制大小 | 本 worktree 内 `go list -deps`、`go build` 实测 | 2026-11-30 |
| 框架能力 | 官方文档（go-zero.dev、go-kratos.dev、echo.labstack.com、docs.gofiber.io、huma.rocks、connectrpc.com） | 2026-11-30 |
| 性能 | 公开 benchmark（见 §11），**非**本机压测 | 2026-11-30 |

> 网络说明：GitHub API 与 `raw.githubusercontent.com` 偶发超时/失败，已重试并优先改用官方文档页；个别事实（如 GoFrame 的 HTTP/2 支持）标注为“未验证”，不做推断。

---

## 2. 现状与约束（基于 `ba163b1d` 实测）

### 2.1 部署拓扑

| 单元 | 端口 | 副本 | 资源 limit（CPU/Mem） | 说明 |
|---|---|---|---|---|
| gateway | 8080 HTTP / 8084 WS / 9101 push gRPC | 1 | 500m / 512Mi | `hostNetwork`，`GOGC=200` |
| identity | 9090 | 1 | 300m / 256Mi | user.v1 + auth.v1 同进程 |
| social | 9092 | 1 | 300m / 256Mi | friends.v1 + groups.v1 同进程 |
| messages | 9098 | 1（必须） | 300m / 256Mi | 进程内投递管道 |
| resource | 9096 | 1 | 300m / 256Mi | media.v1 + mail.v1 |
| admin | 9097 | 1 | 300m / 256Mi | 只读聚合 |
| web | 80 | 1 | — | nginx |

关键约束：

- **单机、单副本、hostNetwork**：同一节点上不能起两个监听同一端口的实例；“灰度”必须换端口或用 Traefik 权重。
- **2C4G**：同时跑新旧两套 gateway（各 512Mi）+ 全部服务，容量余量有限，灰度窗口需要限时。
- **TLS 在 Traefik 终止**：origin 只跑 HTTP/1.1 + 明文 gRPC，**边缘不需要 HTTP/2**；但内部 gRPC 依赖 HTTP/2（prior knowledge）。
- **WS 长连接**：gateway 需要连接排空与 jti 会话一致性，迁移时不能简单滚动重启。

### 2.2 代码结构（实测）

| 目录 | Go 文件 | LOC | 测试 LOC |
|---|---:|---:|---:|
| `service/gateway` | 180 | 17,819 | 5,727 |
| `service/msg` | 59 | 12,502 | 6,079 |
| `service/identity` | 56 | 4,615 | 1,172 |
| `service/social` | 44 | 2,982 | 522 |
| `service/resource` | 34 | 3,268 | 912 |
| `service/admin` | 23 | 2,348 | 306 |
| `pkg` | 51 | 7,568 | 1,617 |

goctl 生成/约定层规模：

- `logic/`：**157** 个文件（约 9.6k LOC）；
- `handler/`：**50** 个非测试文件；路由表 52 条中 **50 条是 `kind: handler`**（其中 3 条探针是 gateway.go 里的内联 handler），**2 条是 `kind: rpc`**；
- `svc/service_context.go`：**14** 个；
- `Code generated by goctl` 标记文件：**35** 个（含 9 个 `*client` 目录）。

路由与配置：

- HTTP 路由表 `deploy/k8s/routes.yaml`：**52 条**（**50 条 `kind: handler`** + **2 条 `kind: rpc`**）；
- 热加载：fsnotify + 1s debounce + 原子替换；启动失败 fail-fast；
- WS：独立 `http.Server` + `http.ServeMux`（`/ws`、`/internal/delivery/*`、`/internal/presence/*`、探针），`gorilla/websocket`；
- push gRPC：`grpc.NewServer` + 自定义 unary interceptor。

### 2.3 go-zero 的实际耦合面

按 import 统计（文件数，含测试）：

| go-zero 包 | 文件数 | 主要用途 | 迁移难度 |
|---|---:|---|---|
| `core/logx` | 115 | `logx.WithContext(ctx)`、`logx.Logger` 嵌入 logic | 中（面广但机械） |
| `rest/httpx` | 58 | `Parse` 49 次、`OkJsonCtx` 48 次、`ErrorCtx` 108 次、`SetErrorHandlerCtx` 5 次 | 中（需自建 binder） |
| `core/stores/sqlx` | 54 | model 层（`sqlx.SqlConn` / `sqlx.Session`） | 中（数据层，可保留） |
| `zrpc` | 45 | `RpcClientConf` 45、`RpcServerConf` 14、`NewClient` 22、`MustNewServer` 5 | 低-中（面窄） |
| `core/conf` | 12 | `conf.MustLoad` + `UseEnv` | 中（yaml tag 语义） |
| `rest` | 8 | `rest.RestConf`、`rest.Middleware` | 低 |
| `rest/pathvar` | 5 | `WithVars` / `Vars` | 极低 |
| `core/service` | 5 | `service.DevMode` / `TestMode` | 极低 |

### 2.4 六个关键发现（决定了后面的所有结论）

**发现 1：gateway 运行时根本没用 go-zero 的 `rest.Server`。**

`service/gateway/gateway.go` 里是：

```go
apiServer := &http.Server{
    Addr:              fmt.Sprintf("%s:%d", c.Host, c.Port),
    Handler:           observability.TraceMiddleware(routeManager),
    ReadHeaderTimeout: 5 * time.Second,
}
```

全仓库没有 `rest.MustNewServer` / `rest.NewServer`。`rest.RestConf` 只被当作配置结构体（Host/Port），`rest.Middleware` 只被当作一个函数类型别名。**也就是说 gateway 从运行时看已经是一个 net/http 应用**，go-zero 只剩 `httpx`（解析/错误/响应）、`pathvar`（路径参数）、`conf`（配置）和 `zrpc`（下游客户端）。

**发现 2：路由表是自研的，只借了 go-zero 两个小函数。**

`service/gateway/internal/routes`（约 3.0k LOC）自己实现了：路径分段匹配、`:param`、静态段优先、405、鉴权/角色/限流/超时、HTTP→gRPC 的 protojson 转码、热加载。对外只依赖：

- `pathvar.WithVars` / `pathvar.Vars`（5 个文件，含测试）；
- `httpx.ErrorCtx`（错误渲染）。

**发现 3：WS 必须独立 `http.Server`，不是随手写的。**

go-zero `rest` 会按 `Timeout` 推导 `http.Server.WriteTimeout = 1.1 × Timeout`（`rest/engine.go` 的 `withNetworkTimeout`），长连接会被写超时打断；`rest` 包也没有 WebSocket helper。因此本仓库把 WS 放在 8084 的裸 `http.Server` 上——这是正确设计，迁移时不要试图“合并回框架”。

**发现 4：zrpc 把 etcd 和 k8s client-go 带进了每一个二进制。**

```text
go list -deps ./service/gateway        → 1089 个包（含标准库）
go list -deps go-zero/zrpc             →  991
go list -deps google.golang.org/grpc   →  304
go list -deps go-zero/rest             →  491
go list -deps go-zero/core/logx        →  138
```

`go mod why go.etcd.io/etcd/client/v3` 的链路是：`pkg/config` → `zrpc` → `core/discov` → etcd。更严重的是二进制：

| 构建 | 大小（linux/amd64, `-s -w`） | 说明 |
|---|---:|---|
| 现状（默认 tags） | **63 MB** | 含 k8s discovery |
| `-tags no_k8s` | **26 MB** | 不含 client-go，etcd client 仍在 |

`no_k8s` 后依赖包数 **1089 → 642**，k8s/etcd 相关包 **417 → 13**。go-zero 官方 FAQ 说 `no_k8s` 可减 20MB+，实测减了 37MB——因为本仓库没有任何 k8s/etcd 服务发现（全部用 `Target`/`Endpoints` 直连）。

**发现 5：真正的 DDD 泄漏不在 transport，在 `logic` 和 `model`。**

```go
// service/messages/internal/logic/send_message_logic.go
type SendMessageLogic struct {
    ctx    context.Context
    svcCtx *svc.ServiceContext   // 服务定位器：model + 所有下游 client + 缓存
    logx.Logger                  // 框架日志类型嵌入业务结构体
}
```

```go
// service/messages/internal/logic/message_rules.go  ← 号称“领域规则”
import (
    "github.com/wujunhui99/agents_im/service/messages/internal/model"
)
```

```go
// service/messages/internal/model/message_enums.go  ← 领域常量
import "github.com/jackc/pgx/v5/pgconn"   // 驱动错误判定进了“领域”文件
```

也就是说：**即便把 transport 换成最干净的库，`application` 仍然会通过 `model` 间接依赖 sqlx/pgx，`logic` 仍然拿得到整个容器和 logx。** 这是换框架解决不了的部分。

**发现 6：CI 本身在强制 goctl 分层，DDD 拆分要先改 lint。**

`scripts/verify/verify-gozero-boundaries.sh` 当前会：

- 要求每个 rpc 服务存在 `internal/{server,logic,svc}` 目录（`check_rpc_scaffold`）；
- 要求 rpc `logic` 通过 `svcCtx.<Marker>` 拿依赖（`rpc_logic_markers`）；
- 禁止 api 层直连数据访问。

这意味着：**任何把 `logic` 改成 `application`、把 `svc` 拆成构造注入的 DDD 重构，都会先撞上 CI。** 迁移 Phase 0 必须同步调整这个脚本，否则“domain 干净”与“CI 绿”不可兼得。这也是“go-zero 默认路径反 DDD”的最硬证据——它不只影响代码风格，还固化进了流水线。

### 2.5 约束清单（影响方案可行性）

1. 本次不改 `go.mod`；任何依赖版本结论只作为建议。
2. 不跑长时间 benchmark；性能结论必须引用公开数据并标注口径。
3. 52 条路由的 HTTP 契约（字段命名、包封、错误码、trace header）必须逐字节兼容。
4. WS 连接有状态（presence、jti），迁移必须支持排空。
5. 单机单副本 + hostNetwork：不能简单“起两份”。
6. gateway 500m CPU / 512Mi；任何“全量双跑”方案都要先确认节点余量。
7. 现有测试是主要安全网：gateway 5.7k 测试 LOC、messages 6.1k 测试 LOC。

---

## 3. 候选与版本（截至 2026-11-30）

> 说明：任务描述里假设的是 gin v1.10.x / echo v4 / kratos v2.x，**实际已推进**：gin 到 v1.12、echo 到 v5、kratos 到 v3。下表是实际查到的最新稳定版。

| 项目 | 最新 tag | 发布日期 | Stars | HTTP 引擎 | 维护状态 | 备注 |
|---|---|---|---:|---|---|---|
| gin | **v1.12.0** | 2026-02-28 | 89,641 | net/http | 活跃（push 2026-11-28） | 最低 Go 1.24 |
| echo | **v5.4.7**（v4 最新 v4.16.6） | 2026-11-20 | 32,861 | net/http | 活跃 | v5 需 Go 1.25+；v4 仅修 bug 到 2026-12-31 |
| chi | **v5.5.0** | 2026-10-14 | 23,214 | net/http | 活跃（节奏慢） | 纯 `http.Handler` 路由器 |
| fiber | **v3.7.0** | 2026-11-09 | 40,365 | fasthttp | 活跃 | 无 HTTP/2 |
| goframe | **v2.10.6** | 2026-11-27 | 13,320 | net/http（ghttp） | 活跃 | 全家桶 |
| kratos | **v3.0.0** | 2026-06-26 | 26,049 | net/http + grpc-go | 活跃 | module path `/v3`，Go 1.25 |
| go-zero | **v1.11.0**（本仓库 pin **v1.10.1**） | 2026-11-15 | 33,451 | net/http + grpc-go | 活跃（push 2026-11-29） | v1.11 需 Go 1.25 |
| grpc-go | **v1.85.0** | 2026-10-27 | 23,135 | — | 活跃（push 2026-11-30） | 内部 RPC 的基线 |
| huma（附加） | **v2.41.0** | 2026-11-17 | 4,572 | 多路由器 | 活跃 | OpenAPI 3.1 优先 |
| connect-go（附加） | **v2.0.2** | 2026-10-21 | 4,166 | net/http | 活跃 | Connect/gRPC/gRPC-Web 同端口 |
| gorilla/websocket（现状） | **v1.5.3** | 2024-06-14 | 24,888 | — | **低活动**（最后 push 2025-03-19） | 本仓库用 pseudo-version `v1.5.4-0.20250319…` |
| coder/websocket（备选） | **v1.8.15** | 2026-06-15 | 5,597 | — | 活跃（push 2026-11-25） | `context` 友好、零依赖 |

补充：

- 本仓库 Go 指令是 `go 1.25.0`（本机工具链 go1.26.4），上表所有候选都兼容。
- go-zero v1.11.0 的 security/behavior changes 与本仓库基本无关（我们没有用它的 RPC auth、CORS、file server），但升级仍需单独分支验证。
- Echo v5 与 Kratos v3 都是**新大版本**：API 与生态仍在收敛，选它们等于同时承担“框架迁移 + 大版本早期风险”。

---

## 4. 候选对比矩阵

图例：✅ 好 / 适合；⚠️ 可用但有代价；❌ 不适用或明显不适合；“—”表示非其职责。

### 4.1 总矩阵

| 维度 | gin | echo | chi | fiber | goframe | kratos | go-zero | stdlib + grpc-go |
|---|---|---|---|---|---|---|---|---|
| **1 DDD 适配性** | ⚠️ 中：`*gin.Context` 只在 handler，可接受 | ⚠️ 中：`echo.Context` + 集中错误处理，边界清晰 | ✅ 高：handler 就是 `http.HandlerFunc`，零新类型 | ⚠️ 中低：`fiber.Ctx` + fasthttp 类型 | ❌ 低：自有 api/controller/service/logic/model/dao 分层 | ✅ 高：biz/data/service + wire，明确面向 DDD | ⚠️ 中低：`logic` 默认承载业务并嵌入 logx | ✅ 最高：domain/application 可零框架 |
| **2 HTTP 能力** | ✅ 路由/分组/参数/中间件；HTTP/2（net/http）；SSE；WS 用 gorilla | ✅ 同上；错误返回 + 集中 handler；SSE；WS 用 gorilla | ✅ 原生 net/http；HTTP/2；SSE；WS 用 gorilla/coder | ⚠️ fasthttp：**无 HTTP/2**；SSE 可；WS 走 contrib（fasthttp 分支） | ✅ 功能全（路由/分组/HTTPS/rewrite）；HTTP/2 未验证 | ✅ 生成式 HTTP；server-stream→SSE，bidi→WS；HTTP/2 | ✅ rest 路由/分组/中间件/SSE；**无 WS helper** | ✅ ServeMux（1.22 模式）/h2c（1.24 Protocols）/SSE；WS 用 gorilla/coder |
| **3 gRPC 能力** | — | — | — | — | ⚠️ `contrib/rpc/grpcx` 包装 grpc-go | ✅ grpc-go + 统一 middleware | ✅ zrpc（grpc-go 封装，内置 breaker/trace/metrics/p2c） | ✅ grpc-go 原生 |
| **4 性能（公开数据）** | ✅ 路由第一梯队 | ✅ 与 gin 同级 | ⚠️ 路由 alloc 多，但绝对差 <0.1ms/请求 | ✅ 纯 HTTP 最高（+21%），但跨栈不可直接比 | ⚠️ 中：net/http + 自有路由，无公开可信对比 | ⚠️ 中：net/http + gorilla/mux，无公开可信对比 | ⚠️ 中：net/http + timeout/log/maxbytes handler，无公开可信对比 | ✅ 高（≈gin/echo） |
| **5 生态/维护** | ✅ 最大 | ✅ 大 | ✅ 中 | ✅ 大 | ⚠️ 国内为主 | ✅ 大 | ✅ 大 | ✅ 标准库 + grpc-go |
| **6 迁移成本（本仓库）** | 中（50 handler + binder） | 中（同上，错误模型更省） | **低**（handler 签名不变） | 高（HTTP 层重写） | 极高（换全套写法） | 极高（proto-first + wire + 丢路由表） | 0（现状） | 中（自建 plumbing，已有大半） |
| **7 可拆卸性** | 中 | 中 | ✅ 高（纯路由器） | ❌ 低 | ❌ 低 | ⚠️ 低-中（wire/config/registry） | ⚠️ 中（svc/logx/codegen） | ✅ 最高 |
| **8 主要风险** | 低 | 中低（v5 太新） | 低 | **高**（无 HTTP/2、无 net/http 中间件、零拷贝陷阱） | 中高（锁死全家桶） | 中（v3 太新 + 重写） | 中（依赖重、codegen 反 DDD） | 低（plumbing 自担） |

### 4.2 逐候选结论

#### gin v1.12.0 — 能力均衡，但不是本仓库的最优解

- **HTTP**：Radix 路由、分组、`:param`、`c.ShouldBindJSON`、中间件链齐全；`Engine` 实现 `http.Handler`，可挂在现有 server 上；HTTP/2 由 net/http 提供（TLS）；SSE 用 `c.Stream`；WS 用 gorilla（`c.Writer` 支持 Hijack）。
- **gRPC**：不做；需要另起 grpc-go server。
- **DDD**：`*gin.Context` 只出现在 handler 层即可，不会强制进 application；但 handler 签名从 `func(w,r)` 变成 `func(c)`，50 个 handler 都要改。
- **迁移**：binder 用 gin 的 tag（`binding:"required"`），与现有 `optional` 语义不同；错误渲染要接 `apperror`；中间件要适配 `gin.HandlerFunc`。
- **结论**：如果团队想要“开箱即用的绑定/校验 + 最大生态”，gin 合理；但对本仓库，收益主要是“少写 binder”，代价是引入一个新的 Context 类型和一套 tag 语义。**可选，不推荐优先。**

#### echo v5.4.7 — 错误模型最贴合，但 v5 太新

- **HTTP**：与 gin 同级；handler 返回 `error`，由 `HTTPErrorHandler` 统一映射——这与本仓库 `apperror` + `response.Envelope` 的模式天然契合；HTTP/2、SSE、WS（gorilla）都支持。
- **gRPC**：不做。
- **DDD**：`echo.Context` 只在 handler；集中错误处理让“domain error → HTTP status”的翻译只发生在一个地方，边界最干净。
- **迁移**：与 gin 类似的工作量；但 v5 是 2026 年新大版本，部分中间件/第三方适配可能仍以 v4 为主；v4 只修 bug 到 2026-12-31。
- **结论**：**如果一定要选一个“有 Context 的框架”，echo 比 gin 更贴合本仓库的错误模型**；但 v5 的生态成熟度是实打实的风险。当前不建议。

#### chi v5.5.0 — 唯一“零新增类型”的路由器

- **HTTP**：`chi.Router` 就是 `http.Handler`；中间件是标准 `func(http.Handler) http.Handler`；路径参数 `chi.URLParam` 或 `r.PathValue`；HTTP/2、SSE、WS 全部走 net/http 原生路径。
- **gRPC**：不做。
- **DDD**：handler 保持 `func(w, r)`，**现有 `rest.Middleware`（`func(http.HandlerFunc) http.HandlerFunc`）可以一行适配**：

  ```go
  func adapt(mw func(http.HandlerFunc) http.HandlerFunc) func(http.Handler) http.Handler {
      return func(next http.Handler) http.Handler {
          return http.HandlerFunc(mw(next.ServeHTTP))
      }
  }
  ```

- **迁移**：概念成本最低；但**本仓库的路由已经由 YAML 路由表接管**，chi 的 router 实际用不上，只剩 `middleware` 包的便利（RequestID/RealIP/Recoverer/Timeout）。
- **结论**：**可选，不是必选。** 如果未来要恢复“代码注册路由”，chi 是唯一不引入新 Context 的选择。

#### fiber v3.7.0 — 性能最好，但代价与本仓库不兼容

- **HTTP**：fasthttp 引擎；路由/分组/中间件齐全，SSE 支持；**没有 HTTP/2**（fasthttp 官方 README 明确说 HTTP/2 支持仍在进行中）；`net/http` handler 需要 `adaptor` 转换，且会变慢。
- **gRPC**：不能在同一栈上服务 gRPC；必须另起 grpc-go。
- **WS**：用 `github.com/gofiber/contrib/v3/websocket`，底层是 `fasthttp/websocket`（gorilla 的 fasthttp 分支），与现有 gorilla 代码不是同一套 API。
- **风险（官方文档自己写的）**：Fiber 的零拷贝上下文值（header/query/params/body）如果被带到 handler 之外（典型场景：塞进 gRPC metadata），会因 buffer 复用而**在 HPACK 编码器里 panic**；官方建议 `utils.CopyString` 或 `Immutable`。对一个“HTTP → gRPC 网关”来说，这是高危陷阱。
- **结论**：**不推荐。** 纯 JSON 微基准 +21% 的收益，换来 HTTP/2 缺失、net/http 生态断裂、WS 换库、零拷贝陷阱，性价比为负。

#### goframe v2.10.6 — 全家桶，锁死最深

- **HTTP**：ghttp 功能丰富（路由、分组、HTTPS、rewrite、多实例）；handler 是 `func(r *ghttp.Request)`，与 net/http 风格不同。
- **gRPC**：`contrib/rpc/grpcx` 包装 grpc-go，可用但是另一套栈。
- **DDD**：GoFrame 有自己的工程规范（api/controller/service/logic/model/dao），采用它等于替换本仓库的目录与分层约定；`g.Server()`/`g.DB()`/`g.Cfg()` 的门面式全局单例与“显式依赖注入”的 DDD 目标相悖。
- **迁移**：最大；几乎所有 handler、配置、日志、ORM 都要重写。
- **结论**：**不推荐。** 没有任何 DDD 或性能上的净收益，只有锁定。

#### kratos v3.0.0 — 最“DDD 原生”，但等于重写

- **HTTP**：基于 net/http；路由来自 gorilla/mux；组/中间件齐全；v3 的 codegen 把 server-stream 映射成 **SSE**、client/bidi stream 映射成 **WebSocket**；HTTP/2 支持。
- **gRPC**：grpc-go；HTTP 与 gRPC 共用一套 `middleware.Middleware`；breaker/ratelimit/recovery/tracing 都有默认实现。
- **DDD**：官方 layout 就是 `internal/biz`（实体/用例/仓储接口）、`internal/data`（仓储实现）、`internal/service`（transport 适配）、`internal/server`，依赖指向 biz；Wire 做编译期 DI。**这是所有候选里与本项目目标最一致的。**
- **迁移**：代价极高——
  - 52 条路由要改成 `google.api.http` 注解 + `protoc-gen-go-http` 生成；
  - 现有 YAML 路由表、热加载、`kind: handler` 逃生口、`{code,message,data}` 包封、snake_case 字段都要重做或保留一层转码；
  - WS 要改成 proto bidi stream 或继续用独立 server；
  - 配置从 go-zero yaml 迁到 kratos config + Wire；
  - kratos v3 2026-06 才发布，contrib 生态仍在跟进。
- **结论**：**greenfield 项目的首选；本仓库现在换 = 把 DDD 重构和框架重写绑在一起，风险叠加。不推荐当前采用。**

#### go-zero v1.11.0（现状 v1.10.1）— 可留可拆，但不该继续扩张

- **HTTP**：rest 基于 net/http；路由/分组/中间件/SSE（`rest.WithSSE()`，v1.10 已有）；**没有 WS helper**；超时/最大 body/日志 handler 默认开启。
- **gRPC**：zrpc 是 grpc-go 的封装，内置 client/server 两侧的 trace/duration/prometheus/breaker/timeout，默认 balancer `p2c_ewma`，支持 etcd/k8s/direct 解析。
- **DDD**：官方文档明确 `handler → logic → model`，logic 就是业务逻辑所在地，没有 domain 概念。这不是“不能做 DDD”，而是“默认帮你生成反 DDD 的结构”。
- **迁移**：N/A（现状）。
- **结论**：**可以保留作为 transport，但要做三件事**：(1) 开 `-tags no_k8s`；(2) 不再用 goctl 生成 logic 层承载业务；(3) 把 `zrpc.RpcClientConf` 从共享 `pkg/config` 里拿掉。长期看，zrpc 是依赖负担最重的一块。

#### 纯 net/http + grpc-go — 最朴素，也最贴合本仓库

- **HTTP**：Go 1.22+ `ServeMux` 支持方法匹配与 `{id}` 路径参数；Go 1.24+ `http.Server.Protocols` 支持 h2c（prior knowledge，不支持 `Upgrade: h2c`）；SSE 就是 `Flusher`；WS 用 gorilla/coder。
- **gRPC**：grpc-go 原生；拦截器即 `grpc.UnaryServerInterceptor` / `grpc.UnaryClientInterceptor`。
- **DDD**：transport 完全由自己掌握，handler 就是 `http.HandlerFunc`，domain/application 零框架。
- **迁移**：需要自建 binder、错误渲染、限流、超时、breaker——**但本仓库已经有大半**：`pkg/response` 是 net/http 原生、`pkg/apperror` 是纯 Go、路由表是自己的、`pkg/observability` 是 OTel 原生。
- **结论**：**推荐。** 不是“从零造轮子”，而是“把已经在用的轮子扶正”。

#### 附加：huma v2.41.0 / connect-go v2.0.2

| 项目 | 定位 | 对本案的价值 | 结论 |
|---|---|---|---|
| huma | OpenAPI 3.1 优先的 HTTP API 框架，router-agnostic（chi/gin/echo/fiber/stdlib 适配器） | 如果未来要给 52 条路由自动生成 OpenAPI/SDK，huma 是低侵入选择；但它只管 HTTP，不管 gRPC，且 handler 变成 `func(ctx, *Input) (*Output, error)` | 可选增强，不是 transport 替换 |
| connect-go | 用 protobuf 同时提供 Connect/gRPC/gRPC-Web，单端口、支持 h2c | 适合“浏览器直连 + gRPC 兼容”的场景；但会把 HTTP 契约变成 protojson（camelCase），与本仓库的 snake_case + envelope 不兼容 | 暂不采用；可作为未来 internal API 的备选 |

---

## 5. 关键差异说明

### 5.1 net/http vs fasthttp（为什么 Fiber 不适合这个仓库）

| 维度 | net/http（gin/echo/chi/go-zero/kratos/stdlib） | fasthttp（fiber） |
|---|---|---|
| 请求/响应类型 | `*http.Request` / `http.ResponseWriter` | `*fasthttp.RequestCtx`（复用对象） |
| HTTP/2 | 内置（TLS 自动；h2c 用 Go 1.24 `Protocols`） | **不支持**（官方 README：仍在进行中） |
| 中间件生态 | 全部 net/http 中间件可直接用 | 只能 fasthttp 生态；net/http 需 adaptor |
| 与 gRPC 共存 | 同栈/同端口（h2c）可行 | 必须另起 grpc-go |
| 零拷贝语义 | 无（值可安全逃逸） | 有（值逃逸会读到被复用的 buffer） |
| 典型事故 | — | 把 `c.Get("X")` 塞进 gRPC metadata → HPACK panic |
| 适用场景 | 通用后端、网关、需要 HTTP/2 与生态兼容 | 极致吞吐、响应小、上游已终止 HTTP/2 |

**结论**：本仓库是“HTTP → gRPC 网关 + WS 长连接 + Traefik 终止 TLS”，fasthttp 的唯一优势（省一次内存拷贝）被 gRPC 调用与 JSON 转码完全淹没，而兼容性代价是实打实的。

### 5.2 HTTP/2 与 h2c

- **边缘**：TLS 在 Traefik 终止，origin 是 HTTP/1.1；**边缘不需要 HTTP/2**。
- **内部**：gRPC 必须 HTTP/2（明文 prior knowledge），由 grpc-go 自己处理，与 HTTP 框架无关。
- 如果未来要让网关自身也接 h2c（例如内网直连、或 Traefik 用 h2c 回源）：
  - **Go 1.24+ stdlib**：`http.Server{Protocols: &http.Protocols{}}` + `SetUnencryptedHTTP2(true)`，支持 HTTP/1.1 与 h2c 同端口；
  - gin/echo/chi/go-zero/kratos 都基于 net/http，理论上都能吃到这个能力（需各自暴露 `http.Server` 配置）；
  - **fiber 不行**。
- 注意：Go 的 h2c 只支持 “prior knowledge”，**不支持** 已废弃的 `Upgrade: h2c` 头。

### 5.3 WebSocket 支持方式

| 框架 | WS 方式 | 与现有代码的兼容性 |
|---|---|---|
| 现状（stdlib + gorilla） | `http.Server` + `gorilla.Upgrader` | — |
| gin | gorilla + `c.Writer`（实现 Hijacker） | 需改 handler 签名 |
| echo | gorilla（官方 cookbook） | 需改 handler 签名 |
| chi | gorilla / coder，原生 `http.Handler` | **最低成本** |
| go-zero rest | **无 helper**；要么自己 Hijack，要么另起 server | 现状就是另起 server |
| kratos | v3 codegen 支持 bidi→WS；也可独立 server | 需 proto 改造 |
| fiber | `contrib/v3/websocket`（fasthttp/websocket） | **换库**，API 不同 |

补充风险：`gorilla/websocket` 最后一个 tag 是 2024-06，最后 commit 是 2025-03；本仓库用的是 2025-03 的 pseudo-version。它“稳定但低活动”。`coder/websocket` 活跃、零依赖、`context` 友好，是更现代的选择，但 `service/gateway/internal/ws` 包约 4.7k LOC（含测试，含连接管理、presence、心跳），迁移它本身就是一个独立项目。

### 5.4 gRPC 互操作与拦截器

| 能力 | go-zero zrpc | grpc-go 裸用 | kratos | goframe grpcx |
|---|---|---|---|---|
| 与现有 proto 兼容 | ✅（就是 grpc-go） | ✅ | ✅ | ✅ |
| unary/stream 拦截器 | ✅（内置 trace/metrics/breaker/timeout） | ✅（自己组装） | ✅（统一 middleware） | ✅ |
| 客户端负载均衡 | ✅ p2c_ewma + etcd/k8s/direct | ✅ round_robin/pick_first（需 service config） | ✅ p2c/wrr/random | ⚠️ 取决于 grpcx |
| 熔断 | ✅ 默认开 | ❌ 需自建（可用 `go-zero/core/breaker` 或 `sony/gobreaker`） | ✅ 内置 | ⚠️ |
| 超时 | ✅ 默认 2s | ✅ context | ✅ | ✅ |
| 重试 | ⚠️ 有限 | ✅ service config | ✅ | ⚠️ |

**结论**：换 grpc-go 的“隐形成本”是把 zrpc 默认送的 trace/metrics/breaker/timeout 重新组装一遍。对本仓库这不算大：`pkg/observability` 已经有 OTel 的 unary/stream 拦截器，只差 breaker 与统一 timeout。

### 5.5 中间件模型差异（迁移工作量的核心）

| 模型 | 框架 | 现有 `rest.Middleware` 适配成本 |
|---|---|---|
| `func(http.HandlerFunc) http.HandlerFunc` | 现状（go-zero） | 0 |
| `func(http.Handler) http.Handler` | chi / stdlib | **1 行包装** |
| `func(*gin.Context)` | gin | 每个中间件重写 |
| `func(echo.HandlerFunc) echo.HandlerFunc` | echo | 每个中间件重写 |
| `func(fiber.Ctx) error` | fiber | 每个中间件重写 |
| `middleware.Middleware`（kratos 自定义） | kratos | 每个中间件重写 |

本仓库的中间件很少（JWT/jti 鉴权、角色、限流、超时、trace），所以这不是决定性因素；但它解释了为什么 **chi/stdlib 的迁移成本显著低于 gin/echo**。

### 5.6 配置 / DI / 代码生成绑定度

| 框架 | 配置 | DI | 代码生成 | 绑定度 |
|---|---|---|---|---|
| 现状 go-zero | `conf.MustLoad` + `json:",default=..."` tag + env | `svc.ServiceContext`（服务定位器） | goctl（api/rpc/model） | 中高 |
| chi / stdlib | 自己选（yaml/env） | 构造函数注入 | 无 | **最低** |
| gin | 自己选 | 自己选 | 无（可选 swag） | 低 |
| echo | 自己选 | 自己选 | 无 | 低 |
| kratos | kratos config + proto | **Wire（编译期）** | protoc-gen-go-http / -errors | 高 |
| goframe | g.Cfg | `g` 门面 + 对象管理 | gf CLI（dao/model） | **最高** |
| fiber | 自己选 | 自己选 | 无 | 低（但 fasthttp 绑定） |

**对本仓库的含义**：`pkg/config` 里 `RPCConfig.MailRPC` 直接用了 `zrpc.RpcClientConf`——这是一个“共享层被框架类型污染”的典型。全换方案必须先把它换成自定义的 `RPCClientConfig`，否则“去 go-zero”永远差一口气。

---

## 6. 必答问题

### Q1. go-zero 是否真的“不适合 DDD”？

**不是“框架能力”问题，是“默认路径”问题。**

拆开看：

1. `rest` / `zrpc` 是 transport，不进入 domain；这一点和 gin/echo/chi 没有本质区别。
2. 真正的反 DDD 默认有三处：
   - **没有 domain 概念**：官方项目结构只有 handler/logic/model，logic 就是业务逻辑所在地；这天然导向“事务脚本 + 贫血模型”。
   - **`logic` 结构体嵌入 `logx.Logger`、持有 `*svc.ServiceContext`**：业务代码直接拿到框架日志和服务定位器，依赖方向是“业务 → 框架”。
   - **`model` 包同时装 sqlx 生成结构、领域常量、pgx 错误判定**：`message_rules.go` 只想用常量，却通过同一个 package 把 sqlx/pgx 拖进了“领域规则”。
3. 本仓库的代码正好落在这个默认路径上：157 个 logic 文件、`SendMessageLogic` 425 行、`message_rules.go` import `model`。

**所以**：go-zero 不是“不能做 DDD”，而是“用它就得逆着生成器走”。如果团队愿意把 `logic` 降级为 `interfaces` 的薄适配、把业务挪到 `application`/`domain`，go-zero 完全可以只做 transport。但这需要纪律，且每次 `goctl` 生成都在把你往回拉。

### Q2. 如果保留 go-zero 只做 transport，domain 能否保持干净？

**能。条件是四条硬约束：**

1. `domain/` 只 import 标准库；禁止 import `model`、`logx`、`zrpc`、`rest`。`pkg/apperror` 只有在保持纯 Go（不 import 任何框架/驱动）时才允许。
2. `application/` 只依赖 `domain` + 自己定义的 port 接口；**不持有 `*svc.ServiceContext`**，改为构造函数注入 3–5 个窄接口（repository、idgen、clock、publisher）。
3. `interfaces/`（handler/logic）只做：解析 → 调 application → 映射响应/错误；`logx` 只允许出现在这一层和 `infrastructure`。
4. `infrastructure/` 实现 port：sqlx/pgx、redis、下游 gRPC client 都关在这里；`model` 只被 infrastructure import。

**可行性证据（本仓库已有雏形）**：`message_rules.go` 已经不 import go-zero 了（只 import `model` + `apperror`）；`media_rules.go`、`user_rules.go`、`groups_rules.go` 也是同样思路。把 `model` 拆成 `domain`（纯类型/常量）+ `infrastructure/pg`（sqlx）就能让规则文件真正干净。

**代价**：goctl 生成的 `logic` 模板会持续产生“错误示范”；团队需要约定“logic 只写适配，业务进 application”，并在 review 里守住。长期看这是逆水行舟。

### Q3. 如果换，推荐组合是什么？

**推荐：`net/http`（保留现有 YAML 路由表）+ `grpc-go` + 自研薄中间件 + OTel + `log/slog`。**

理由：

1. **gateway 已经是 net/http 应用**（§2.4 发现 1），迁移不是“换框架”，是“删掉几个边缘依赖（`httpx`、`pathvar`、`rest`，以及可选的 `conf`）”：
   - `httpx.Parse` → 自建 binder。**注意**：`httpx.Parse` 的顺序是 path → form/query → header → JSON body（body 最后，因此同名字段 body 覆盖 path）；而 `routes/transcode.go` 的顺序是 body → query → path（path 覆盖）。两者语义相反，binder 必须对齐前者，不能直接复用转码器的合并顺序。
   - `httpx.ErrorCtx` / `OkJsonCtx` → `pkg/response`（已经是 net/http 原生；补一个 ~15 行的 `response.WriteError` 包装 `apperror.From` + `apperror.HTTPStatus` 即可）；
   - `pathvar` → `r.SetPathValue` + `r.PathValue`（Go 1.22+）；
   - `rest.Middleware` → 自定义 `type Middleware func(http.Handler) http.Handler`；现有鉴权中间件一行适配。
2. **路由表是自己的**，chi 的 router 用不上；而且 52 条里 50 条是 `kind: handler`（真实 Go handler），路由表的主要价值是“配置化启用 + 统一鉴权/限流/超时 + 热加载”，不是转码。所以 chi 只是“可选的路由器/中间件包”，不是必需。
3. **grpc-go 是内部服务的基线**：zrpc 本来就是它的封装；换成裸 grpc-go，proto 与 wire 契约完全不变。
4. **breaker 可以继续用 go-zero 的库**：`github.com/zeromicro/go-zero/core/breaker` 是独立包，不依赖 zrpc/etcd。这样“去框架”不等于“丢掉熔断”。
5. **日志用 `log/slog`**：Go 1.21+ 标准库，结构化、可挂 OTel handler；替换 `logx.WithContext(ctx)` 是机械工作（115 个文件，但大多是一行）。

**可选的 chi**：如果未来要恢复“代码注册路由”、或者想要 `middleware.RequestID/RealIP/Recoverer/Timeout` 这些现成件，再引入 chi；它不引入新 Context 类型，随时可删。

**不推荐组合**：
- gin/echo + grpc-go：多一个 Context 类型、多一套绑定/错误语义，收益只是“少写 binder”；对 52 条路由的仓库不划算。
- kratos：等于把路由表、WS、配置、DI 全部重写；适合新项目，不适合存量。
- goframe：锁定最深，且没有 DDD 净收益。
- fiber：性能收益抵不过兼容性代价。

### Q4. 迁移顺序：先 gateway 还是先内部 RPC？如何灰度？

**transport 层面：先内部 RPC，后 gateway。**

理由（按权重）：

1. **行为不变的确定性**：zrpc 本来就是 grpc-go 的封装，换 server 端后 proto/wire 完全不变；客户端可以先不动（zrpc client 可以正常调用裸 grpc-go server）。这是“零契约变更”的迁移。
2. **收益最大**：去掉 zrpc 能同时去掉 etcd client 和 `pkg/config` 里的 `zrpc.RpcClientConf`；配合 `no_k8s`，二进制和依赖面下降最明显。
3. **爆炸半径小**：内部服务没有公网流量，单服务灰度、单服务回滚都容易。
4. **gateway 更依赖它**：gateway 现在用 `zrpc.NewClient` + goctl `*client`；先把内部服务换成裸 grpc-go，gateway 侧再换 client 时就有“对端已经是标准 grpc-go”的确定性。
5. **gateway 的用户可见面更大**：52 条路由、请求绑定、错误包封、WS 都在这里；放后面可以用前面攒下的拦截器/配置基建。

**但有一个前置条件**：如果 messages 的 `domain/application` 拆分正在进行，**不要在同一个服务上同时做“DDD 包拆分 + transport 替换”**。两者都会大改 `logic` 文件，冲突成本高。建议顺序：

```
Phase 0  基线/契约测试
Phase A  messages 的 domain/application 拆分（进行中，不动 transport）
Phase B  内部 RPC：zrpc server → grpc-go（逐服务）
Phase C  gateway：rest/httpx/pathvar → stdlib
Phase D  清理：logx → slog、pkg/config 去 zrpc、删除 go-zero
```

**灰度方式（受单机单副本 + hostNetwork 约束）**：

内部 RPC：

1. 新二进制监听**备用端口**（如 identity 9090 → 9190），部署为 `identity-rpc-next`：**必须用独立 label + 独立 Service**，否则旧 Service 会把流量打到新 Pod 的 9090 上（hostNetwork 下端口不同即可共存）。
2. 选一个低风险调用方（如 admin）把 `AdminRPC.Endpoints` 指到 `nodeIP:9190`；观察 30 分钟错误率/p99。
3. 逐个调用方切换；全量后删除旧 Deployment。
4. **回滚**：把 ConfigMap 的 Endpoints 改回 9090，重启调用方；旧实例一直在。

gateway：

1. 新 gateway 监听 8090/8094/9111（避开 8080/8084/9101），部署为 `gateway-next`。
2. 新建 Service `gateway-next`（8090），用 Traefik `TraefikService` 做加权：1% → 10% → 50% → 100%。
3. WS：加权只影响**新连接**；老连接留在旧实例，等客户端重连自然迁移（或服务端主动发 close + 客户端重连）。需要观察连接数、presence TTL、jti 一致性。
4. **回滚**：权重改回 0；旧 Deployment 不动。
5. **容量提醒**：2C4G 上双 gateway（各 512Mi）+ 全部服务可能吃紧；建议灰度窗口限时，或先用 `X-Canary` header 只让内部流量打新实例，再放量。

### Q5. 换框架能带来多少性能收益？

**结论：net/http 系之间几乎没有；Fiber 的 +21% 不适用于本仓库；预期端到端收益 0–3%。**

公开数据（必须带口径）：

1. **路由层**（[Gin 官方 benchmark](https://gin-gonic.com/en/docs/benchmarks/)，2026-03-15，Apple M4 Pro，Go 1.25.8，203 条 GitHub API 路由）：

   | Router | ns/op | B/op | allocs/op |
   |---|---:|---:|---:|
   | Gin | 9,944 | 0 | 0 |
   | Echo | 11,072 | 0 | 0 |
   | Fiber | 109,148 | 0 | 0 |
   | Chi | 94,376 | 130,817 | 740 |

   > 这是“把 203 条路由各跑一遍”的总成本，不是单请求；Fiber 的数字含 fasthttp 每轮 Reset 的 harness 开销，官方自己标注“跨框架比较需谨慎”。

2. **服务层**（[社区实测](https://dev.to/rosgluk/go-web-frameworks-in-2026-nethttp-chi-gin-echo-fiber-compared-bm3)，2026-10，Intel Core Ultra 7 265，Go 1.27.1，每请求返回小 JSON，8 keep-alive workers）：

   | Stack | Requests/sec | Avg latency |
   |---|---:|---:|
   | Fiber（fasthttp） | 205,958 | 0.034 ms |
   | Echo | 169,826 | 0.042 ms |
   | Gin | 169,715 | 0.042 ms |
   | net/http ServeMux | 169,708 | 0.042 ms |
   | chi | 163,017 | 0.044 ms |

   > 四个 net/http 栈在 **4%** 以内；Fiber 领先 **约 21%**。这是 localhost 微基准，无 DB、无 TLS、无中间件。

3. **TechEmpower**（[仓库](https://github.com/TechEmpower/FrameworkBenchmarks)）：该项目已于 **2026-03-24 archived**（GitHub API `archived=true`），不再更新；Fiber 官网引用的 56 核 1,198 万 rps plaintext 与我们的 2C4G 场景无关。

**换算到本仓库**：

- gateway 每个请求的固定成本：路由（~10–100µs）+ 鉴权（Redis 或 L1 cache）+ 1 次 gRPC（0.3–3ms）+ protojson 编解码。
- 框架差异在 10–100µs 量级，占端到端 **<5%**；换成 Fiber 最多省几十 µs，但会丢掉 HTTP/2 和 net/http 兼容。
- 近期真正的性能收益来自 `GOGC=200`、会话 L1 缓存、批量写（见 `deploy/k8s/deployments.yaml` 与 `docs/qa/msg-write-optimization.md`），不是框架。

**唯一“立刻可量化”的收益不是性能，是体积/依赖**：

| 指标 | 现状 | `-tags no_k8s` | 变化 |
|---|---:|---:|---:|
| linux/amd64 二进制 | 63 MB | 26 MB | **-59%** |
| `go list -deps` 包数 | 1089 | 642 | **-41%** |
| k8s/etcd 相关包 | 417 | 13 | **-97%** |

> 这是构建参数改动，不需要换框架，也不需要改代码；建议作为独立的、可立即回滚的优化先做（不在本调研任务范围内实施）。

---

## 7. 三种方案对比

### 7.1 保持现状（A）

**做什么**：不换 transport；只做 DDD 包拆分；顺手加 `-tags no_k8s`。

| 项 | 评估 |
|---|---|
| 工作量 | DDD 拆分为主（157 个 logic 文件），transport 0 |
| 风险 | 低 |
| 收益 | 0 性能；domain 可以干净，但要长期对抗 goctl |
| 回滚 | 不需要 |
| 适合 | 团队人力紧张、近期以业务交付为主 |

**判断**：可以作为“短期不动 transport”的选择，但**不能作为“什么都不做”**——`logic`/`model` 的耦合不会自己消失。

### 7.2 只换 gateway（B）

**做什么**：`rest/httpx/pathvar` → stdlib；gateway 的 zrpc client → grpc-go；内部服务暂不动。

| 项 | 评估 |
|---|---|
| 工作量 | 1.5–2.5 周（binder + 50 handler + 中间件 + 灰度） |
| 风险 | 中（用户可见的绑定/错误语义） |
| 收益 | 边缘层去框架；依赖面下降；为全换铺路 |
| 回滚 | Traefik 权重归零，旧 gateway 一直在 |
| 适合 | 想先拿“边缘可控性”，且能接受一次 HTTP 契约回归测试 |

**判断**：**推荐作为 gateway 的迁移形态**；但整体 transport 顺序应先内部 RPC、后 gateway（理由见 Q4），且要排在 messages DDD 拆分之后。

### 7.3 全换（C）

**做什么**：B + 5 个 RPC 服务的 zrpc → grpc-go + logx → slog + `pkg/config` 去 zrpc + 删 go-zero。

| 项 | 评估 |
|---|---|
| 工作量 | 4–6 周（按服务拆分，可并行 2 人） |
| 风险 | 中高（拦截器/熔断/超时/配置语义都要重建） |
| 收益 | 完全去 go-zero；单一栈；依赖面最小；DDD 边界最清晰 |
| 回滚 | 按服务回滚镜像 + 端口；gateway 按权重回滚 |
| 适合 | 已经把 DDD 拆分做完、且愿意投入一个迭代做“技术底座收口” |

**判断**：**不建议一次性全换**；按 Phase B/C/D 分服务推进，每个服务独立验收/回滚。

---

## 8. 推荐方案

### 8.1 目标架构（包布局）

```text
service/messages/
├── domain/                    # 零框架依赖
│   ├── message.go             # 实体 / 值对象 / 不变量
│   ├── conversation.go
│   └── repository.go          # 仓储接口（port）
├── application/               # 用例编排
│   ├── send_message.go        # 只依赖 domain + 自己定义的窄接口
│   ├── pull_messages.go
│   └── ports.go               # IDGen / Clock / EventPublisher / Membership
├── infrastructure/            # 出站适配
│   ├── postgres/              # sqlx/pgx 实现 domain.Repository
│   ├── redis/
│   └── grpc/                  # 下游 identity/social client
└── interfaces/
    ├── grpc/                  # pb server → application（薄）
    └── http/                  # 如需
```

```text
service/gateway/
├── interfaces/
│   ├── http/                  # 路由表 + handler + binder + middleware
│   └── ws/                    # 现有 WS server
├── application/               # 仅跨域编排（少量）
└── infrastructure/            # grpc clients / redis session / presence
```

关键规则（建议写进 `AGENTS.md` 或 lint）：

- `domain/` 的 import 白名单：标准库 + `pkg/apperror`（保持纯 Go）。
- `application/` 禁止 import：`logx`、`zrpc`、`rest`、`httpx`、`sqlx`、`pb`（pb 类型只在 interfaces 出现，application 用自己的 DTO/命令对象）。
- `interfaces/` 的 handler 只允许：解析 → 调 application → 写响应；单文件 ≤ 80 行。
- `infrastructure/` 才允许 sqlx/pgx/redis/grpc client。

### 8.2 依赖选型（目标态）

| 层 | 选型 | 说明 |
|---|---|---|
| HTTP 入站 | `net/http` + 现有 YAML 路由表 | 不引路由器；如需要再加 chi |
| WS 入站 | `net/http` + `coder/websocket`（或继续 gorilla） | 新代码优先 coder；老代码不动 |
| gRPC 入站/出站 | `google.golang.org/grpc` | 拦截器：recover → trace → metrics → auth → breaker |
| 日志 | `log/slog` | 结构化；OTel handler 可选 |
| 追踪/指标 | `go.opentelemetry.io/otel`（现有） | 已经在用，不换 |
| 熔断 | `go-zero/core/breaker`（过渡）或 `sony/gobreaker` | 独立包，不绑 zrpc |
| 配置 | `gopkg.in/yaml.v3` + env | 现有 `etc/*.yaml` 格式可保持 |
| 校验 | 自建 tag（`optional` 语义）或 `go-playground/validator` | 与现有 DTO 兼容优先 |

### 8.3 明确不推荐

| 方案 | 不推荐理由 |
|---|---|
| fiber | 无 HTTP/2；net/http 生态断裂；WS 换库；零拷贝陷阱对“HTTP→gRPC 网关”高危 |
| goframe | 全家桶锁定；自有分层与 DDD 目标冲突；迁移成本最高 |
| kratos（当前） | 最 DDD 原生，但要求 proto-first + wire + 重写路由/WS/配置；与存量契约冲突，等于重写 |
| gin/echo（优先） | 多一个 Context 类型与绑定语义；对本仓库收益仅为“少写 binder” |
| 一次性全换 | 与 messages DDD 拆分叠加，冲突与回归风险不可控 |

### 8.4 决策记录（ADR 风格）

- **决策**：transport 目标态采用 `net/http + grpc-go + 自研薄中间件`；go-zero 逐步退出，不作为长期底座。
- **背景**：DDD 重构要求 domain/application 零框架；gateway 已经是 net/http 应用；zrpc 带来 etcd/k8s 依赖与 63MB 二进制。
- **备选**：gin、echo、chi、fiber、goframe、kratos、保持 go-zero。
- **理由**：最低锁定、最低迁移风险、与现有自研路由表/OTel/response 包天然契合；chi 保留为可选。
- **后果**：需要自建 binder/breaker/timeout 组合；短期多写约 300–500 行基础设施代码；长期依赖面最小。
- **复审条件**：如果团队决定引入 OpenAPI/SDK 生成，重新评估 huma；如果引入浏览器直连 gRPC，重新评估 connect-go。

---

## 9. 迁移路径（分阶段、可回滚、可灰度）

### Phase 0：基线与契约测试（2–3 天）

| 项 | 内容 |
|---|---|
| 目标 | 任何替换前，先能证明“行为没变” |
| 改动 | ① 为 52 条路由补 golden 测试（method/path/body → status/JSON，mock upstream）；② 为 5 个 RPC 服务补 grpc-go interop 测试（health + 关键方法）；③ 记录 p50/p99、CPU、内存基线；④ CI 加 `go list -deps` 预算检查；⑤ 调整 `scripts/verify/verify-gozero-boundaries.sh`：把“必须存在 `server/logic/svc`”改为“依赖方向正确”，否则 Phase A 无法落地 |
| 验收 | 52/52 路由 golden 通过；RPC interop 通过；基线数据入库 |
| 回滚 | 无（只加测试） |
| 工时 | 2–3 天 |

> 现有测试是安全网，但不够：gateway 的 5.7k 测试 LOC 集中在路由表、鉴权、WS 等模块，并未逐一锁定 52 条 handler 的请求解析语义（path/query/body 合并、必填校验）。

### Phase A：messages 的 domain/application 拆分（进行中，不动 transport）

| 项 | 内容 |
|---|---|
| 目标 | 让 domain/application 先干净，再谈换框架 |
| 改动 | ① `model` 拆为 `domain`（纯类型/常量）+ `infrastructure/postgres`（sqlx）；② `logic` → `application` 用例 + `interfaces/grpc` 薄适配；③ 构造函数注入窄接口，去掉 `*svc.ServiceContext`；④ `logx` 只留在 interfaces/infrastructure |
| 验收 | `domain` 的 import 白名单通过；`application` 无 go-zero import；messages 测试全绿 |
| 回滚 | 按 PR 回滚；不改 transport，风险低 |
| 工时 | 已有的 Phase 1 计划内 |

**注意**：这一步不要和 Phase B/C 并行改同一批文件。

### Phase B：内部 RPC，zrpc → grpc-go（逐服务，每个 1–2 天）

| 项 | 内容 |
|---|---|
| 目标 | 去掉 zrpc server；保留 zrpc client（第一阶段可不动） |
| 改动（每个服务） | ① `zrpc.MustNewServer(c.RpcServerConf, register)` → `grpc.NewServer(grpc.ChainUnaryInterceptor(...), grpc.ChainStreamInterceptor(...))`；② 补 recover/trace/metrics/breaker 拦截器（`pkg/observability` 已有 trace/error-log，补 recover/breaker）；③ 配置：`ListenOn`/`Timeout` 从 `RpcServerConf` 挪到自定义 `ServerConfig`（可先保留 `zrpc.RpcServerConf` 解析 yaml，减少改动）；④ graceful stop + reflection（dev/test） |
| 验收 | 现有 client（zrpc）无感调用；trace 连续；p99 不劣化 >5%；滚动重启无 5xx |
| 灰度 | 新端口（919x）+ 新 Service；一个调用方先切；观察 30 分钟；再全量 |
| 回滚 | 调用方 Endpoints 改回旧端口 |
| 工时 | 5 个服务 × 1–2 天 |

**关键技巧**：zrpc client 可以调用裸 grpc-go server（同一协议），所以 **Phase B 不需要同时改 22 个 client 调用点**；client 替换放 Phase D。

### Phase C：gateway，rest/httpx → stdlib（1.5–2.5 周）

| 项 | 内容 |
|---|---|
| 目标 | 去掉 `rest`/`httpx`/`pathvar`；gateway 运行时已经完全不用 go-zero |
| 改动 | ① 新增 `internal/http/bind`：按 `httpx.Parse` 的顺序（path → form/query → header → body）合并 + `optional` 语义；可参考 `routes/transcode.go` 的字段映射，但**不要复用它的合并顺序**；② `httpx.ErrorCtx` → 新增 `response.WriteError`（薄封装 `apperror.From` + `apperror.HTTPStatus`）；③ `httpx.OkJsonCtx` → `response.WriteOK`；④ `pathvar` → `r.SetPathValue` + `r.PathValue`；⑤ `rest.Middleware` → 自定义 `type Middleware func(http.Handler) http.Handler`；⑥ `rest.RestConf` → 自定义 `ServerConfig`（yaml tag 保持兼容）；⑦ 50 个 handler 机械替换 |
| 验收 | 52 条路由 golden 逐字节一致；错误包封/trace header 一致；限流/超时/405/404 行为一致；WS 不受影响 |
| 灰度 | `gateway-next`（8090/8094/9111）+ Traefik 加权 1%→10%→50%→100%；WS 只影响新连接 |
| 回滚 | Traefik 权重归零；旧 gateway 不动 |
| 工时 | 1.5–2.5 周 |

**风险点**：`httpx.Parse` 的“必填/可选”语义与合并顺序。实测其顺序为 **path → form/query → header → JSON body**（body 最后，同名字段 body 覆盖 path），与 `routes/transcode.go` 的 body→query→path **相反**。现有 DTO 只用 `optional`/`omitempty`，没有 `default/range/options`，所以 binder 只需实现“必填校验 + 四源按序合并”，约 200–300 行，但**必须用 golden 测试覆盖同名字段冲突**。

### Phase D：清理（1–2 周）

| 项 | 内容 |
|---|---|
| 目标 | 删除 go-zero 依赖 |
| 改动 | ① 22 个 `zrpc.NewClient` → `grpc.NewClient` + `*client` 重生成；② `pkg/config.RPCConfig` 去掉 `zrpc.RpcClientConf`；③ `logx` → `slog`（115 个文件，机械）；④ `core/conf` → yaml + env；⑤ `go.mod` 删除 go-zero；⑥ Dockerfile 去掉 `no_k8s` 需求（已无 k8s 依赖） |
| 验收 | `go list -deps` 无 `zeromicro/go-zero`；二进制 < 30MB；全部测试绿 |
| 回滚 | 按服务镜像回滚；这是最后一步，前置都已灰度验证 |
| 工时 | 1–2 周 |

### 9.5 里程碑与决策点

| 里程碑 | 决策 |
|---|---|
| Phase A 完成 | 是否继续 transport 迁移？如果 DDD 拆分已经让代码可维护，A 也可以停在这里 |
| Phase B 第 1 个服务完成 | 评估 grpc-go 拦截器是否够用；不够则引入 `go-grpc-middleware` 或自建 |
| Phase C 完成 | 评估是否需要 chi；如果路由表已经够用，不引入 |
| Phase D 前 | 确认 `logx` 的日志格式/脱敏（`pkg/observability/redact_log.go`）在 slog 下等价 |

---

## 10. 风险与未验证项

### 10.1 风险清单

| # | 风险 | 影响 | 缓解 | 验证 |
|---|---|---|---|---|
| R1 | fasthttp 与 net/http 语义差异（若选 fiber） | HTTP/2 缺失、中间件不兼容、零拷贝 panic | 不选 fiber | — |
| R2 | `httpx.Parse` 语义变更 | 请求解析行为变化（必填/合并顺序） | golden 测试 + 保留 `optional` tag | Phase 0 |
| R3 | 错误包封/trace header 变化 | 前端解析失败、排障断链 | `pkg/response` 已是唯一出口，替换时不动它 | Phase 0 |
| R4 | WS 库低活动（gorilla） | 安全修复滞后 | 新代码用 coder/websocket；老代码暂不动 | 单独评估 |
| R5 | go-zero 升级（1.10.1→1.11.0）行为变化 | RPC auth/CORS 行为变更 | 单独分支、`go mod tidy` + 全测 | 未做 |
| R6 | 单机双跑容量不足 | 灰度期间 OOM/CPU 打满 | 限时灰度 / header 灰度 / 先只跑 gateway | 部署前压测 |
| R7 | hostNetwork 端口冲突 | 新旧实例不能同端口 | 新实例用 919x/809x/911x | 部署清单 |
| R8 | `pkg/config` 的 `zrpc.RpcClientConf` | 阻塞“完全去 go-zero” | Phase D 前替换为自定义类型 | 编译期 |
| R9 | 双份 tracing（自定义 OTel + go-zero Telemetry） | 重复 span、采样混乱 | 迁移时只保留一套；确认 yaml `Telemetry` 是否仍生效 | Phase B |
| R10 | `logx` 脱敏逻辑（`redact_log.go`） | 迁移后日志泄漏敏感信息 | 用 slog handler 复刻脱敏；加测试 | Phase D |
| R11 | Echo v5 / Kratos v3 太新 | 生态/文档滞后 | 不选；若选则锁定小版本 | — |
| R12 | goctl 重新生成覆盖手写改动 | 迁移期代码丢失 | 迁移期间冻结 goctl；或把生成物移出业务目录 | 流程 |
| R13 | `verify-gozero-boundaries.sh` 强制 `server/logic/svc` 目录与 `svcCtx` 标记 | DDD 拆分后 CI 直接红 | Phase 0 同步改 lint；把“目录存在”改为“依赖方向”检查 | 本地跑脚本 |

### 10.2 未验证项（明确标注）

| # | 项 | 状态 | 建议验证方式 |
|---|---|---|---|
| U1 | GoFrame ghttp 的 HTTP/2 支持 | **未验证**（源码抓取超时，文档未明示） | 读 `net/ghttp` 源码或起 demo 实测 |
| U2 | Kratos v3 的 h2c 支持 | **未验证** | 读 `transport/http` 源码；v3 文档只写了 HTTP/2 |
| U3 | Kratos v3 WS codegen 成熟度 | **未验证**（文档说支持 bidi→WS） | 用 kratos-layout 起 demo |
| U4 | Echo v5 中间件生态完整度 | **未验证** | 核对 v5 文档 middleware 列表与 contrib |
| U5 | huma 与 snake_case + envelope 的契合度 | **未验证** | 写 2 条路由 PoC |
| U6 | connect-go v2 API 稳定性 | **未验证**（v2 新） | 读 migration 文档 |
| U7 | 本仓库真实负载下的框架性能差 | **未测**（任务禁止长 benchmark） | Phase 0 用 5 分钟 wrk 对比 |
| U8 | go-zero v1.11 升级兼容性 | **未测** | 单独分支 + `go test ./...` |
| U9 | `-tags no_k8s` 对 5 个 RPC 服务的体积影响 | 只测了 gateway | 对每个服务重复 `go build` |
| U10 | Traefik 加权 + WS 长连接的连接粘性行为 | **未验证** | 预发环境实测 |

---

## 11. 参考资料

### 11.1 Benchmark / 性能

- Gin 官方 benchmark（2026-03-15，v1.12.0 / Go 1.25.8，Apple M4 Pro）：<https://gin-gonic.com/en/docs/benchmarks/>
- Gin 路由 benchmark 源码：<https://github.com/gin-gonic/go-http-routing-benchmark>
- 社区服务级对比（2026-10，Go 1.27.1，Intel Ultra 7 265）：<https://dev.to/rosgluk/go-web-frameworks-in-2026-nethttp-chi-gin-echo-fiber-compared-bm3>
- Fiber 官方 benchmark 页（TechEmpower，56 核）：<https://docs.gofiber.io/next/extra/benchmarks/>
- TechEmpower FrameworkBenchmarks（**2026-03-24 archived**）：<https://github.com/TechEmpower/FrameworkBenchmarks>
- smallnest/go-web-framework-benchmark（README 数据停留在 2020-05，仅供参考）：<https://github.com/smallnest/go-web-framework-benchmark>

### 11.2 官方文档

- go-zero 项目结构（handler/logic/model/svc 职责）：<https://go-zero.dev/zh-cn/concepts/project-structure/>
- go-zero SSE：<https://go-zero.dev/zh-cn/guides/http/server/sse/>
- go-zero 减小二进制体积（`no_k8s`）：<https://go-zero.dev/zh-cn/community/faq/deploy/binary-size/>
- go-zero 熔断器：<https://go-zero.dev/zh-cn/components/resilience/circuit-breaker/>
- Kratos v3 设计哲学 / 参考布局（biz/data/service）：<https://go-kratos.dev/docs/intro/design/>
- Kratos HTTP streaming（SSE/WS）：<https://go-kratos.dev/docs/component/transport/http-streaming/>
- Kratos v2→v3 迁移：<https://go-kratos.dev/docs/migration/v2-to-v3/>
- Echo v5 安装与版本策略：<https://echo.labstack.com/next/guide/installation/>
- Echo HTTP/2 cookbook：<https://echo.labstack.com/next/cookbook/http2/>
- Fiber FAQ（net/http 互操作、零拷贝 panic）：<https://docs.gofiber.io/next/extra/faq/>
- Fiber websocket contrib：<https://docs.gofiber.io/contrib/websocket/>
- chi：<https://github.com/go-chi/chi>
- Huma BYOR（router-agnostic adapters）：<https://huma.rocks/features/bring-your-own-router/>
- Connect-Go getting started（v2、h2c）：<https://connectrpc.com/docs/go/getting-started/>
- Go 1.24 release notes（`Server.Protocols` / unencrypted HTTP/2）：<https://go.dev/doc/go1.24>
- Go 1.22 `ServeMux` 方法/路径参数：<https://go.dev/doc/go1.22>

### 11.3 版本 / Release 页面

- gin v1.12.0：<https://github.com/gin-gonic/gin/releases/tag/v1.12.0>
- echo v5.4.7：<https://github.com/labstack/echo/releases/tag/v5.4.7>
- chi v5.5.0：<https://github.com/go-chi/chi/releases/tag/v5.5.0>
- fiber v3.7.0：<https://github.com/gofiber/fiber/releases/tag/v3.7.0>
- goframe v2.10.6：<https://github.com/gogf/gf/releases/tag/v2.10.6>
- kratos v3.0.0：<https://github.com/go-kratos/kratos/releases/tag/v3.0.0>
- go-zero v1.11.0：<https://github.com/zeromicro/go-zero/releases/tag/v1.11.0>
- grpc-go v1.85.0：<https://github.com/grpc/grpc-go/releases/tag/v1.85.0>
- huma v2.41.0：<https://github.com/danielgtaylor/huma/releases/tag/v2.41.0>
- connect-go v2.0.2：<https://github.com/connectrpc/connect-go/releases/tag/v2.0.2>
- gorilla/websocket v1.5.3：<https://github.com/gorilla/websocket/releases/tag/v1.5.3>
- coder/websocket v1.8.15：<https://github.com/coder/websocket/releases/tag/v1.8.15>

### 11.4 本仓库内相关文档

- `docs/design-docs/target-architecture-v2.md`：7 单元、gateway 契约（路由表/WS/鉴权）
- `docs/design-docs/websocket-gateway.md`：WS 入口与连接管理
- `docs/design-docs/websocket-production-runbook.md`：生产 WS 排查
- `docs/design-docs/observability-mvp.md`、`docs/design-docs/distributed-tracing-tempo.md`：trace/metrics 现状
- `docs/refactor/v1/01-project-structure.md`：go-zero 目录约定与历史债
- `docs/qa/msg-write-optimization.md`：近期真实性能收益来源（非框架）

---

## 附录 A：版本与日期（截至 2026-11-30）

| 组件 | 版本 | 日期 | 来源 |
|---|---|---|---|
| Go（本机） | go1.26.4 | — | `go version` |
| Go（go.mod） | 1.25.0 | — | `go.mod` |
| go-zero（go.mod） | v1.10.1 | — | `go.mod` |
| go-zero（最新） | v1.11.0 | 2026-11-15 | GitHub Releases |
| gin | v1.12.0 | 2026-02-28 | GitHub Releases |
| echo | v5.4.7 / v4.16.6 | 2026-11-20 | GitHub Releases |
| chi | v5.5.0 | 2026-10-14 | GitHub Releases |
| fiber | v3.7.0 | 2026-11-09 | GitHub Releases |
| goframe | v2.10.6 | 2026-11-27 | GitHub Releases |
| kratos | v3.0.0 | 2026-06-26 | GitHub Releases |
| grpc-go | v1.85.0 | 2026-10-27 | GitHub Releases |
| huma | v2.41.0 | 2026-11-17 | GitHub Releases |
| connect-go | v2.0.2 | 2026-10-21 | GitHub Releases |
| gorilla/websocket | v1.5.3（tag）/ 本仓 pseudo `v1.5.4-0.20250319…` | tag 2024-06-14；commit 2025-03-19 | GitHub API |
| coder/websocket | v1.8.15 | 2026-06-15 | GitHub Releases |
| TechEmpower | archived | 2026-03-24 | GitHub API |

> Stars（2026-11-30）：gin 89,641；echo 32,861；chi 23,214；fiber 40,365；goframe 13,320；kratos 26,049；go-zero 33,451；grpc-go 23,135；huma 4,572；connect-go 4,166；gorilla/websocket 24,888；coder/websocket 5,597。

## 附录 B：本仓库实测数据与命令

```bash
# 1) 依赖包数（含标准库）
go list -deps ./service/gateway | wc -l                 # 1089
go list -tags no_k8s -deps ./service/gateway | wc -l    #  642
go list -deps github.com/zeromicro/go-zero/zrpc | wc -l #  991
go list -deps google.golang.org/grpc | wc -l            #  304
go list -deps github.com/zeromicro/go-zero/rest | wc -l #  491
go list -deps github.com/zeromicro/go-zero/core/logx | wc -l # 138

# 2) k8s/etcd 相关包
go list -deps ./service/gateway | grep -c 'etcd\|k8s.io'            # 417
go list -tags no_k8s -deps ./service/gateway | grep -c 'etcd\|k8s.io' #  13

# 3) 二进制大小（linux/amd64, CGO_ENABLED=0, -s -w）
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' \
  -o /tmp/gateway-linux ./service/gateway          # 63 MB
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags no_k8s -ldflags='-s -w' \
  -o /tmp/gateway-linux-nok8s ./service/gateway    # 26 MB

# 4) 为什么 etcd 会进来
go mod why go.etcd.io/etcd/client/v3
# github.com/wujunhui99/agents_im/pkg/config
# github.com/zeromicro/go-zero/zrpc
# github.com/zeromicro/go-zero/core/discov
# go.etcd.io/etcd/client/v3

# 5) go-zero 耦合面
grep -rl 'github.com/zeromicro/go-zero/core/logx"' --include='*.go' . | wc -l      # 115
grep -rl 'github.com/zeromicro/go-zero/rest/httpx"' --include='*.go' . | wc -l     #  58
grep -rl 'github.com/zeromicro/go-zero/core/stores/sqlx"' --include='*.go' . | wc -l # 54
grep -rl 'github.com/zeromicro/go-zero/zrpc"' --include='*.go' . | wc -l           #  45
grep -rl 'github.com/zeromicro/go-zero/core/conf"' --include='*.go' . | wc -l      #  12
grep -rl 'github.com/zeromicro/go-zero/rest"' --include='*.go' . | wc -l           #   8
grep -rl 'github.com/zeromicro/go-zero/rest/pathvar"' --include='*.go' . | wc -l   #   5

# 6) 规模
find service -path '*/logic/*.go' -not -name '*_test.go' | wc -l   # 157
find service -path '*/handler/*.go' -not -name '*_test.go' | wc -l #  50
grep -c '^  - id:' deploy/k8s/routes.yaml                          #  52
# 52 = 50 条 kind: handler + 2 条 kind: rpc
```

---

## 附录 C：一句话结论（给决策者）

> **不要为了性能换框架；要为了“依赖面 + 可维护性 + DDD 边界”换，而且要分阶段换。**
> 先做 messages 的 domain/application 拆分；再按服务把 zrpc 换成 grpc-go；最后把 gateway 的 `rest/httpx` 换成 stdlib。
> 在这之前，先把 `-tags no_k8s` 加上——那是唯一一个当天就能拿到 59% 体积收益、且完全可回滚的改动。
