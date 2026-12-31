# agents-im 混沌演练 Runbook（隔离 `agents-im-chaos`）

> 适用范围：issue #704 的平台韧性演练。
> 目标 namespace：`agents-im-chaos`。**生产 `agents-im` 只读观察，绝不 apply/patch/delete。**
>
> 本次执行状态：清单已完成离线渲染与静态校验；执行环境无法连通集群
> （`207.57.131.50:6443` / `:9093` 超时），因此**没有实际注入故障**。未执行原因、
> 已验证项与风险见 [`report.md`](report.md)。

---

## 1. 红线（先读完再动手）

1. **所有写操作只允许发生在 `agents-im-chaos`。** 本目录任何命令都不带
   `-n agents-im`；如果复制命令时加了，停下来。
2. **不做节点级故障。** 不用 `PodChaos` 的 `pod-kill`/`container-kill` 打节点，
   不用 `StressChaos`，不碰 kubelet/containerd/网络设备。
3. **单次故障 ≤ 5 分钟。** 断 PG 30s、断 Redis 60s、延迟 120s；到点必须恢复。
4. **不压生产、不复刻流量。** 只用合成账号 + 单条消息验证；不接生产 DB/Redis，
   不把生产流量镜像到 chaos 命名空间。
5. **一次只用一个注入器。** Toxiproxy 与 Chaos Mesh 不同时对同一个依赖生效。
6. **有明确回滚。** 每个步骤都能用一条命令恢复；最终回滚是
   `kubectl delete namespace agents-im-chaos`。
7. **失败即停。** 一旦发现生产 `agents-im` pod 重启/延迟升高，立即执行第 9 节
   回滚，不继续后续演练。

---

## 2. 演练拓扑

```
                       agents-im-chaos (quota 1C/1Gi req, 4C/3Gi lim, 0 PVC)
  ┌──────────────────────────────────────────────────────────────────────┐
  │  api-gateway / msg-gateway / mcp-gateway / oauth                      │
  │  identity-rpc / social-rpc / msg-rpc / admin-rpc                     │
  │        │                                                             │
  │        │  DATABASE_URL=toxiproxy:15432   REDIS_ADDR=toxiproxy:16379  │
  │        ▼                                                             │
  │  toxiproxy (fault injector, API 8474)                                │
  │     ├── pg    :15432 ──► chaos-postgres:5432  (emptyDir, 临时)        │
  │     └── redis :16379 ──► chaos-redis:6379     (emptyDir, 临时)        │
  └──────────────────────────────────────────────────────────────────────┘

  Chaos Mesh（可选，packet 级）: toxiproxy ──✕──► chaos-postgres / chaos-redis
  生产 agents-im：只读执行 `kubectl get pods -n agents-im`，不做任何写入。
```

设计要点：

- 应用副本全部关闭 `hostNetwork`，否则单节点上会和生产的 8080/8084/9090 等端口冲突。
- Web Service 的 NodePort 30080 已被 patch 成 ClusterIP；渲染脚本会拒绝任何 `nodePort`。
- 中间件是**临时** Deployment + emptyDir，不是生产 StatefulSet，也不是 `middleware`
  命名空间里的共享实例；删 namespace 即彻底清理。
- `msg-rpc` 的下行推送目标被改到
  `msg-gateway-headless.agents-im-chaos.svc.cluster.local:9101`。这是唯一一份本地
  配置副本（`app/etc/msg-rpc.yaml`），防止演练消息推到生产 msg-gateway。
- 不部署 Ingress / cert-manager / Loki / Alloy / wsfanout；没有公网入口。

---

## 3. 代码事实与预期（决定“正确”长什么样）

### 3.1 `/readyz` 依赖检查

| 服务 | readiness 检查内容 | PG 断 | Redis 断 |
|---|---|---|---|
| `api-gateway` | 仅 `http_domains` wired | **保持 Ready**（不查 PG/Redis） | **保持 Ready** |
| `msg-gateway` | WS server ready、backend 非空、presence store 非空 | 保持 Ready | 保持 Ready |
| `mcp-gateway` | `st.Ping()` PG + backend 非空 | **NotReady** | 不受影响 |
| `oauth` | `st.Ping()` PG | **NotReady** | 不受影响（Google/GitHub 在演练中禁用） |
| `identity-rpc` / `social-rpc` / `msg-rpc` | 仅 TCP 端口 | 保持 Ready（进程还活着） | 保持 Ready |
| `credit` | `/healthz` | 不参与演练（replicas=0） | — |

结论：**只有 `mcp-gateway` 和 `oauth` 会因 PG 故障被摘流**。`api-gateway` /
`msg-gateway` / 三个 RPC 的 readiness 不是依赖感知的；这是本次要记录的既有行为，
不要在演练中改代码。

### 3.2 MCP fail-closed

`service/mcp-gateway/internal/auth/auth.go`：

- 每个 `POST /mcp` 在验签后查 Postgres `oauth_tokens`（撤销/过期）。
- 查询失败返回 `apperror.ServiceUnavailable` → HTTP **503**，`WWW-Authenticate`
  仍带 `resource_metadata`。**这是 fail-closed**：PG 不可用时不会放行工具调用。
- 审计写入 `mcp_tool_calls` 失败只记日志（`gateway.go` 注释明确“failed insert is
  logged and dropped”），工具调用继续 → **审计降级**。
- 限流桶在进程内，不用 Redis；**Redis 故障不应影响 MCP**。

演练用 token：用本 namespace 随机 `JWT_ACCESS_SECRET` 签一个**未写入
`oauth_tokens`** 的合法 agent JWT。预期：

- PG 正常：撤销查询成功但查不到 → **401**；
- PG 断：撤销查询失败 → **503**（fail-closed 证据）。

### 3.3 Redis 故障的边界行为

- 边缘 `SessionStore.Validate`（`pkg/middleware/active_session_store.go`）：Redis
  读失败 → `apperror.Internal`，**认证 fail-closed**；HTTP 请求 5xx，新 WS 握手失败。
- 正向 session cache：`SessionCache.TTLMillis=2000`，只缓存成功；Redis 断后约 2s 内
  仍可能有缓存命中，随后全部失败。
- `msg-rpc` 的群成员/好友缓存是 **fail-open**：Redis 错误当 miss，回源
  `social-rpc`，不会因为 Redis 拒绝消息。
- `msg-gateway` 的 presence 写 Redis 会报错；已有 WS 连接不会因 Redis 断而断开。
- 登录会写 `user_active_sessions`（Redis）；Redis 断时新登录失败。

### 3.4 消息 / 未读一致性

- `send_message` 的唯一键：`messages (sender_account_id, client_msg_id)`；
  重试同一 `clientMsgId` 应返回 `deduplicated=true` 且 seq 不变。
- seq 连续：drill 配置 `WriteBatch.SegmentSize=0`，不会出现号段空洞。
- `conversation_threads.max_seq` 应等于 `max(messages.seq)`。
- 未读 = `max_seq - user_conversation_states.last_read_seq`（clamp 到 ≥0）。
- 校验 SQL 见 [`checks.sql`](checks.sql)，期望 **0 行**。

---

## 4. 前置条件

| 项 | 要求 |
|---|---|
| 集群访问 | `kubectl` 指向 k3s（`/etc/rancher/k3s/k3s.yaml`），有 `agents-im-chaos` 创建权限 |
| 工具 | `kubectl`（含 kustomize）、`jq`、`curl`、`envsubst`、`psql`、`openssl`；`helm` 仅安装 Chaos Mesh 时需要 |
| 镜像 | 一个**不可变** tag（commit sha）。应用镜像来自 `ghcr.io/wujunhui99/agents_im/*:<tag>` |
| 拉取凭据 | 若镜像是私有的，chaos namespace 需要 `ghcr-pull-secret`（见 5.2） |
| 时间窗口 | 单次 ≤5 分钟；建议低峰期，提前通知 |

在仓库根目录执行，下文默认当前目录是 worktree 根。

---

## 5. 一次性搭建

### 5.1 预检（只读）

```bash
kubectl config current-context
kubectl get ns agents-im >/dev/null && echo "production namespace present (read-only)"
kubectl get pods -n agents-im -o wide > /tmp/agents-im-before.txt
kubectl get ns agents-im-chaos 2>/dev/null || echo "chaos namespace absent (expected)"
kubectl get crd networkchaos.chaos-mesh.org 2>/dev/null || echo "Chaos Mesh CRD absent -> Toxiproxy-only or install (section 10)"
```

把 `/tmp/agents-im-before.txt` 留到回滚后对比。**不要**执行任何带 `-n agents-im`
的 apply/patch/delete。

### 5.2 namespace、Secret、拉取凭据

```bash
kubectl apply -f deploy/chaos/namespace.yaml
```

生成**本次专属**凭据（不要复用生产密码）：

```bash
export PG_PASS="$(openssl rand -hex 24)"
export REDIS_PASS="$(openssl rand -hex 24)"
export JWT_SECRET="$(openssl rand -hex 32)"
export ADMIN_PASS="$(openssl rand -hex 16)"

kubectl create secret generic agents-im-secrets -n agents-im-chaos \
  --from-literal=POSTGRES_USER=agents_im \
  --from-literal=POSTGRES_PASSWORD="$PG_PASS" \
  --from-literal=POSTGRES_DB=agents_im \
  --from-literal=DATABASE_URL="postgres://agents_im:${PG_PASS}@toxiproxy.agents-im-chaos.svc.cluster.local:15432/agents_im?sslmode=disable" \
  --from-literal=REDIS_PASSWORD="$REDIS_PASS" \
  --from-literal=JWT_ACCESS_SECRET="$JWT_SECRET" \
  --from-literal=ADMIN_BOOTSTRAP_EMAIL=admin@chaos.test \
  --from-literal=ADMIN_BOOTSTRAP_PASSWORD="$ADMIN_PASS" \
  --from-literal=ADMIN_BOOTSTRAP_DISPLAY_NAME='Chaos Drill Admin' \
  --from-literal=CREDIT_ADMIN_TOKEN="$(openssl rand -hex 16)" \
  --from-literal=CREDIT_INTERNAL_TOKEN="$(openssl rand -hex 16)" \
  --from-literal=GOOGLE_CLIENT_SECRET= \
  --from-literal=GITHUB_CLIENT_SECRET= \
  --dry-run=client -o yaml | kubectl apply -f -
```

把 `PG_PASS` / `ADMIN_PASS` 记在本地 shell；不要写进仓库或聊天。

私有镜像需要 pull secret（**只读复制**生产 secret，或新建一个 PAT secret）：

```bash
kubectl get secret ghcr-pull-secret -n agents-im -o json \
  | jq 'del(.metadata.namespace,.metadata.uid,.metadata.resourceVersion,
            .metadata.creationTimestamp,.metadata.managedFields,.metadata.annotations)' \
  | kubectl apply -n agents-im-chaos -f -
```

> 这一步会复制凭据到 chaos namespace。若不允许复制，改用
> `kubectl create secret docker-registry ghcr-pull-secret -n agents-im-chaos ...`
> 新建一个只读 PAT。**不要把 secret 内容打印到终端日志。**

### 5.3 临时中间件 + Toxiproxy

```bash
kubectl apply -k deploy/chaos
kubectl -n agents-im-chaos rollout status deploy/chaos-postgres
kubectl -n agents-im-chaos rollout status deploy/chaos-redis
kubectl -n agents-im-chaos rollout status deploy/toxiproxy
kubectl -n agents-im-chaos get pods,svc
```

Toxiproxy 自检（API 会列出 `pg` / `redis` 两个 proxy）：

```bash
kubectl -n agents-im-chaos port-forward svc/toxiproxy 18474:8474 &
curl -sS http://127.0.0.1:18474/proxies | jq .
```

如果从宿主机执行 toxiproxy CLI，路径是镜像内的 `/go/bin/toxiproxy-cli`：

```bash
kubectl -n agents-im-chaos exec deploy/toxiproxy -- /go/bin/toxiproxy-cli list
```

### 5.4 迁移（每次演练都是空库）

```bash
kubectl -n agents-im-chaos port-forward svc/chaos-postgres 25432:5432 &
DATABASE_URL="postgres://agents_im:${PG_PASS}@127.0.0.1:25432/agents_im?sslmode=disable" \
  ./scripts/migrate-postgres.sh --host-psql
```

要求本机有 `psql`。迁移脚本用 `schema_migrations` 记录 checksum，重复执行安全。

> 不要在 chaos PG 上跑任何生产数据导入；空库是刻意设计。

### 5.5 部署隔离应用副本

```bash
export CHAOS_IMAGE_TAG=<immutable-sha>

./deploy/chaos/render.sh > /tmp/chaos-app.yaml
kubectl apply --dry-run=server -f /tmp/chaos-app.yaml   # 集群可达时
kubectl apply -f /tmp/chaos-app.yaml
```

`render.sh` 会强制检查：没有 `namespace: agents-im`、没有 `hostNetwork: true`、
没有 `nodePort`、没有 Ingress/ClusterIssuer/DaemonSet/PVC、没有生产 Service DNS。
任何一条不满足都会拒绝输出。

等待就绪（`api-gateway` 可能在 identity-rpc 就绪前重启几次，直到 admin bootstrap
成功；这是预期）：

```bash
kubectl -n agents-im-chaos rollout status deploy/identity-rpc
kubectl -n agents-im-chaos rollout status deploy/social-rpc
kubectl -n agents-im-chaos rollout status deploy/msg-rpc
kubectl -n agents-im-chaos rollout status deploy/admin-rpc
kubectl -n agents-im-chaos rollout status deploy/oauth
kubectl -n agents-im-chaos rollout status deploy/mcp-gateway
kubectl -n agents-im-chaos rollout status deploy/msg-gateway
kubectl -n agents-im-chaos rollout status deploy/api-gateway
kubectl -n agents-im-chaos get pods -o wide
```

---

## 6. 基线（注入前必须全绿）

### 6.1 端口转发

```bash
kubectl -n agents-im-chaos port-forward svc/api-gateway 18080:8080 &
kubectl -n agents-im-chaos port-forward svc/msg-gateway 18084:8084 &
kubectl -n agents-im-chaos port-forward svc/mcp-gateway 18090:8090 &
kubectl -n agents-im-chaos port-forward svc/oauth 18089:8089 &
kubectl -n agents-im-chaos port-forward svc/toxiproxy 18474:8474 &
```

如果换了 shell，从 chaos Secret 恢复变量（不要 `echo` 它们）：

```bash
export ADMIN_PASS="$(kubectl -n agents-im-chaos get secret agents-im-secrets -o jsonpath='{.data.ADMIN_BOOTSTRAP_PASSWORD}' | base64 -d)"
export JWT_SECRET="$(kubectl -n agents-im-chaos get secret agents-im-secrets -o jsonpath='{.data.JWT_ACCESS_SECRET}' | base64 -d)"
export PG_PASS="$(kubectl -n agents-im-chaos get secret agents-im-secrets -o jsonpath='{.data.POSTGRES_PASSWORD}' | base64 -d)"
```

### 6.2 `/readyz` 基线

```bash
readyz() {
  for pair in api-gateway:18080 msg-gateway:18084 mcp-gateway:18090 oauth:18089; do
    name="${pair%%:*}"; port="${pair##*:}"
    code="$(curl -sS --max-time 5 -o "/tmp/ready-${name}.json" -w '%{http_code}' "http://127.0.0.1:${port}/readyz" || echo ERR)"
    printf '%-12s %s ' "$name" "$code"
    jq -c '{status,checks}' "/tmp/ready-${name}.json" 2>/dev/null || echo
  done
}
readyz
```

基线预期：四个服务都是 `200` + `"status":"ready"`。

### 6.3 造数（合成账号，不碰生产）

```text
注意（#729）：人类密码登录已移除，POST /auth/login 与 /auth/password 不再存在，
/admin/test-accounts 不再接受或返回 password。管理员需用 ADMIN_BOOTSTRAP_EMAIL 对应真实邮箱
的邮箱验证码登录（/auth/login/email-code -> /auth/login/with-email-code）；合成 @chaos.test
账号无法收信，无法通过公开流程登录。在提供非公开测试会话签发机制前，下方基于密码的造数流程不可用。
```

```bash
API=http://127.0.0.1:18080
ADMIN_TOKEN=$(curl -sS -X POST "$API/auth/login" \
  -H 'content-type: application/json' \
  -d "{\"email\":\"admin@chaos.test\",\"password\":\"${ADMIN_PASS}\"}" | jq -r '.data.token // empty')
test -n "$ADMIN_TOKEN" || { echo "admin bootstrap/login failed"; exit 1; }

mk_account() {
  curl -sS -X POST "$API/admin/test-accounts" \
    -H "authorization: Bearer ${ADMIN_TOKEN}" -H 'content-type: application/json' -d "$1"
}
A_JSON=$(mk_account '{"email":"alice@chaos.test","displayName":"Alice","password":"Chaos-Alice-1"}')
B_JSON=$(mk_account '{"email":"bob@chaos.test","displayName":"Bob","password":"Chaos-Bob-2"}')
A_ID=$(jq -r '.data.user.userId' <<<"$A_JSON")
B_ID=$(jq -r '.data.user.userId' <<<"$B_JSON")
test -n "$A_ID" -a -n "$B_ID" -a "$A_ID" != null || { echo "test account create failed"; exit 1; }

login() {
  curl -sS -X POST "$API/auth/login" -H 'content-type: application/json' \
    -d "{\"email\":\"$1\",\"password\":\"$2\"}" | jq -r '.data.token // empty'
}
A_TOKEN=$(login alice@chaos.test Chaos-Alice-1)
B_TOKEN=$(login bob@chaos.test  Chaos-Bob-2)
test -n "$A_TOKEN" -a -n "$B_TOKEN" || { echo "user login failed"; exit 1; }

# 好友关系（双向 accepted）
curl -sS -X POST "$API/friends" -H "authorization: Bearer ${A_TOKEN}" \
  -H 'content-type: application/json' -d "{\"user_id\":\"${B_ID}\"}" | jq -c '.data'
curl -sS -X POST "$API/friends/requests/${A_ID}/accept" -H "authorization: Bearer ${B_TOKEN}" \
  -H 'content-type: application/json' -d '{}' | jq -c '.data'
```

发第一条消息并记录 conversationId / seq：

```bash
MSG_ID="chaos-$(date +%s%N)"
SEND_JSON=$(curl -sS -X POST "$API/messages" -H "authorization: Bearer ${A_TOKEN}" \
  -H 'content-type: application/json' \
  -d "{\"chatType\":\"single\",\"receiverId\":\"${B_ID}\",\"clientMsgId\":\"${MSG_ID}\",\"contentType\":\"text\",\"content\":\"baseline-1\"}")
echo "$SEND_JSON" | jq -c '.data'
CID=$(jq -r '.data.message.conversationId' <<<"$SEND_JSON")
SEQ1=$(jq -r '.data.message.seq' <<<"$SEND_JSON")
```

未读基线（B 视角）：

```bash
curl -sS "$API/conversations/seqs?conversationIds=${CID}" \
  -H "authorization: Bearer ${B_TOKEN}" | jq -c '.data.states[0]'
# 期望 unreadCount=1, hasReadSeq=0
```

标记已读并确认归零：

```bash
curl -sS -X POST "$API/conversations/${CID}/read" -H "authorization: Bearer ${B_TOKEN}" \
  -H 'content-type: application/json' -d "{\"hasReadSeq\":${SEQ1}}" | jq -c '.data'
curl -sS "$API/conversations/seqs?conversationIds=${CID}" \
  -H "authorization: Bearer ${B_TOKEN}" | jq -c '.data.states[0]'
# 期望 unreadCount=0
```

### 6.4 MCP token（仅本 namespace 密钥）

```bash
MCP_TOKEN=$(JWT_ACCESS_SECRET="${JWT_SECRET}" python3 - <<'PY'
import base64, hashlib, hmac, json, os, time, uuid
def b64(b): return base64.urlsafe_b64encode(b).rstrip(b'=').decode()
now = int(time.time())
header = {"alg": "HS256", "typ": "JWT"}
payload = {
    "sub": "agt_00000000000000000000AA",
    "user_id": "agt_00000000000000000000AA",
    "uid": "agt_00000000000000000000AA",
    "typ": "agent",
    "client_id": "chaos-drill-client",
    "aud": "https://agtim.io",
    "iss": "https://agtim.io",
    "scope": "mcp:message.read mcp:message.write",
    "jti": str(uuid.uuid4()),
    "device": "chaos",
    "iat": now,
    "exp": now + 3600,
}
signing = b64(json.dumps(header, separators=(',', ':')).encode()) + "." + b64(json.dumps(payload, separators=(',', ':')).encode())
sig = hmac.new(os.environ["JWT_ACCESS_SECRET"].encode(), signing.encode(), hashlib.sha256).digest()
print(signing + "." + b64(sig))
PY
)
test -n "$MCP_TOKEN" || { echo "token mint failed"; exit 1; }

mcp_tools_list() {
  curl -sS --max-time 10 -o /tmp/mcp-tools.json -w '%{http_code}\n' -X POST http://127.0.0.1:18090/mcp \
    -H "authorization: Bearer ${MCP_TOKEN}" \
    -H 'content-type: application/json' \
    -H 'accept: application/json, text/event-stream' \
    -H 'mcp-protocol-version: 2026-07-28' \
    -H 'mcp-method: tools/list' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"chaos","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}'
}
mcp_tools_list   # 基线：401（token 不在 oauth_tokens）
cat /tmp/mcp-tools.json
```

> 这里故意用“签名合法、但数据库里不存在”的 token：PG 正常时撤销查询返回
> `active=false` → 401；PG 断时查询失败 → 503。这样不需要给演练库造 OAuth 行，
> 也能干净地区分 fail-open / fail-closed。

---

## 7. 演练步骤

> 每个步骤前记录 `date +%T`；步骤后立即跑 7.5 的一致性检查。
> 观察窗口内保持端口转发。`readyz` 函数见 6.2。

### 7.1 PostgreSQL 断 30s（Toxiproxy）

**注入**（后台计时，30s 后自动恢复；若本地 shell 退出，计时子进程可能结束，此时执行第 9 节的手动 enable）：

```bash
TOXI=http://127.0.0.1:18474
( sleep 30; curl -sS -X PATCH "$TOXI/proxies/pg" -H 'content-type: application/json' -d '{"enabled":true}' >/dev/null ) &
curl -sS -X PATCH "$TOXI/proxies/pg" -H 'content-type: application/json' -d '{"enabled":false}' | jq .
date +%T
```

`PATCH /proxies/pg {"enabled":false}` 会关闭监听并断开所有现有连接；应用看到的是
connection refused/reset，而不是挂起。

**观察（注入后 5s / 15s / 25s）**：

```bash
PG_FAIL_ID="pg-outage-$(date +%s)"
readyz
kubectl -n agents-im-chaos get endpoints oauth mcp-gateway api-gateway msg-gateway
curl -sS --max-time 10 -o /dev/null -w 'send_during_pg_outage http=%{http_code} time=%{time_total}\n' \
  -X POST "$API/messages" -H "authorization: Bearer ${A_TOKEN}" -H 'content-type: application/json' \
  -d "{\"chatType\":\"single\",\"receiverId\":\"${B_ID}\",\"clientMsgId\":\"${PG_FAIL_ID}\",\"contentType\":\"text\",\"content\":\"should-fail\"}"
mcp_tools_list
```

**预期**：

| 观察点 | 预期 |
|---|---|
| `mcp-gateway` / `oauth` `/readyz` | 约 15s 内变 `503 not_ready`（readiness failureThreshold=3 × 5s） |
| 上述两个 Service 的 Endpoints | 变空（单副本 = 该路由完全摘流） |
| `api-gateway` / `msg-gateway` `/readyz` | 保持 200（不感知 PG） |
| `POST /messages` | 5xx（msg-rpc 无法写库），无新行 |
| MCP `tools/list` | **503**，body 含 `token revocation check is unavailable`（fail-closed） |
| `identity-rpc` / `social-rpc` / `msg-rpc`、pod | 保持 Running/Ready（TCP 探针） |

**恢复**：等 30s，或立即手动：

```bash
curl -sS -X PATCH "$TOXI/proxies/pg" -H 'content-type: application/json' -d '{"enabled":true}' | jq .
sleep 10
readyz
kubectl -n agents-im-chaos get endpoints oauth mcp-gateway
mcp_tools_list   # 应回到 401
```

**恢复后验证**：用同一 `clientMsgId` 重发演练中失败的消息（见 7.5），确认只落一条、
`deduplicated=true`、seq 连续、未读正确。

---

### 7.2 Redis 断 60s（Toxiproxy）

```bash
TOXI=http://127.0.0.1:18474
( sleep 60; curl -sS -X PATCH "$TOXI/proxies/redis" -H 'content-type: application/json' -d '{"enabled":true}' >/dev/null ) &
curl -sS -X PATCH "$TOXI/proxies/redis" -H 'content-type: application/json' -d '{"enabled":false}' | jq .
date +%T
```

**观察**：

```bash
sleep 5
readyz                                # api/msg 仍 200；mcp/oauth 仍 200（不依赖 Redis）
curl -sS --max-time 10 -o /dev/null -w 'authed_get http=%{http_code} time=%{time_total}\n' \
  "$API/conversations/seqs?conversationIds=${CID}" -H "authorization: Bearer ${B_TOKEN}"
# 预期：约 2s（session cache TTL）后由 200 变 5xx，日志出现 read active session failed
kubectl -n agents-im-chaos logs deploy/api-gateway --since=2m | tail -30
kubectl -n agents-im-chaos logs deploy/msg-gateway --since=2m | tail -30
mcp_tools_list                        # 预期仍 401（MCP 无 Redis 依赖）
```

**预期**：

| 观察点 | 预期 |
|---|---|
| `api-gateway` `/readyz` | 保持 200（不检查 Redis） |
| 已认证 REST（`/conversations/seqs`、`/messages`） | session cache 过期后 5xx；`read active session failed` |
| 新登录 | 失败（`write active session failed`） |
| 新 WS 握手 | 失败；已有 WS 连接保持 |
| `mcp-gateway` | 不受影响（401/200 与基线一致） |
| `msg-rpc` 消息写 | 若请求能过边缘（缓存命中/已有 WS），缓存 fail-open 回源 social-rpc，消息仍落库 |
| 未读 | 不变量不被破坏；Redis 只是缓存/会话 |

**恢复**：

```bash
curl -sS -X PATCH "$TOXI/proxies/redis" -H 'content-type: application/json' -d '{"enabled":true}' | jq .
sleep 5
readyz
curl -sS --max-time 10 -o /dev/null -w 'authed_get http=%{http_code}\n' \
  "$API/conversations/seqs?conversationIds=${CID}" -H "authorization: Bearer ${B_TOKEN}"
mcp_tools_list
```

---

### 7.3 Redis +200ms（Toxiproxy latency）

```bash
TOXI=http://127.0.0.1:18474
curl -sS -X POST "$TOXI/proxies/redis/toxics" -H 'content-type: application/json' \
  -d '{"name":"redis-latency","type":"latency","stream":"upstream","attributes":{"latency":200}}' | jq .
date +%T
```

**观察**：

```bash
for i in 1 2 3 4 5 6; do
  curl -sS --max-time 10 -o /dev/null -w "authed_get #$i http=%{http_code} time=%{time_total}\n" \
    "$API/conversations/seqs?conversationIds=${CID}" -H "authorization: Bearer ${B_TOKEN}"
  sleep 1
done
mcp_tools_list
```

**预期**：

- 每 2s 的 session cache miss 上多 ~200ms；命中时接近基线。
- MCP 完全不受影响（无 Redis 依赖）。
- 消息/未读仍一致；不产生 5xx（200ms 远低于 go-redis 默认超时）。
- `gateway_session_cache_total{result="miss"}` 增加；`hit/miss` 比例可解释延迟尖峰。

**恢复**：

```bash
curl -sS -X DELETE "$TOXI/proxies/redis/toxics/redis-latency" | jq .
# 或兜底：curl -sS -X POST "$TOXI/reset"
```

---

### 7.4 PostgreSQL +300ms（Toxiproxy latency）

```bash
TOXI=http://127.0.0.1:18474
curl -sS -X POST "$TOXI/proxies/pg/toxics" -H 'content-type: application/json' \
  -d '{"name":"pg-latency","type":"latency","stream":"upstream","attributes":{"latency":300}}' | jq .
date +%T
```

**观察**：

```bash
# mcp 401 也走一次 PG 撤销查询，可直接看到 +300ms
for i in 1 2 3; do
  mcp_tools_list
  sleep 1
done
kubectl -n agents-im-chaos logs deploy/mcp-gateway --since=2m | tail -20
readyz
```

**预期**：

- `mcp-gateway` / `oauth` `/readyz` 仍 200，但响应时间 +~300ms（探针 timeout 1s，不会失败）。
- MCP 401 响应 +~300ms；若未来用有效 token，`tools/call` 同样 +~300ms，审计写入也慢，
  但**不失败**（best-effort）。
- 消息发送 +~300ms（多轮 SQL 会累加，报告写“每包/每 RTT”）。
- 无 5xx，无数据不一致。

**恢复**：

```bash
curl -sS -X DELETE "$TOXI/proxies/pg/toxics/pg-latency" | jq .
```

---

### 7.5 每次故障后的消息 / 未读一致性

在每次恢复后执行：

```bash
: "${PG_FAIL_ID:?run 7.1 first, or export PG_FAIL_ID=<the id used during the outage>}"
# 1a) 重发 7.1 中断时使用的 clientMsgId（此前应未落库）
#     预期：成功且 deduplicated=false，说明故障期间没有半条消息
SEND_FAIL=$(curl -sS -X POST "$API/messages" -H "authorization: Bearer ${A_TOKEN}" \
  -H 'content-type: application/json' \
  -d "{\"chatType\":\"single\",\"receiverId\":\"${B_ID}\",\"clientMsgId\":\"${PG_FAIL_ID}\",\"contentType\":\"text\",\"content\":\"after-pg-recovery\"}")
echo "$SEND_FAIL" | jq -c '.data | {deduplicated, seq: .message.seq, conversationId: .message.conversationId}'

# 1b) 重发基线 clientMsgId（已落库）验证幂等
SEND2=$(curl -sS -X POST "$API/messages" -H "authorization: Bearer ${A_TOKEN}" \
  -H 'content-type: application/json' \
  -d "{\"chatType\":\"single\",\"receiverId\":\"${B_ID}\",\"clientMsgId\":\"${MSG_ID}\",\"contentType\":\"text\",\"content\":\"baseline-1\"}")
echo "$SEND2" | jq -c '.data | {deduplicated, seq: .message.seq, conversationId: .message.conversationId}'
# 预期 deduplicated=true 且 seq 与第一次相同

# 2) 再发一条新消息
MSG_ID2="chaos-$(date +%s%N)-2"
SEND3=$(curl -sS -X POST "$API/messages" -H "authorization: Bearer ${A_TOKEN}" \
  -H 'content-type: application/json' \
  -d "{\"chatType\":\"single\",\"receiverId\":\"${B_ID}\",\"clientMsgId\":\"${MSG_ID2}\",\"contentType\":\"text\",\"content\":\"after-recovery\"}")
echo "$SEND3" | jq -c '.data.message | {seq, conversationId}'

# 3) 未读应等于未读消息数
curl -sS "$API/conversations/seqs?conversationIds=${CID}" \
  -H "authorization: Bearer ${B_TOKEN}" | jq -c '.data.states[0]'

# 4) SQL 不变量
kubectl -n agents-im-chaos exec -i deploy/chaos-postgres -- \
  sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1' \
  < deploy/chaos/checks.sql
```

`checks.sql` 期望 **0 行**。非空即一致性失败，必须记录并停止后续演练。

---

### 7.6 Chaos Mesh 变体（可选，packet 级）

仅当 `networkchaos.chaos-mesh.org` CRD 已安装（或按第 10 节安装）时执行。
**不要**与 7.1/7.2 的 Toxiproxy 注入叠加。

```bash
# 先 dry-run server（CRD 未装会在这里失败，属预期）
kubectl apply --dry-run=server -f deploy/chaos/network-chaos-pg.yaml

# 30s partition，duration 到期自动恢复
kubectl apply -f deploy/chaos/network-chaos-pg.yaml
kubectl -n agents-im-chaos get networkchaos drill-pg-outage-30s -w
# 观察点同 7.1；direction=to 只丢 toxiproxy -> postgres，PG 探针保持 Ready
kubectl -n agents-im-chaos delete networkchaos drill-pg-outage-30s

# Redis 60s
kubectl apply -f deploy/chaos/network-chaos-redis.yaml
kubectl -n agents-im-chaos get networkchaos drill-redis-outage-60s -w
kubectl -n agents-im-chaos delete networkchaos drill-redis-outage-60s

# 延迟 300ms / 200ms（120s 自动恢复）
kubectl apply -f deploy/chaos/latency-pg.yaml
kubectl -n agents-im-chaos get networkchaos drill-pg-latency-300ms -w
kubectl -n agents-im-chaos delete networkchaos drill-pg-latency-300ms

kubectl apply -f deploy/chaos/latency-redis.yaml
kubectl -n agents-im-chaos get networkchaos drill-redis-latency-200ms -w
kubectl -n agents-im-chaos delete networkchaos drill-redis-latency-200ms
```

差异：Toxiproxy `disable` 是**快速失败**（拒绝/重置连接）；NetworkChaos
`partition` 是**黑洞**（丢包，客户端等到超时）。两种都要记录，不要混为一谈。

---

## 8. 观察指标汇总

| 类别 | 命令 / 指标 |
|---|---|
| 探针 | `curl /readyz` 的 HTTP code + `checks[]`；`kubectl get endpoints` |
| 进程 | `kubectl -n agents-im-chaos get pods`；RESTARTS 只应因启动顺序发生，注入期间不应新增 |
| 日志 | `kubectl -n agents-im-chaos logs deploy/{api-gateway,msg-gateway,mcp-gateway,oauth,msg-rpc} --since=5m` |
| 指标 | `curl :port/metrics | grep -E 'gateway_session_cache_total|agents_im_group_member_cache_total|agents_im_relation_cache_total|agents_im_msg_cache_l1_total'` |
| 消息 | seq / `deduplicated` / `unreadCount` / `hasReadSeq` |
| 一致性 | `checks.sql`（0 行） |
| 生产 | `kubectl get pods -n agents-im -o wide` 的 RESTARTS/AGE 与演练前快照一致 |

---

## 9. 回滚（必须按顺序）

```bash
# 1) 先停故障
TOXI=http://127.0.0.1:18474
curl -sS -X POST "$TOXI/reset" | jq . || true     # 重新 enable 所有 proxy 并清空 toxics
for cr in drill-pg-outage-30s drill-redis-outage-60s drill-pg-latency-300ms drill-redis-latency-200ms; do
  kubectl -n agents-im-chaos delete networkchaos "$cr" --ignore-not-found 2>/dev/null || true
done
kubectl get networkchaos -A 2>/dev/null || true   # 不应再有 chaos namespace 的残留

# 2) 删除整个演练环境（唯一权威回滚）
kubectl delete namespace agents-im-chaos
kubectl get ns agents-im-chaos     # 期望 NotFound

# 3) 确认生产未受影响
kubectl get pods -n agents-im -o wide > /tmp/agents-im-after.txt
diff <(awk '{print $1,$4,$5}' /tmp/agents-im-before.txt) \
     <(awk '{print $1,$4,$5}' /tmp/agents-im-after.txt) || true
kubectl get pods -n agents-im --no-headers | awk '{print $1, "restarts=" $4}'
```

> 如果只想结束本次故障、保留环境，执行第 1 步即可。
> `delete namespace` 会删除 PVC 之外的 emptyDir 数据；本设计没有 PVC，删完即净。

---

## 10. Chaos Mesh 安装 / 校验（集群未装时）

先检查：

```bash
kubectl get crd networkchaos.chaos-mesh.org
```

未装时，若获批安装（**安装 CRD/ClusterRole 是集群级变更，必须单独审批**），推荐
namespace-scoped，进一步缩小爆炸半径：

```bash
helm repo add chaos-mesh https://charts.chaos-mesh.org
helm repo update
kubectl create ns chaos-mesh

cat > /tmp/chaos-mesh-values.yaml <<'EOF'
# 只允许在 agents-im-chaos 内做实验
clusterScoped: false
controllerManager:
  targetNamespace: agents-im-chaos
dnsServer:
  targetNamespace: agents-im-chaos
EOF

helm install chaos-mesh chaos-mesh/chaos-mesh -n chaos-mesh --version 2.8.9 \
  -f /tmp/chaos-mesh-values.yaml \
  --set chaosDaemon.runtime=containerd \
  --set chaosDaemon.socketPath=/run/k3s/containerd/containerd.sock
```

说明：

- k3s 的 containerd socket 是 `/run/k3s/containerd/containerd.sock`；写成
  `/run/containerd/containerd.sock` 会导致 `chaos-daemon` 起不来。
- 2.8.9 默认从 `cr.chaos-mesh.dev` 拉镜像；若该 registry 不可达，加
  `--set images.registry=ghcr.io`。
- 如果集群已有 Chaos Mesh（cluster-scoped 也可以），**不要重装**；本目录的
  `NetworkChaos` 仍然只选择 `agents-im-chaos` 的 pod，不会碰生产。
- 安装后验证：

```bash
kubectl get pods -n chaos-mesh -l app.kubernetes.io/instance=chaos-mesh
kubectl apply --dry-run=server -f deploy/chaos/network-chaos-pg.yaml
kubectl apply --dry-run=server -f deploy/chaos/network-chaos-redis.yaml
kubectl apply --dry-run=server -f deploy/chaos/latency-pg.yaml
kubectl apply --dry-run=server -f deploy/chaos/latency-redis.yaml
```

未安装且不获批时：**跳过 7.6**，用 Toxiproxy 完成 7.1–7.4；在报告里注明
“Chaos Mesh 未安装，N3 未执行”。

---

## 11. 验收标准

**静态（无需集群）**

- [ ] `kubectl kustomize deploy/k8s >/dev/null` 仍通过，`deploy/k8s` 无改动。
- [ ] `./deploy/chaos/render.sh` 退出码 0，输出无 `namespace: agents-im` /
      `hostNetwork: true` / `nodePort` / Ingress / ClusterIssuer / DaemonSet / PVC。
- [ ] 本目录所有 YAML 可被 `python3 -c 'yaml.safe_load_all'` 解析。
- [ ] 所有 Chaos Mesh 选择器都带 `namespaces: [agents-im-chaos]`。

**动态（集群可达）**

- [ ] `kubectl apply --dry-run=server`：namespace/middleware/toxiproxy 通过；
      Chaos Mesh CRD 已装时 4 个实验也通过。
- [ ] PG 断：`mcp-gateway` + `oauth` 在 ~15s 内 NotReady 且 Endpoints 清空；恢复后
      15s 内回 Ready；MCP 503（fail-closed）；消息/未读零损失。
- [ ] Redis 断：边缘认证 fail-closed（5xx），MCP 不受影响；恢复后 2s 内正常。
- [ ] 延迟：MCP 仅在 PG 延迟下变慢；Redis 延迟只影响 session/presence；无 5xx。
- [ ] `checks.sql` 每次都是 0 行。
- [ ] 生产 `agents-im` pod 的 RESTARTS 在演练窗口内不增加。

---

## 12. 风险与已知限制

1. **同节点资源竞争。** 虽然 quota 限制 1C/1Gi requests、4C/3Gi limits、0 PVC，
   但节点仍与生产共享。若 chaos 负载异常，OOM 可能波及生产。建议低峰执行，出现
   节点压力立即回滚。
2. **Chaos Mesh 的安装是集群级变更。** 即使使用 namespace-scoped 配置，CRD 和
   ClusterRole 仍是集群级；必须单独审批。已有 cluster-scoped 安装时，隔离依赖
   本目录选择器，不要把 `namespaces` 改成空或 `agents-im`。
3. **Toxiproxy 增加一跳。** 基线延迟与生产不完全可比；报告里把“注入前基线”作为
   对照，而不是拿生产数字直接比。
4. **Redis 断是边缘 fail-closed，不是优雅降级。** `api-gateway` 的 `/readyz` 不检查
   Redis，所以不会被摘流，客户端看到 5xx 而不是快速失败/降级；这是本次要记录的
   发现，不在演练中改代码。
5. **单副本 = 摘流即全断。** `mcp-gateway`/`oauth` 只有一个副本，PG 断时 Endpoints
   清空意味着对应路由 100% 不可用；这是预期，不是高可用验证。
6. **MCP 审计降级无法用“无 DB 行 token”直接演示。** 该 token 在 PG 正常时就是 401；
   PG 断开时 fail-closed 发生在审计之前。审计 best-effort 由代码保证，若需要实测，
   需额外造一个有效 `oauth_tokens` 行（本 runbook 不做）。
7. **复制 `ghcr-pull-secret` 会移动凭据。** 只允许在获批时做；优先新建只读 PAT。
8. **空库每次重建。** 迁移与造数都必须在每次演练前重跑；不要把演练库当持久环境。

---

## 13. 报告模板

```markdown
# Chaos drill report — <date> — <operator>

- Cluster/context: <...>
- Image tag: <sha>
- Chaos Mesh: installed <version> / not installed
- Window: <start> – <end>（≤5min/项）

| # | 故障 | 注入方式 | 实际时长 | /readyz 摘流 | MCP | 消息/未读 | 恢复 | 结论 |
|---|------|----------|----------|--------------|-----|-----------|------|------|
| 1 | PG 断 30s | Toxiproxy / NetworkChaos | | oauth+mcp 503；api/msg 200 | 503 fail-closed | 无新行；恢复后幂等 | | |
| 2 | Redis 断 60s | ... | | 无摘流；边缘 5xx | 不受影响 | 缓存 fail-open | | |
| 3 | Redis +200ms | ... | | 200 | 不变 | 延迟尖峰 | | |
| 4 | PG +300ms | ... | | 200（变慢） | +~300ms | 无 5xx | | |

- checks.sql violations: 0 / <rows>
- Production restart delta: 0 / <n>
- Findings / follow-ups:
- Rollback verified: namespace NotFound, proxies enabled, no NetworkChaos left
```
