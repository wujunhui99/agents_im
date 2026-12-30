# L6 平台加固：真实就绪、token 撤销缓存、429/403 与内网指标

- 状态：Implemented（issue #704 L6，2026-12-05）
- 范围：`service/api-gateway`、`service/mcp-gateway`、`pkg/health`、`pkg/observability`、`deploy/k8s`
- 非目标：不做全链路压测、不改 k8s 部署方式（仍为 `hostNetwork: true` 单副本）、不引入新的中间件。

## 1. `/readyz` 真实依赖检查（api-gateway）

### 背景

改造前 `service/api-gateway/main.go` 的 `/readyz` 只有一个静态检查
`http_domains: wired`，进程活着就返回 200：下游 RPC 或 Redis 全挂时，k8s
仍会把流量打进来。`service/mcp-gateway` 已经真的 ping PostgreSQL 和 backend。

### 实现

`service/api-gateway/internal/ready` 是新的依赖探测器：

- **探测对象**：从配置里的 `zrpc.RpcClientConf` 自动派生，按 `name + host:port`
  去重，得到 identity / social / messages / admin / resource 五类目标。
  `Endpoints` 优先；`Target` 支持 `dns:///host:port`、`passthrough:///...`；
  etcd 发现的目标无法静态解析，跳过而不是误报失败。
- **TCP dial**：每目标 400ms 超时（`Readiness.TimeoutMillis`），并发执行，
  超时与连接失败分别输出 `tcp dial timeout` / `tcp dial failed`。
- **Redis**：用同一个 go-redis 客户端 `PING`（JWT jti 会话存储是硬依赖）。
- **不探测 PostgreSQL**：api-gateway 是无状态 BFF，不持有 PG 连接；PG 由各
  rpc 服务在自己的 `/readyz` 里探测。
- **required / optional**：check 带 `optional` 字段（`pkg/health` 新增）。
  任一 required 检查失败 → 整体 `not_ready` → HTTP 503；optional 失败只把该
  check 标成 `not_ready`，整体仍 `ready`。
- **`/healthz` 不变**：纯进程存活，不碰任何依赖。

### 配置

```yaml
Readiness:
  TimeoutMillis: 400          # 每个 dial / ping 的超时
  OptionalDependencies: []    # 逻辑名：identity/social/messages/admin/resource/redis
```

生产 `deploy/k8s/etc/api-gateway.yaml` 把 `admin` 与 `resource` 标为 optional：
admin-rpc / resource-rpc 故障只影响对应 BFF 端点，不应让整个 REST BFF 下线。

### 响应示例

```json
{
  "status": "ready",
  "service": "api-gateway",
  "checks": [
    {"name": "redis", "status": "ready", "message": "ping ok"},
    {"name": "rpc:identity", "status": "ready", "message": "tcp dial ok"},
    {"name": "rpc:resource", "status": "not_ready", "message": "tcp dial failed", "optional": true}
  ]
}
```

### 测试

`service/api-gateway/internal/ready/ready_test.go`：

- 可达 listener → `ready` / HTTP 200；
- 关闭端口 → `not_ready` / HTTP 503，错误信息不含内部地址；
- 注入阻塞 dialer → `tcp dial timeout`；
- optional 依赖失败 → 200 + `optional: true`；
- Redis 失败 → 503；
- `TargetsFromConfig` 去重 / optional 标记、`DialAddress` 解析 dns/etcd。

## 2. MCP token 吊销本地缓存（30s）

### 背景

`mcp-gateway` 每个 `/mcp` 请求都查一次 PostgreSQL `oauth_tokens`。PG 抖动会被
放大为整个 MCP 入口的 503（fail-closed），而 token 撤销的实时性要求并不需要
每请求查询。

### 实现

`service/mcp-gateway/internal/auth/token_cache.go` 的
`CachedRevocationChecker` 包在 `store.Postgres` 前面：

- key = `oauth_tokens.token_hash`（SHA-256 base64url，和撤销查询同一 key）；
- 命中且未过期 → 直接返回缓存结果，不查 PG；
- miss/过期 → 查一次 PG 并缓存**允许和拒绝**两种结果；
- PG 错误 → 不缓存，原样返回（继续 fail-closed）；
- 上限 10000 条 + LRU 淘汰 + 插入时清理过期项；
- `sync.Mutex` 保护，`-race` 下并发安全；
- `TokenCache.Disabled: true` → 每请求查 PG（回滚开关）。

### 语义与配置

```yaml
TokenCache:
  TTLMillis: 30000   # 默认 30s
  MaxEntries: 10000
```

**`/oauth/revoke` 后最多 30s 在本网关生效**：撤销写的是 oauth 服务的 PG 行，
mcp-gateway 进程内的旧结论会在 TTL 到期后被下一次查询覆盖。降低 TTL 可缩短
窗口，代价是 PG 查询变多；`Disabled: true` 可恢复强实时（也恢复 PG 抖动放大）。

### 测试

`token_cache_test.go`：命中不查 store、过期重查、撤销在 TTL 内仍允许/TTL 后
拒绝、store 错误不缓存、LRU 上限、过期清理、Disabled 直通、nil store
fail-closed、32 goroutine 并发（`go test -race` 通过）。

## 3. 限流返回 HTTP 429 + Retry-After

### 背景

改造前限流是 HTTP 200 + JSON-RPC `result.isError=true` + `RATE_LIMITED`，
传输层看起来是成功，客户端/网关无法按 HTTP 语义重试。

### 实现

`guardToolCall`（`service/mcp-gateway/internal/gateway/guard.go`）在 auth 之后、
MCP SDK 之前解析单个 `tools/call`，按 `params.name` 找到工具并消费限流 token：

- 桶空 → **HTTP 429**；
- `Retry-After: <秒>`（向上取整，最小 1）；
- 保留 JSON-RPC error：`error.code=-32000`，`error.message` 以 `RATE_LIMITED:`
  开头，`error.data.code="RATE_LIMITED"`、`error.data.retry_after=<秒>`；
- 审计照常写 `mcp_tool_calls(status=rate_limited, error_code=rate_limited)`；
- `ratelimit.Limiter.AllowWithRetry` 返回 `(allowed, retryAfter)`，由
  `(1 - tokens) / rps` 估算；guard 已消费 token 时 handler 不再重复消费。

guard 无法预解析的传输（例如 batch）仍走 handler 的旧路径，作为兜底。

### 测试

- 桶内有 token → 200 且工具正常返回；
- 第二次调用 → 429 + 非空 `Retry-After`（正数秒）+ 结构化 `RATE_LIMITED`；
- 审计行 `rate_limited`；
- `limiter_test.go` 覆盖 `AllowWithRetry` 的延迟估算与 disabled 模式。

## 4. 认证通过但 scope 不足 → HTTP 403 `insufficient_scope`

### 背景

改造前无 scope 的 token 被 auth 中间件当作 401，工具级 scope 不足是 200 +
`FORBIDDEN`，两者都掩盖了「token 有效、权限不够」的语义。

### 实现

- **HTTP 层（tools/call）**：guard 解析到工具所需 scope 后，若 token 不含该
  scope：
  - HTTP **403**；
  - `WWW-Authenticate: Bearer error="insufficient_scope", scope="mcp:message.write", resource_metadata="..."`
  - JSON-RPC error：`code=-32001`、`message` 以 `insufficient_scope:` 开头、
    `data.code="insufficient_scope"`、`data.scope=<必需 scope>`；审计
    `status=denied, error_code=insufficient_scope`。
- **认证层（token 一个 MCP scope 都没有）**：`auth.ScopeError` 不再映射成
  401，而是 403 + `error="insufficient_scope"`（无 scope 参数）+ 同样的
  resource metadata。
- **工具级兜底**：`insufficientScopeResult` 返回结构化
  `structuredContent.error{code:"insufficient_scope",message,scope}` 与
  `_meta.trace_id`，不会再伪装成 401/UNAUTHENTICATED。
- **无 token / 伪造 / 过期 / 撤销** 仍是 401 `invalid_token`。

### 测试

- 无 token → 401 + `resource_metadata`；无 MCP scope → 403；
- 缺 `mcp:message.write` 调 `send_message` → 403 + scope challenge + 审计；
- 正确 scope → 200；
- `ScopeChallenge` 去重、工具级结构化结果、JSON-RPC id 保留。

## 5. `/metrics` 收内网

### 问题

issue #704 时旧的 `mcp.agtim.xyz`（issue #719 已退役）ingress 是 `/` catch-all，
直接转发到 `mcp-gateway:8090`，所以旧 host 的 `/metrics` 公网可读；api-gateway
也提供 `/metrics`。当前公网 MCP 入口已迁到 `https://agtim.io`，同一白名单规则继续生效。

### 实现（三层）

1. **Ingress 白名单**：`deploy/k8s/ingress-mcp-agtim.yaml` 只保留 `/mcp`、
   `/api/mail/v1`、`/.well-known/oauth-protected-resource` 与 `/internal/inbound`，
   删除 `/` catch-all。公网 `agtim.io/metrics` 没有匹配规则 → Traefik 404。其余
   公网 host 的 `/` 走 web Pod，`deploy/web/nginx.conf` 与
   `web/nginx/default.conf` 都有 `location = /metrics { return 404; }`，避免 SPA
   回退把 index.html 当成 200 返回。
2. **进程内来源判定**：`pkg/observability.PrivateMetricsHandler()`：
   - 有 `X-Forwarded-For` / `X-Real-Ip`（必然经过 ingress）→ 404；
   - `RemoteAddr` 不是 loopback / RFC1918 / link-local（直连公网 IP）→ 404；
   - 集群内 Prometheus 直抓 Pod/Service IP → 200 正常输出。
   api-gateway 与 mcp-gateway 的 `/metrics` 都改用该 handler。
3. **NetworkPolicy**：`deploy/k8s/networkpolicy-metrics.yaml` 把两个 gateway 的
   入站限制到 `monitoring` / `middleware`（抓取）、`kube-system`（Traefik）与
   本命名空间。**注意**：两个 Deployment 目前 `hostNetwork: true`，k3s 对
   hostNetwork Pod 的 NetworkPolicy 执行不完整，这一层是纵深防御，不能替代
   第 1、2 层；去掉 hostNetwork 后才会完整生效。

### 验证

- `scripts/verify/verify-deploy-static.sh` 断言：任何 ingress 都不路由
  `/metrics`；`agents-im-mcp` 没有 `/` catch-all、保留 `/mcp` 与 HTTPS 中间件；
  NetworkPolicy 已加入 kustomization 且选中两个 gateway。
- 单测：集群来源 200、带 XFF 404、公网 RemoteAddr 404、非法地址 fail-closed。

## 部署注意

- `deploy/k8s/etc/*.yaml` 通过 ConfigMapGenerator 挂载；改完需滚动
  `api-gateway` / `mcp-gateway`，只有 `/healthz` `/readyz` 探针，不新增端口。
- 新的 `/readyz` 会探测每个 RPC 目标：首次上线后若某个 optional 依赖没起，
  只会看到 `optional: true` 的 not_ready；required 依赖（identity/social/
  messages/redis）故障则 Pod 变 NotReady，这是预期语义。
- 30s 撤销窗口是**有意的安全取舍**：需要强实时撤销时把 `TokenCache.Disabled`
  设为 `true` 并接受 PG 每请求查询。
- `Retry-After` 由 token bucket 估算（`(1-tokens)/rps`，向上取整到秒）；多副本
  时仍是每副本限流，语义不变。
- Ingress 从 `/` 改成 `/mcp` 后，MCP 客户端 URL 为 `https://agtim.io/mcp`
  （issue #719 从旧 `mcp.agtim.xyz` 迁移，旧 host 已退役）；
  `/healthz`、`/readyz`、`/metrics` 不再公网可达。

## 回滚

| 项 | 回滚方式 |
|---|---|
| `/readyz` 真实探测 | 把 `Readiness.OptionalDependencies` 设为所有依赖，或回退该 commit（`/healthz` 始终可用） |
| token 撤销缓存 | `TokenCache.Disabled: true`（恢复每请求查 PG） |
| 429/403 | 回退 commit；接口语义变更需要客户端同步 |
| 私有 metrics | 恢复旧 ingress 后仍需保留 `PrivateMetricsHandler` 的来源判定 |
