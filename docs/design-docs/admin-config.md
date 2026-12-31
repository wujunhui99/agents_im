# Admin 配置查看（ConfigMaps / Secrets，只读）

> 状态：Implemented（issue #704，admin config viewer）
> 范围：`service/api-gateway` 的 admin BFF、`deploy/k8s` 的 RBAC/Deployment/Ingress、
> `console-web/src/pages/AdminConsole.tsx`、`console-web/src/api/admin.ts`（issue #749 从 `web/` 迁出）。
> 非目标：不部署；不做 Secret 明文 break-glass；不做 create/update/delete；不引入新依赖。

## 1. 背景与目标

管理后台需要一个「配置」页，帮助管理员在不 SSH 的前提下确认当前 `agents-im`
命名空间的运行配置：ConfigMap 的 key/value，以及 Secret 的 key 数量、类型和掩码。
Secret 值一律不可见——这是硬约束，不是 UI 提示。

**事实源位置**：admin 的 HTTP 面一直在 `service/api-gateway`（`/admin/*` 路由由
`deploy/k8s/routes.yaml` 配置、handler 注册在 `http_routes.go`），`service/admin/rpc`
只是 admin 域的 gRPC 数据服务。因此本功能的 K8s 访问也放在 api-gateway 进程内，
ServiceAccount 挂在 `api-gateway` Deployment 上（`admin-rpc` 不需要、也没有获得
ConfigMap/Secret 读权限）。

## 2. HTTP 接口

全部为 `GET`，只读；不存在 POST/PUT/PATCH/DELETE。响应沿用 admin API 的
`{code,message,data}` envelope。路由表要求 `auth.required=true` 且 `roles: [admin]`。

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/admin/config/configmaps` | ConfigMap 列表：名称、key 数量、创建时间 |
| GET | `/admin/config/configmaps/:name` | ConfigMap 详情：全部 key/value（敏感 key 掩码） |
| GET | `/admin/config/secrets` | Secret 列表：名称、类型、key 数量、创建时间 |
| GET | `/admin/config/secrets/:name` | Secret 详情：key 名、字节长度、固定掩码 |

### 2.1 ConfigMap

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "items": [
      { "name": "agents-im-config", "key_count": 7, "created_at": "2026-01-01T00:00:00Z" }
    ]
  }
}
```

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "name": "agents-im-config",
    "namespace": "agents-im",
    "created_at": "2026-01-01T00:00:00Z",
    "data": [
      { "key": "LOG_LEVEL", "value": "info", "masked": false, "length": 4 },
      { "key": "JWT_SECRET", "value": "••••••••", "masked": true, "length": 64 }
    ]
  }
}
```

### 2.2 Secret

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "name": "agents-im-secrets",
    "namespace": "agents-im",
    "type": "Opaque",
    "created_at": "2026-01-02T03:04:05Z",
    "keys": [
      { "key": "JWT_SECRET", "length": 64, "masked": "••••••••" }
    ]
  }
}
```

Secret 响应中不存在 `data` / `stringData` / base64 值。`length` 是解码后字节长度
（`len(secret.Data[key])`；`stringData` 按其字符串长度计）。

## 3. 实现

### 3.1 in-cluster 访问

`service/api-gateway/internal/http/admin/kube`：

- 读取 `/var/run/secrets/kubernetes.io/serviceaccount/{token,ca.crt,namespace}`；
- `namespace` 文件必须等于 `agents-im`，否则构造失败（HTTP 503），**不接受任何来自
  HTTP 的 namespace 参数**；
- 构造 `rest.Config{Host: https://kubernetes.default.svc}`，token/CA 来自挂载文件；
- 客户端超时 10s，仅使用 `get` / `list`。

本地开发没有该挂载时，`NewServiceContext` 只记录一条 warning，把错误存到
`ConfigReaderErr`；请求返回 `SERVICE_UNAVAILABLE`（明确提示需要 in-cluster
ServiceAccount），进程不 panic、不静默降级。

### 3.2 列表不拉 Secret 值

列表请求 Kubernetes 的 **Table** 表示：

```
Accept: application/json;as=Table;v=v1;g=meta.k8s.io
?includeObject=Metadata
```

Table 的 `Data` 列本身就是 key 数量（Secret 为 `len(data)`），`includeObject=Metadata`
让 `row.object` 只带 `PartialObjectMetadata`。因此 Secret 列表请求**不会把 data
放到响应里**；ConfigMap/Secret 列表都不需要 `metav1.PartialObjectMetadata` 逐对象
请求，也不需要读全量对象。

### 3.3 Secret 详情丢弃值

`GetSecret` 会 `GET` 单个 Secret 以计算 key 长度，然后立刻：

```go
secret.Data = nil
secret.StringData = nil
```

只返回 `keys[{key,length,masked}]`。掩码是固定 8 个圆点 `••••••••`，不随长度变化
（避免通过掩码推断长度之外的更多信息；长度单独给出，这是本次需求的明确信息）。

### 3.4 ConfigMap 敏感 key 掩码

key 名命中 `(?i)(PASSWORD|SECRET|TOKEN|PRIVATE|KEY)` 时：

- `masked=true`；
- `value` 为固定掩码，不返回真实值；
- `length` 仍返回（只泄露长度）。

其余 key 返回明文，前端提供复制按钮。`binaryData` 的 key 也列出，但值按掩码处理
（不把二进制 base64 暴露给前端）。

## 4. RBAC

清单：`deploy/k8s/rbac.yaml`（已加入 `kustomization.yaml`）。

- `ServiceAccount agents-im-admin`（namespace `agents-im`）；
- `Role agents-im-config-reader`（namespace `agents-im`）：
  - `configmaps`: `get`, `list`
  - `secrets`: `get`, `list`
- `RoleBinding agents-im-admin-config-reader`；
- `api-gateway` Deployment：`serviceAccountName: agents-im-admin`。

没有 `cluster-admin`、没有 `watch`、没有写权限；Role 只能作用于 `agents-im` 命名空间。

## 5. 审计

没有新建审计表。每次成功/失败的配置读取都写一条结构化日志：

```
admin_config_audit {"admin_user":"usr_...","action":"get","resource":"secrets","name":"agents-im-secrets","ip":"203.0.113.9","timestamp":"2026-...Z","outcome":"ok"}
```

字段：admin user（JWT `user_id` claim）、action（`list`/`get`）、resource
（`configmaps`/`secrets`）、name、client IP（优先 `X-Forwarded-For` 首段，其次
`X-Real-IP`/`RemoteAddr`）、timestamp、outcome。错误只记录 HTTP-safe message，
不记录 Secret 值、base64、请求体或 K8s 响应体。

## 6. 前端

- 侧栏新增菜单「配置」（不是「集群配置」）；
- 两个 tab：ConfigMaps / Secrets；
- ConfigMap 列表与详情：名称、key 数量、创建时间、完整 key/value；明文值可复制，
  敏感 key 显示掩码并标记「敏感 key，已掩码」；
- Secret 列表：名称、类型、key 数量、创建时间；
- Secret 详情：显著提示「Secret 值不可查看」，只显示 key、长度、掩码，不提供复制；
- 列表/详情/空状态/错误态均有；错误文案带后端 message；
- 前端 state 只保存后端返回的掩码/长度，Secret 值从未进入浏览器。

## 7. 为什么不做 break-glass

需求明确不做 break-glass。任何「管理员二次确认后看明文」的入口都会：

1. 把 Secret 明文放进 HTTP 响应、浏览器内存/DevTools、日志/APM 风险面；
2. 需要一个无法在只读 RBAC 下安全实现的强认证/双人审批流程；
3. 与「Secret 值不可查看」的产品承诺冲突。

需要排障时，应在集群侧用受控的 `kubectl`（有审计）临时读取，而不是在管理后台开口子。

## 8. 测试

- `service/api-gateway/internal/http/admin/kube/reader_test.go`：httptest 假 K8s API；
  Table 请求头/`includeObject=Metadata`、固定命名空间、ConfigMap 敏感 key 掩码、
  Secret 列表/详情不含值、长度正确、非集群错误；
- `service/api-gateway/internal/http/admin/handler/admin/config_handler_test.go`：
  列表/详情响应、Secret 无值、503 未在集群、404、审计字段；
- `service/api-gateway/gateway_routes_test.go`：4 条只读路由、非 GET 返回 405、
  `admin` role 约束；
- `console-web/src/pages/AdminConsole.test.tsx`：菜单、列表、详情、掩码/长度、复制、空态、
  错误态、`/admin/config` 深链；
- `console-web/src/api/admin.test.ts`、`console-web/src/static.test.ts`：路径与部署/登录契约。

验证命令：`go test ./... -count=1`、`npm --prefix console-web run test:run`、
`npm --prefix console-web run build`、`bash scripts/verify-static.sh`、
`kubectl kustomize deploy/k8s`。

## 9. 风险与未做项

- **网关权限扩大**：api-gateway 现在能读本命名空间的 Secret 元数据（详情会临时读到
  data 以算长度，但立即丢弃且不返回/不记录）。网关被攻破时攻击者可读到 Secret 值
  （这是 K8s API 的读取语义，不是本接口能规避的）。缓解：只读 Role、固定命名空间、
  最小接口、无写权限、审计日志。若要彻底避免，需要把读取放到独立 admin 组件并做
  内部 mTLS/审批，属于后续架构项。
- **Secret 长度/数量是元数据泄露**：需求明确要展示，属于已接受风险。
- **无分页/搜索**：单命名空间配置量小；列表一次性返回。配置量变大时再加分页。
- **无 watch/缓存**：每次请求实时读 K8s API；优点是简单，缺点是 K8s API 抖动会
  直接反映为 503。
- **审计只在日志**：没有查询界面/长期归档；依赖现有 Loki 日志保留策略（7 天）。
  若需要合规级审计，应单独建表/接审计系统。
- **本地开发无配置页数据**：没有 in-cluster 挂载时接口明确 503；本地要看配置需
  使用 mock/fake 或 `kubectl port-forward`（本次不提供）。
- **Ingress**：管理台主机为 `console.agtim.io`（issue #743、#749），根路径 `/` 由共享 `web` 服务提供独立 `console-web` SPA（nginx 根目录 `/usr/share/nginx/console`），不路由 `/auth/*` 或 OAuth；旧 `ms.agenticim.xyz`、`ms.agtim.xyz`、`admin.agtim.xyz`、`admin.agenticim.xyz` 已退役，旧 `agtim.io/admin` 由 nginx 301 到 `https://console.agtim.io/`。浏览器通过同源 `/api`（`strip-api`）访问 `/admin/config/configmaps` 与 `/admin/config/secrets` 两个 API 前缀；SPA 页面本身 `/admin/config`（或 `/config`）由 console-web nginx catch-all 提供。部署前需确认证书/中间件不影响新路径。
- **admin-rpc 未改**：本功能的 HTTP 面在 api-gateway，admin-rpc 不需要 K8s 权限；
  若未来改为 admin-rpc 读取，需要把 SA 与 RBAC 迁过去并加内部鉴权。
