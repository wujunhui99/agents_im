# 精简 in-cluster 中间件（PostgreSQL + Redis + Loki + Alloy）

目标机器是 2C4G Ubuntu + 单节点 k3s。集群内只保留四件中间件，全部单实例：

| 组件 | 形态 | 持久化 | 资源 requests |
| --- | --- | --- | --- |
| PostgreSQL | StatefulSet `postgres`，Service `postgres:5432` | `local-path` PVC 5Gi | 50m / 192Mi |
| Redis | StatefulSet `redis`（AOF），Service `redis:6379` | `local-path` PVC 1Gi | 25m / 64Mi |
| Loki | Deployment `loki`，单进程 / filesystem / `retention_period: 168h` + compactor | `local-path` PVC 8Gi | 50m / 192Mi |
| Alloy | DaemonSet，经 k8s API 采集所有 namespace 容器 stdout 写 Loki | emptyDir | 30m / 64Mi |

**已移除**：Grafana、Prometheus、OTel Collector、Tempo、Langfuse、Kafka/Redpanda、RustFS、
`postgres-replica`。没有消息队列；对象存储改用腾讯云 COS（S3 兼容，集群外）。日志只保留 7 天，
查询直接用 Loki HTTP API（`http://loki.agents-im.svc.cluster.local:3100`），不再有 Grafana UI。

## 部署

`deploy/k8s/kustomization.yaml` 已包含 `middleware/postgres.yaml`、`middleware/redis.yaml` 和
`observability-logs.yaml`，因此可以整体渲染。**应用 Deployment 不在本轮范围**，只 apply 中间件与日志栈：

```bash
kubectl apply -f deploy/k8s/namespace.yaml
kubectl apply -f deploy/k8s/middleware/postgres.yaml
kubectl apply -f deploy/k8s/middleware/redis.yaml
kubectl apply -f deploy/k8s/observability-logs.yaml
kubectl -n agents-im rollout status statefulset/postgres --timeout=300s
kubectl -n agents-im rollout status statefulset/redis --timeout=300s
kubectl -n agents-im rollout status deployment/loki --timeout=300s
kubectl -n agents-im rollout status daemonset/alloy --timeout=300s
```

新服务器由 `scripts/bootstrap-server.sh` 按同样顺序 apply，并调用 `scripts/migrate-postgres.sh`
跑迁移。所有 PVC 使用 k3s 自带 `local-path` StorageClass（默认）。

### 镜像拉取（腾讯云 CVM）

这些镜像来自 Docker Hub（`postgres:16-alpine`、`redis:7-alpine`、`grafana/loki:3.3.2`、
`grafana/alloy:v1.5.1`）；腾讯云 CVM 直连 `registry-1.docker.io` 会 i/o timeout。节点上需配置
Docker Hub mirror（实测 `mirror.ccs.tencentyun.com` 可用）：

```yaml
# /etc/rancher/k3s/registries.yaml
mirrors:
  docker.io:
    endpoint:
      - "https://mirror.ccs.tencentyun.com"
```

改完 `sudo systemctl restart k3s`（单节点会重启 kube-system Pod；有应用时需评估中断）。

## 环境变量

`agents-im-config` ConfigMap（`deploy/k8s/configmap.yaml`）：

| 变量 | 值 | 说明 |
| --- | --- | --- |
| `REDIS_ADDR` | `redis.agents-im.svc.cluster.local:6379` | 集群内 Redis Service |
| `REDIS_DB` | `0` | Redis 逻辑库编号 |
| `OBJECT_STORAGE_BUCKET_LOOKUP` | `virtual` | COS 需要 virtual-hosted-style bucket 寻址 |

`DATABASE_URL` 含口令，只能放 Secret，值固定为：

```
postgres://agents_im:<POSTGRES_PASSWORD>@postgres.agents-im.svc.cluster.local:5432/agents_im?sslmode=disable
```

库名/用户与 `deploy/k8s/middleware/postgres.yaml` 读取的 `agents-im-secrets` keys 对齐：

| Secret key | 用途 |
| --- | --- |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | postgres 容器 initdb 与就绪探针 |
| `DATABASE_URL` | 应用与 `scripts/migrate-postgres.sh` 的 DSN（与上面三个值一致） |
| `REDIS_PASSWORD` | redis `--requirepass` 与就绪探针 |

`agents-im-secrets` 其余对象存储变量（真实值不要提交，`deploy/k8s/secrets.example.yaml` 只是结构参考）：

| 变量 | 说明 |
| --- | --- |
| `OBJECT_STORAGE_DRIVER` | `s3`（腾讯云 COS 走 S3 兼容协议） |
| `OBJECT_STORAGE_ENDPOINT` | 服务端访问地址，如 `cos.ap-guangzhou.myqcloud.com`（不带 `https://`） |
| `OBJECT_STORAGE_EXTERNAL_ENDPOINT` | 浏览器预签名 URL 地址（COS 默认域名或 CDN 域名） |
| `OBJECT_STORAGE_BUCKET` | COS 存储桶名，格式 `<bucket>-<APPID>` |
| `OBJECT_STORAGE_REGION` | 如 `ap-guangzhou` |
| `OBJECT_STORAGE_USE_SSL` / `OBJECT_STORAGE_EXTERNAL_USE_SSL` | 公网 endpoint 用 `true` |
| `OBJECT_STORAGE_ACCESS_KEY_ID` / `OBJECT_STORAGE_SECRET_ACCESS_KEY` | COS SecretId / SecretKey（最小权限：仅该 bucket 读写） |

迁移：

```bash
# bootstrap 内部已调用；手工重跑：
DATABASE_URL='postgres://agents_im:...@postgres.agents-im.svc.cluster.local:5432/agents_im?sslmode=disable' \
  bash scripts/migrate-postgres.sh --host-psql
```

## 客户端能力限制

### 无消息队列

Kafka/Redpanda 已从清单和 `deploy/k8s/etc/*.yaml` 中删除，代码侧消息链路直连
PostgreSQL/Redis（下一轮 7 单元部署）。不要再把 `Kafka:` 配置段或 `KAFKA_BROKERS` 加回来。

### Redis：没有 TLS、没有用户名

`pkg/config/config.go` 的 `RedisConfig` 只有 `Addr` / `Password` / `DB`，go-redis 客户端没有
TLS / ACL username 配置位。本形态使用 ClusterIP 明文 + `requirepass`，仅限单租户集群内访问。

### PostgreSQL：单实例、标准 DSN

`DATABASE_URL` 走 pgx，`sslmode=disable` 仅限集群内 Service 访问。单实例无 HA；数据在节点
`local-path` PVC 上，重建节点前必须备份。

### 对象存储（腾讯云 COS）

`OBJECT_STORAGE_DRIVER=s3` 与旧 RustFS 走同一个 minio-go S3 客户端（SigV4）：

- 服务端 `OBJECT_STORAGE_ENDPOINT=cos.<region>.myqcloud.com`，`OBJECT_STORAGE_USE_SSL=true`；
  k3s 节点需能访问该域名（或使用同地域内网 endpoint）。
- 浏览器上传/下载走预签名 URL：`OBJECT_STORAGE_EXTERNAL_ENDPOINT` 填对外可访问域名，
  bucket 配好 CORS（允许站点 origin 的 PUT/GET）。
- `OBJECT_STORAGE_BUCKET` 必须是 `<bucket>-<APPID>`，Region 与 bucket 地域一致。
- bucket 保持私有读，鉴权靠预签名；不要把 AK/SK 写进 ConfigMap 或镜像。

## 上线检查

```bash
kubectl kustomize deploy/k8s > /tmp/rendered.yaml             # 渲染通过
kubectl -n agents-im get pods                                 # postgres/redis/loki/alloy Running
kubectl -n agents-im get pvc                                  # 全部 Bound（local-path）
kubectl -n agents-im exec statefulset/postgres -- \
  sh -c 'pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"'    # 就绪
kubectl -n agents-im exec statefulset/redis -- \
  sh -c 'redis-cli -a "$REDIS_PASSWORD" --no-auth-warning ping'  # PONG
kubectl -n agents-im logs deployment/loki --tail=20
kubectl -n agents-im logs daemonset/alloy --tail=20
```

日志保留 168h 由 Loki `limits_config.retention_period` + `compactor.retention_enabled`
共同生效（`delete_request_store: filesystem`）；metrics/tracing/LLM 观测入口不再存在。
