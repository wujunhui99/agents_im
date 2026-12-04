# 混沌演练交付报告（隔离 `agents-im-chaos`）

日期：2026-12-05
分支：`refactor/claude/issue-704-chaos`（基于 `022017ae`）
Worktree：`/tmp/wt-chaos`

## 1. 执行结论

| 项 | 结果 |
|---|---|
| 是否实际注入故障 | **否** |
| 原因 | 执行环境到集群的网络不可达：SSH `207.57.131.50:9093` 超时；Kubernetes API `207.57.131.50:6443` 超时（`kubectl get ns` 20s 超时，exit 124）；`nc` 两个端口均失败 |
| 是否确认集群装了 Chaos Mesh | **无法确认**（集群不可达） |
| 是否在 `agents-im` 做了任何写操作 | **否**（没有对生产 namespace 执行 apply/patch/delete；仅设计了只读检查命令） |
| 生产是否受影响 | 未连接，无影响 |
| 交付物 | `deploy/chaos/` 清单 + runbook + 一致性 SQL + 渲染/隔离校验脚本 |

> 说明：默认 kubectl context 指向一个 AWS EKS 集群且 SSO 已过期。本报告中没有对
> 任何集群执行 apply。离线命令 `kubectl kustomize` 不访问集群。

## 2. 已完成并验证的项

### 2.1 基线未受影响

```text
$ kubectl kustomize deploy/k8s >/dev/null
exit=0
```

`deploy/k8s/**` 没有任何改动（`git status` 只显示 `deploy/chaos/**` 新增）。

### 2.2 隔离应用清单可渲染，且不含生产引用

```text
$ CHAOS_IMAGE_TAG=deadbeef ./deploy/chaos/render.sh > /tmp/chaos-app.yaml
render OK: isolated app overlay (namespace agents-im-chaos only)
exit=0
```

`render.sh` 内置的拒绝条件（任一命中即失败）：

- `namespace: agents-im`（精确匹配）
- `agents-im.svc.cluster.local`
- `hostNetwork: true`
- `nodePort:`
- `Ingress` / `ClusterIssuer` / `DaemonSet` / `PersistentVolumeClaim`
- 未替换的 `__IMAGE_TAG_REQUIRED__`

渲染结果：29 个资源，全部 `namespace: agents-im-chaos`；`web` Service 为
ClusterIP；所有 Deployment `hostNetwork: false`；`msg-rpc` 的
`Gateway.Target` 为 `msg-gateway-headless.agents-im-chaos.svc.cluster.local:9101`。

### 2.3 YAML 语法

`deploy/chaos/**/*.yaml` 共 11 个文件，全部通过 `yaml.safe_load_all` 解析。

### 2.4 Chaos Mesh CR 结构校验（离线）

使用官方 `v2.8.9` 的 `networkchaos.chaos-mesh.org` CRD OpenAPI schema
（`https://mirrors.chaos-mesh.org/v2.8.9/crd.yaml`）对 4 个 CR 做 Draft7 校验：

```text
deploy/chaos/network-chaos-pg.yaml OK
deploy/chaos/network-chaos-redis.yaml OK
deploy/chaos/latency-redis.yaml OK
deploy/chaos/latency-pg.yaml OK
```

这只能证明字段/类型符合 CRD schema，**不能替代 `kubectl apply --dry-run=server`**
（需要控制器/CRD 实际安装）。

### 2.5 资源配额自洽

按渲染结果统计（排除 replicas=0）：

- limits：CPU 3700m ≤ quota 4000m；memory 2944Mi ≤ quota 3072Mi
- requests：约 704Mi ≤ 1Gi
- 无 PVC（quota `persistentvolumeclaims: "0"`）
- 无 NodePort、无 hostNetwork

## 3. 未执行的原因与待办

阻塞点只有一个：**无法连通目标 k3s 集群**。

```text
$ ssh -p 9093 -o ConnectTimeout=15 root@207.57.131.50 'echo ok'
ssh: connect to host 207.57.131.50 port 9093: Operation timed out

$ kubectl --kubeconfig ~/.kube/agents-im-k3s.yaml get ns
# 20s timeout, exit 124

$ nc -z -G 5 207.57.131.50 6443   # exit 1
$ nc -z -G 5 207.57.131.50 22     # exit 1
```

网络恢复后按 `runbook.md` 执行：

1. `kubectl apply --dry-run=server` 校验 namespace/middleware/toxiproxy；
2. `kubectl get crd networkchaos.chaos-mesh.org` 判断 Chaos Mesh 是否已装；
   未装则按 runbook 第 10 节申请安装（cluster-scoped 变更，需单独审批），
   不获批就只走 Toxiproxy 路径；
3. 完成 PG 30s / Redis 60s / Redis +200ms / PG +300ms 四项注入；
4. 每次跑 `checks.sql`，记录 `readyz`、Endpoints、MCP 状态码、消息/未读；
5. `kubectl delete namespace agents-im-chaos` 回滚，并对比生产 pod 重启数。

## 4. 静态代码审查发现（演练要验证/记录的预期）

1. **`/readyz` 依赖覆盖不均**：只有 `mcp-gateway` 与 `oauth` 检查 PostgreSQL；
   `api-gateway`/`msg-gateway`/`identity-rpc`/`social-rpc`/`msg-rpc` 不检查
   PG/Redis，故障时仍 Ready。PG 断时后三者不会被摘流，调用方收到 gRPC 错误。
2. **Redis 断是边缘 fail-closed**：`SessionStore.Validate` 读失败返回
   `Internal`，认证请求 5xx；2s 正向缓存过期后全面失败。`api-gateway` 的
   `/readyz` 不查 Redis，因此不会摘流，客户端看到 5xx 而不是被快速失败。
   这是本次最重要的观察项，不在演练中改代码。
3. **MCP 对 PG fail-closed**：撤销查询失败 → 503；审计写失败只记日志、工具调用
   继续（best-effort 降级）。MCP 不依赖 Redis。
4. **msg-rpc 缓存 fail-open**：群成员/好友缓存 Redis 错误当 miss，回源
   `social-rpc`，不会拒绝消息；Redis 断时消息写只有在请求能过边缘（缓存命中或
   已建立的 WS）时才可观察。
5. **消息幂等/seq**：`(sender_account_id, client_msg_id)` 唯一；drill 的
   `SegmentSize=0` 保证 seq 连续；`checks.sql` 覆盖 max_seq、gap、last_message_id、
   未读越界、孤儿消息、重复 client_msg_id、缺失 sender state。

## 5. 风险

| 风险 | 缓解 |
|---|---|
| 单节点与生产共享 CPU/内存 | quota 1C/1Gi requests、4C/3Gi limits、20 pods；LimitRange；低峰执行；生产 pod 重启即回滚 |
| 端口/网络冲突 | 全部 `hostNetwork: false`；web NodePort patch 成 ClusterIP；render 断言拒绝 NodePort/hostNetwork |
| 演练消息误推到生产 | `msg-rpc` 的 Gateway target 改到 chaos headless；render 断言拒绝 `agents-im.svc.cluster.local` |
| 复制 `ghcr-pull-secret` 泄露凭据 | 仅在获批时只读复制；优先新建只读 PAT；不打印 secret |
| Chaos Mesh 安装是集群级变更 | 默认不安装；需要时 namespace-scoped values，单独审批 |
| Toxiproxy 增加一跳，基线不可比 | 报告以“注入前基线”为对照，不拿生产数字直接比较 |
| PG/Redis pod 重启会丢 emptyDir 数据 | 视为演练无效，立即回滚重建；不依赖持久化 |
| 单副本服务摘流即全断 | 明确这是可用性边界，不是 HA 验证 |

## 6. 变更清单

```
deploy/chaos/namespace.yaml              # namespace + quota + limitrange
deploy/chaos/middleware.yaml             # 临时 PG/Redis（emptyDir）
deploy/chaos/toxiproxy.yaml              # 故障注入代理 + 配置
deploy/chaos/app/kustomization.yaml      # 隔离应用 overlay（选择性 base 文件）
deploy/chaos/app/etc/msg-rpc.yaml        # 唯一差异：chaos headless DNS
deploy/chaos/network-chaos-pg.yaml       # Chaos Mesh PG 30s partition
deploy/chaos/network-chaos-redis.yaml    # Chaos Mesh Redis 60s partition
deploy/chaos/latency-pg.yaml             # Chaos Mesh PG +300ms
deploy/chaos/latency-redis.yaml          # Chaos Mesh Redis +200ms
deploy/chaos/checks.sql                  # 消息/未读一致性校验
deploy/chaos/render.sh                   # 渲染 + 隔离断言
deploy/chaos/runbook.md                  # 步骤/观察/回滚/红线
deploy/chaos/report.md                   # 本文件
```

Commit：`test(chaos): add isolated chaos drill manifests`
Author：`wujunhui99 <wujunhui99@users.noreply.github.com>`
