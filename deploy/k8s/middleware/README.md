# 中间件 manifests（bootstrap 事实源）

集群内只保留两个单实例中间件：

- `postgres.yaml`：PostgreSQL 16（`local-path` 5Gi，`agents-im-secrets` 的
  `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB`）。
- `redis.yaml`：Redis 7（AOF，`local-path` 1Gi，`agents-im-secrets` 的 `REDIS_PASSWORD`）。

两者由 `scripts/bootstrap-server.sh` 在新服务器引导时与日志栈（`deploy/k8s/observability-logs.yaml`
的 Loki + Alloy）一起 apply；同时也在 `deploy/k8s/kustomization.yaml` 里，便于整体渲染。
应用部署（Drone）不管理中间件，避免误碰有状态服务。

历史：这些 manifests 源自 gitops 仓库 `agents_im-gitops/manifests/`（Argo CD 旁路已停用，
2026-06-10 服务器重装后以本目录为事实源）。4GB 单机目标形态曾使用云 PG/Redis/Kafka/COS
（`EXTERNAL_MIDDLEWARE=1`）；2026-11 收敛为 in-cluster 精简中间件。

已删除：`redpanda.yaml`（Kafka 链路整体移除，无 MQ）、`rustfs.yaml`（对象存储改用腾讯云 COS）、
`postgres-replica.yaml`（单节点无只读从库）。变更中间件需人工 `kubectl apply` 并评估数据影响；
变量清单与限制见 [`deploy/k8s/external-middleware.md`](../external-middleware.md)。
