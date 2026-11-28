# 精简中间件部署内存记录（腾讯云 1.15.121.36）

目标：把单节点 k3s 中间件收敛为 **PostgreSQL（单实例）+ Redis + Loki + Alloy**，
移除 Grafana / Redpanda(Kafka) / RustFS / Prometheus / OTel / Tempo / Langfuse，记录部署前后内存变化。

- 主机：`ubuntu@1.15.121.36`（VM-0-16-ubuntu，Ubuntu 24.04，2 vCPU / 3.6 GiB）
- k3s：`v1.37.2+k3s1`，单节点 control-plane，StorageClass `local-path`（默认）
- 采样时间均为 Asia/Shanghai（CST，UTC+8）；k8s/容器日志里的 UTC 时间 +8 即为下表时间
- 无 metrics-server：`kubectl top` 不可用，单 Pod 内存用 `sudo crictl stats`（RSS/working set）

## 采样命令

```bash
free -m
uptime
df -h /
sudo k3s kubectl get pods -A -o wide
sudo k3s kubectl top pods -A 2>/dev/null || echo "no metrics-server"
sudo crictl stats 2>/dev/null | head -30        # 无 metrics-server 时的单容器内存
sudo crictl ps                                    # 容器 ID -> Pod 映射
```

## 1. 基线（空集群，部署前）

采样时间：**2026-11-28T13:12:57+08:00**（此时 `agents-im` 无任何 Pod/PVC/Secret）

```
free -m
               total        used        free      shared  buff/cache   available
Mem:            3659        1194         245           2        2507        2465
Swap:           1987         110        1877

uptime
 13:12:57 up 19:04,  1 user,  load average: 0.14, 0.08, 0.05

df -h /
/dev/vda2        59G   14G   44G  24% /

sudo k3s kubectl get pods -A -o wide
NAMESPACE     NAME                                      READY   STATUS      AGE
kube-system   coredns-5dbf76d6d-2dpw8                   1/1     Running     18h
kube-system   helm-install-gateway-api-crd-dp7gb        0/1     Completed   18h
kube-system   helm-install-traefik-crd-88f2k            0/1     Completed   18h
kube-system   helm-install-traefik-ptw58                0/1     Completed   18h
kube-system   local-path-provisioner-74cbfddf54-fpn4t   1/1     Running     18h
kube-system   svclb-traefik-20a21dbf-gpwgp              2/2     Running     18h
kube-system   traefik-84d45b5dc4-vmfrl                  1/1     Running     18h

sudo k3s kubectl top pods -A
no metrics-server

sudo crictl stats
CONTAINER           NAME                     MEM
3aba51ae7e258       lb-tcp-80                344.1kB
55f7fe2a3994f       coredns                  27.92MB
60db2d20c7947       traefik                  43.58MB
95e1ca66a0100       lb-tcp-443               331.8kB
c37941ccaea25       local-path-provisioner   13.93MB
```

## 2. 部署前复采样（registry mirror + k3s 重启后）

`docker.io` 直连超时，为拉取 `postgres:16-alpine` / `redis:7-alpine` / `grafana/loki:3.3.2` /
`grafana/alloy:v1.5.1`，在服务器写了 `/etc/rancher/k3s/registries.yaml`（docker.io →
`https://mirror.ccs.tencentyun.com`）并重启 k3s。重启使 kube-system Pod 全部重建，RSS 基线
因此略变；下表同时给出该「部署前复采样」作为更干净的中间件增量基准。

采样时间：**2026-11-28T13:19:59+08:00**（`agents-im` 仍无工作负载）

```
free -m
               total        used        free      shared  buff/cache   available
Mem:            3659        1134         122           2        2693        2525
Swap:           1987          68        1919
```

## 3. 部署 PostgreSQL + Redis 后

执行（只 apply 中间件，不 apply 应用 Deployment）：

```bash
sudo k3s kubectl apply -f deploy/k8s/middleware/postgres.yaml
sudo k3s kubectl apply -f deploy/k8s/middleware/redis.yaml
sudo k3s kubectl -n agents-im rollout status statefulset/postgres --timeout=240s
sudo k3s kubectl -n agents-im rollout status statefulset/redis --timeout=180s
```

凭据经 `agents-im-secrets`（`POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` /
`REDIS_PASSWORD` / `DATABASE_URL`），密码在服务器上用 `openssl rand` 现场生成、直接写入
Secret，不落盘。

采样时间：**2026-11-28T13:20:46+08:00**

```
free -m
               total        used        free      shared  buff/cache   available
Mem:            3659        1231         148          14        2583        2428
Swap:           1987          68        1919

sudo k3s kubectl get pods -n agents-im
postgres-0   1/1   Running   0   21s
redis-0      1/1   Running   0   21s

sudo k3s kubectl get pvc -n agents-im
data-postgres-0   Bound   5Gi   local-path
data-redis-0      Bound   1Gi   local-path

sudo crictl stats
3e4bd46d2c51   postgres   27.8MB
590abf86618a8  redis       8.909MB
```

连通性：`pg_isready` → `accepting connections`；`redis-cli ping` → `PONG`。

## 4. 部署 Loki + Alloy 后（最终态）

执行：

```bash
sudo k3s kubectl apply -f deploy/k8s/observability-logs.yaml
sudo k3s kubectl -n agents-im rollout status deployment/loki --timeout=240s
sudo k3s kubectl -n agents-im rollout status daemonset/alloy --timeout=180s
```

采样时间：**2026-11-28T13:22:54+08:00**（部署后约 2 分钟）

```
free -m
               total        used        free      shared  buff/cache   available
Mem:            3659        1376         128          17        2460        2283
Swap:           1987          68        1919

sudo k3s kubectl get pods -A
agents-im   alloy-62gnl     1/1   Running   0
agents-im   loki-7f6644d7fb-hsngj  1/1   Running   0
agents-im   postgres-0     1/1   Running   0
agents-im   redis-0        1/1   Running   0
（其余为 kube-system 系统 Pod）

sudo k3s kubectl get pvc -n agents-im
data-postgres-0   Bound   5Gi   local-path
data-redis-0      Bound   1Gi   local-path
loki-data         Bound   8Gi   local-path

sudo crictl stats
3bed32bf83b0c   loki       80.03MB
3e4bd46d2c51c   postgres   30.99MB
590abf86618a8   redis       9.159MB
b888a6316bca6   alloy     177.5MB
55f7fe2a3994f   coredns    38.06MB
60db2d20c7947   traefik    55.07MB
c37941ccaea25   local-path-provisioner  28.86MB
```

节点状态：`Ready`，`MemoryPressure=False`、`DiskPressure=False`、`PIDPressure=False`；
4 个新 Pod 均 `RESTARTS=0`。

部署 5 分钟后（13:26:29）复采样：`used 1369 / free 132 / buff/cache 2463 / available 2290`；
Alloy 167.5MB、Loki 80.4MB、postgres 31.1MB、redis 9.16MB；最后一次推送告警在 13:22:08，
之后无新增告警。

## 5. 内存对比

主机口径（`free -m`，MiB）：

| 阶段 | 采样时间 | used | free | buff/cache | available | 相对空集群 Δused | 相对空集群 Δavailable |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 基线（空集群，改配置前） | 13:12:57 | 1194 | 245 | 2507 | 2465 | — | — |
| 部署前复采样（k3s 重启后） | 13:19:59 | 1134 | 122 | 2693 | 2525 | -60 | +60 |
| + PostgreSQL + Redis | 13:20:46 | 1231 | 148 | 2583 | 2428 | **+37** | **-37** |
| + Loki + Alloy（部署后 2 分钟） | 13:22:54 | 1376 | 128 | 2460 | 2283 | **+182** | **-182** |
| + Loki + Alloy（5 分钟后复采样） | 13:26:29 | 1369 | 132 | 2463 | 2290 | **+175** | **-175** |

- 相对「部署前复采样」的中间件净增量：**used +235 MiB（1134 → 1369），available −235 MiB（2525 → 2290）**。
  与基线口径的 +175 MiB 差异来自 k3s 重启后系统 Pod（coredns/traefik/local-path-provisioner）
  常驻内存约 +36 MiB 以及 buff/cache 口径变化。
- 最终剩余可用内存：**2290 MiB（约占 3659 MiB 的 63%）**；swap 1987 MiB 中仅用 68 MiB。
- 根分区：59G，已用 15G（26%），剩余 42G；三个 PVC 合计 14Gi 逻辑容量（local-path）。

单容器口径（`crictl stats`，最终采样）：

| 组件 | request | limit | 实测 MEM | 说明 |
| --- | --- | --- | --- | --- |
| postgres | 50m / 192Mi | 512Mi | 31.1MB | 单实例，空库 |
| redis | 25m / 64Mi | 256Mi | 9.16MB | 单实例 AOF，空库 |
| loki | 50m / 192Mi | 384Mi | 80.4MB | 单进程 filesystem，含 64Mi 查询缓存上限 |
| alloy | 30m / 64Mi | 256Mi | 167.5MB | DaemonSet，采集全部 namespace 容器 stdout |
| **合计** | 155m / 512Mi | 1408Mi | **≈288MB** | requests 合计 512Mi |

> 注意：Alloy 实测 **167.5–177.5MB**，显著高于 64Mi request，接近 256Mi limit。当前只采集 7 个系统
> Pod 的日志；下一轮 7 单元应用 + web 上线后日志量/尾随流会增多，存在触碰 limit 被 OOMKill
> 的风险。若复现，优先把 Alloy limit 提到 384Mi（节点仍有 2.2GiB 可用）或缩小采集范围。

## 6. 部署过程中遇到的问题

1. **docker.io 不可达**：`crictl pull docker.io/library/redis:7-alpine` 报
   `dial tcp 80.87.199.46:443: i/o timeout`。写入 `/etc/rancher/k3s/registries.yaml`
   指向 `mirror.ccs.tencentyun.com` 并重启 k3s 后，四个镜像全部可拉取。
   服务器上的 `/opt/agents-im` 是另一并行分支的工作区（`refactor/claude/issue-704-gateway-consolidation`），
   未改动它；本轮清单按文件传输到 `/tmp/deploy-slim/` 后 apply。
2. **Loki/Alloy 冷启动初期推送超时**：Alloy 启动后 13:21:16–13:22:08 出现 5 次
   `error sending batch ... context deadline exceeded`（首轮要回放各容器历史 stdout，
   批次大且 Loki ingester 刚完成 ring 加入）。约 1 分钟后自行恢复，此后无新告警；
   `GET /loki/api/v1/query_range?query={namespace="agents-im"}` 已能查到日志。
   如需消除冷启动告警，可给 `loki.write` 调大 `batch_wait`/`timeout` 或缩小首轮采集范围。
3. **没有 metrics-server**：无法用 `kubectl top`，单 Pod 内存以 `crictl stats` 为准
   （因此上表是容器 working set，不是 kubelet 的 request/limit 统计）。
4. **Grafana/RustFS 相关遗留**：`deploy/k8s/ingress.yaml` 仍有 `grafana.agenticim.xyz`
   与 `rustfs.agenticim.xyz` 路由、`services.yaml` 仍有 `agents-im-oss`（selector `app: rustfs`）。
   本轮按要求未改应用相关清单，这些路由现在没有后端（503），应在下一轮应用部署时清理。
