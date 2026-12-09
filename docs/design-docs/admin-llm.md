# Admin LLM 管理 + Token 统计

> 状态：Implemented（代码与测试完成；UAT 部署待执行）
> 范围：`db/migrations/042_llm_admin.sql`、`service/api-gateway` 的 `/admin/llm/*`、
> `deploy/k8s/rbac.yaml`、`deploy/k8s/agent-runtime-uat.yaml`、
> `service/agent/runtime`（provider/cached_tokens）、`web/src/pages/AdminConsole.tsx`。
> 非目标：生产部署、自动轮询供应商健康、删除 provider、跨 provider 负载均衡。

## 1. 数据模型

`042_llm_admin.sql`：

- `agent_runs` 新增 `provider text not null default ''`、`cached_tokens integer not null default 0`；
  存量行回填为 `provider=''`、`cached_tokens=0`。
- 新建 `llm_providers`：`id / display_name / base_url / model / enabled / is_default /
  secret_name / key_last4 / created_at / updated_at`。
  - `is_default` 用 partial unique index 保证至多一个默认。
  - 表里没有 API key 列，只有 `secret_name` 与 `key_last4`。
- UAT 角色 `agents_im_uat` 存在时授予 `llm_providers` 读写；生产无该角色时自动跳过。

## 2. API 与安全

所有路由走现有 admin auth/role（`roles: [admin]` + `adminOnlyMiddleware`）：

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/admin/llm/providers` | 列表 + activeId + runtime target |
| POST | `/admin/llm/providers` | 新增；`apiKey` 必填 |
| POST | `/admin/llm/providers/models` | 只读探测 `GET {baseUrl}/models`；入参仅 `apiKey`（可选 `baseUrl`，默认 `https://api.deepseek.com`） |
| PUT | `/admin/llm/providers/:id` | 编辑/启用/禁用；`apiKey` 为空表示保持原 key |
| GET | `/admin/llm/token-stats` | `from/to/groupBy=provider\|model\|agent`，可选 provider/model/agent 过滤 |

硬约束：

- API key 只写 `agents-im/llm-<provider-id>-api-key` 的 `api-key` 字段；
  数据库只保存 `secret_name` + `key_last4`。
- 列表/详情只返回 `****<last4>`；不返回前缀、不返回长度以外的 key 信息。
- handler 不记录 request body；逻辑层错误只包含操作名 + 资源名。
- 模型探测的 key 只在内存中用于出站 Bearer header，不写 DB/日志/响应；上游错误只映射为状态码文案，不回显上游 body 或 key。
- `observability` 的日志脱敏新增 `apiKey`/`api_key`/`api-key` 形态，避免框架日志出现 key 时漏脱敏。
- 模型探测的 `baseUrl` 必须是 https，且拒绝回环/内网/链路本地 IP 字面量（基础 SSRF 防护）。
- 编辑时 key 留空 = 保持原 key；新增时 key 必填（`mock` 除外）。
- provider id 限定 `^[a-z][a-z0-9-]{1,31}$`；base URL 必须是绝对 https URL。

Admin UI 流程：只填 API Key → 点击「拉取模型」→ 从 `/models` 返回的列表选择模型（默认 `deepseek-chat`）→ 保存。Provider ID / 显示名 / Base URL 收进「高级选项」；Base URL 默认 `https://api.deepseek.com`。

保存后的应用链路（无需用户 kubectl）：

1. 写 per-provider Secret；
2. 写 `llm_providers`；
3. 选中 active provider（`enabled && is_default`，否则最早 enabled）；
4. 合并 `agents-im/agent-runtime-uat` ConfigMap 的 `LLM_PROVIDER/LLM_BASE_URL/LLM_MODEL`；
5. strategic-merge 修改 Deployment 的 `LLM_API_KEY` secretKeyRef 并打
   `kubectl.kubernetes.io/restartedAt` annotation，触发滚动重启；
6. 响应返回 `applied` 与 `applyMessage`，UI 显示「已应用」。

没有启用真实供应商（或全部禁用）时，ConfigMap 回到 `mock/mock-chat` 并重启。

## 3. RBAC（最小权限）

新增两个 Role，均绑定 `agents-im/agents-im-admin`：

- `agents-im-llm-secret-writer`：`secrets/get,update,patch` 仅限
  `llm-deepseek-api-key`、`llm-openai-api-key`；`secrets/create` 命名空间级
  （K8s 不支持按 resourceName 限制 create）。**没有 delete**。
- `agents-im-llm-runtime-applier`：`configmaps/get,update,patch` 与
  `deployments/get,patch` 仅限 `agent-runtime-uat`。生产 workload 不在 resourceNames 内。

新增 provider 若要轮换 key，需要把它的 Secret 名加入 secret-writer 的
`resourceNames`（首次 create 不需要）。

## 4. Runtime 接入

- `agent-runtime-uat` Deployment 增加显式 `LLM_API_KEY` secretKeyRef
  （`llm-deepseek-api-key`，`optional: true`），可覆盖 `envFrom` 里遗留的
  `LLM_API_KEY`。
- runtime 不改 provider 读取逻辑：滚动重启后由 ConfigMap + Secret 生效，
  `/info` 的 `llm_provider/llm_model/llm_base_url` 反映配置。
- `agent_runs` 在 `MarkRunRunning` 记录尝试的 provider，在 `MarkRunSucceeded`
  记录实际 provider、prompt/completion/cached tokens，失败调用也可归因。

## 5. Token 统计

直接聚合 `agent_runs`（首期可接受）：

- `calls = count(*)`，`succeeded`、`failed`（含 `refunded`）、`pending`（pending/running）；
- `sum(prompt_tokens)`、`sum(completion_tokens)`、`sum(cached_tokens)`、
  `sum(prompt_tokens+completion_tokens)`；
- `sum(credit_charged)::text`（numeric 十进制字符串）；
- `group by provider | model | agent_account_id`，无数据返回 `items: []` + 全 0 totals。

`from/to` 接受 RFC3339 或 `YYYY-MM-DD`；date-only 的 `to` 按“包含当天”处理。
范围上限 366 天。

## 6. UAT 上线步骤

只动 UAT workload；生产 `api-gateway`/`agent-runtime`/`agents-im-routes` 不 apply。

```bash
# 1) RBAC：Secret 写 + 只针对 agent-runtime-uat 的应用权限
kubectl apply -f deploy/k8s/rbac.yaml

# 2) 042 迁移：DATABASE_URL 必须指向 uat schema；迁移可重复执行
export DATABASE_URL="$(kubectl -n agents-im get secret agents-im-secrets-uat \
  -o jsonpath='{.data.DATABASE_URL}' | base64 -d)"
./scripts/migrate-postgres.sh --host-psql

# 3) 构建并推送镜像（沿用现有 UAT 构建流程）
#    api-gateway:uat-llmadmin1 / web:llmadmin1
#    agent-runtime:uat-runtime6（in-cluster Zot 127.0.0.1:30500）

# 4) 发布 UAT workload
kubectl apply -f deploy/k8s/agent-runtime-uat.yaml
kubectl apply -f deploy/k8s/uat.yaml        # 只改了 api-gateway-uat 的 image tag
kubectl apply -f deploy/k8s/web-uat.yaml
kubectl apply -f deploy/k8s/ingress-uat.yaml

# 5) UAT Ingress：/admin/llm/providers 与 /admin/llm/token-stats 走 api-gateway；
#    /admin/llm 本身是 SPA 路由，继续落到 `/` -> web-uat。
kubectl apply -f deploy/k8s/ingress-uat.yaml

# 6) UAT 路由表（api-gateway-uat 读 agents-im-routes-uat）
kubectl -n agents-im create configmap agents-im-routes-uat \
  --from-file=routes.yaml=deploy/k8s/routes.yaml --dry-run=client -o yaml | kubectl apply -f -

# 7) 等待滚动完成
kubectl -n agents-im rollout status deploy/api-gateway-uat --timeout=180s
kubectl -n agents-im rollout status deploy/agent-runtime-uat --timeout=180s
kubectl -n agents-im rollout status deploy/web-uat --timeout=180s
```

验收：

1. Admin → LLM 管理输入 DeepSeek key，保存后列表只显示 `****<last4>`；
2. `kubectl -n agents-im get secret llm-deepseek-api-key -o jsonpath='{.data.api-key}' | base64 -d`
   与输入一致；DB/ConfigMap 不含明文；
3. `kubectl -n agents-im get cm agent-runtime-uat -o yaml` 中
   `LLM_PROVIDER=deepseek`，`/info` 的 `llm_provider` 为 `deepseek`；
4. Token 统计按 provider/model/agent 聚合；无数据时 UI 空态。

## 7. 回滚

1. Admin UI 先把活动 provider 禁用（runtime 回 mock），或直接执行：
   `kubectl -n agents-im patch configmap agent-runtime-uat --type merge -p '{"data":{"LLM_PROVIDER":"mock","LLM_MODEL":"mock-chat","LLM_BASE_URL":""}}'`
   `kubectl -n agents-im rollout restart deploy/agent-runtime-uat`
2. 回滚 api-gateway/agent-runtime 镜像到上一版；新列/新表对旧代码无害。
3. 如需彻底移除 schema（会丢失 provider 配置，不删除 Secret）：
   ```sql
   drop table if exists llm_providers;
   alter table agent_runs drop column if exists cached_tokens, drop column if exists provider;
   delete from schema_migrations where version = '042_llm_admin.sql';
   ```
4. 删除 RBAC：`kubectl delete rolebinding agents-im-admin-llm-secret-writer agents-im-admin-llm-runtime-applier -n agents-im`
   （Role 可保留，无绑定时不生效）。
5. per-provider Secret 可按名称单独删除（本轮 RBAC 不给 API 删除权限）。

## 8. 本地 UI 预览

以下截图由 `AdminConsole` + 固定 fixture 在本地 Vite/Playwright 渲染，用于 UI 走查；
**不是 UAT 截图**（当前执行环境到 UAT 节点的 SSH/K8s API 不可达）。

![LLM 管理本地预览](../assets/admin-llm/local-preview-llm.png)

![Token 统计本地预览](../assets/admin-llm/local-preview-tokens.png)

## 9. 风险 / 未完成

- `api-gateway` 进程直接读 `DATABASE_URL` 做 admin LLM 管理；这是对
  “gateway 不持有 PostgreSQL” 现状的一个明确例外（K8s 写权限只在 gateway）。
  后续应迁到 admin-rpc，避免 BFF 持有 DB 连接。
- token 统计实时扫 `agent_runs`；数据量增大后需要日汇总表。
- 首期只把 active provider 应用到 runtime；多 provider fallback 仍由
  `LLM_FALLBACK_PROVIDERS` 环境变量控制，Admin UI 未暴露。
- 未接真实 DeepSeek key 时只验证 provider 配置链路（mock）；真实回复需用户提供 key。
- K8s `create` 不能按名称限制，secret-writer 可创建任意 Secret，但无 update/delete。
