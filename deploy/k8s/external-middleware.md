# 中间件外置（云 PG / Redis / Kafka / COS）准备

目标机器是 2C4G Ubuntu + 单节点 k3s，集群只跑应用和日志链路（Loki/Alloy/Grafana）。
PostgreSQL、Redis、Kafka、对象存储改用云服务，`deploy/k8s/middleware/*` 保留在仓库里
（回滚 / 本地参考），但外置部署时不再 apply。

脚本 `scripts/bootstrap-server.sh` 支持 `EXTERNAL_MIDDLEWARE=1`：跳过
`deploy/k8s/middleware/*` 的 apply/rollout，跳过依赖集群内 PG/RustFS 的 langfuse 库与
media bucket 初始化，并使用外部 `DATABASE_URL` 跑迁移。不带该变量时行为和以前一致。

## 环境变量清单

`agents-im-config` ConfigMap（`deploy/k8s/configmap.yaml`）里的占位值上线前必须改：

| 变量 | 当前值 | 说明 |
| --- | --- | --- |
| `REDIS_ADDR` | `CHANGE_ME-redis:6379` | 云 Redis 的 **VPC 内**地址（host:port） |
| `REDIS_DB` | `0` | Redis 逻辑库编号 |
| `KAFKA_BROKERS` | `CHANGE_ME-kafka:9092` | Kafka bootstrap brokers，逗号分隔；各服务 `deploy/k8s/etc/*.yaml` 的 `Kafka.Brokers` 读取该变量 |

`agents-im-secrets` Secret（`deploy/k8s/secrets.example.yaml` 是结构参考，真实值不要提交）：

| 变量 | 说明 |
| --- | --- |
| `DATABASE_URL` | 云 PG DSN，`postgres://user:pass@host:5432/agents_im?sslmode=require`；迁移与应用共用 |
| `REDIS_PASSWORD` | 云 Redis 密码；无密码实例留空字符串 |
| `OBJECT_STORAGE_DRIVER` | `s3`（S3 兼容，含腾讯云 COS）；`memory` 只用于本地测试 |
| `OBJECT_STORAGE_ENDPOINT` | 服务端访问地址，如 `cos.ap-guangzhou.myqcloud.com`（不带 `https://`） |
| `OBJECT_STORAGE_EXTERNAL_ENDPOINT` | 浏览器预签名 URL 的地址；可与内网 endpoint 不同（如 CDN 域名） |
| `OBJECT_STORAGE_BUCKET` | COS 存储桶名，格式 `<bucket>-<APPID>` |
| `OBJECT_STORAGE_REGION` | 如 `ap-guangzhou` |
| `OBJECT_STORAGE_USE_SSL` | 服务端到 COS 是否 HTTPS，公网 endpoint 用 `true` |
| `OBJECT_STORAGE_EXTERNAL_USE_SSL` | 预签名 URL 是否 HTTPS，公网域名用 `true` |
| `OBJECT_STORAGE_ACCESS_KEY_ID` / `OBJECT_STORAGE_SECRET_ACCESS_KEY` | COS 的 SecretId / SecretKey（最小权限：仅该 bucket 读写） |

`DATABASE_URL` 同时用于 `scripts/migrate-postgres.sh`。使用外置中间件时把上述值写进
`/opt/agents-im/secrets.env`（0600）或部署环境变量，再执行：

```bash
EXTERNAL_MIDDLEWARE=1 ADMIN_BOOTSTRAP_PASSWORD='[REDACTED]' ./scripts/bootstrap-server.sh
# 或跳过 bootstrap 的迁移步骤，手工：
DATABASE_URL='postgres://...' bash scripts/migrate-postgres.sh --host-psql
```

`deploy/k8s/middleware/*` 下的 PG/Redis/Redpanda/RustFS 清单**没有**被删除，回滚到集群内
中间件时去掉 `EXTERNAL_MIDDLEWARE=1` 重新 bootstrap 即可。

## 客户端能力限制（选型前必读）

当前代码的客户端只实现了最基础的连接方式，很多云厂商默认接入方式**直接用不了**：

### Kafka：没有 SASL / TLS

`pkg/messaging/kafka.go` 的 franz-go 客户端只传了 `kgo.SeedBrokers(...)`，没有
`kgo.SASL(...)` / `kgo.DialTLSConfig(...)` 选项，也没有对应的配置字段或环境变量。

- 可选：VPC 内 PLAINTEXT、免认证的 Kafka 接入（例如腾讯云 CKafka 的 VPC 内网
  `PLAINTEXT` 访问方式）。
- 不可用：需要 SASL/SCRAM、SASL/PLAIN 或 TLS（含 mTLS）的接入方式。要么让云厂商关闭认证
  并走 VPC 内网，要么先改代码给 franz-go 加 SASL/TLS 配置（属于代码变更，不在本次部署清单内）。

### Redis：没有 TLS、没有用户名

`pkg/config/config.go` 的 `RedisConfig` 只有 `Addr` / `Password` / `DB` 三个字段，
go-redis 客户端也没有开启 TLS 或 ACL username 的位置。

- 可选：VPC 内网、明文 TCP、仅密码（或免密）的 Redis 接入。
- 不可用：强制 TLS、Redis 6 ACL 用户名 + 密码、需要 TLS 证书校验的实例。需要时先改代码
  （给 `RedisConfig` 加 `TLS`/`Username` 并接到 `redis.Options`），或选择云厂商提供的
  免 TLS VPC 内网接入。

### PostgreSQL：只支持标准 DSN

`DATABASE_URL` 走 pgx，`sslmode=require` / `verify-full` 可用；连接池参数由应用侧控制。
云 PG 需放通 k3s 节点到 5432 的安全组，并在迁移前创建 `agents_im` 库。

### 对象存储（腾讯云 COS）

`OBJECT_STORAGE_DRIVER=s3` 与 `rustfs` 走同一个 minio-go S3 客户端（SigV4）。COS 按
S3 兼容方式接入：

- 服务端 `OBJECT_STORAGE_ENDPOINT=cos.<region>.myqcloud.com`，`OBJECT_STORAGE_USE_SSL=true`；
  k3s 节点需能访问该域名（或使用同地域内网 endpoint）。
- 浏览器上传/下载走预签名 URL：`OBJECT_STORAGE_EXTERNAL_ENDPOINT` 填对外可访问的域名
  （COS 默认域名或 CDN），并给 bucket 配好 CORS（允许站点 origin 的 PUT/GET）。
- `OBJECT_STORAGE_BUCKET` 必须是 `<bucket>-<APPID>`，Region 与 bucket 所在地域一致。
- bucket 保持私有读，鉴权靠预签名；不要把 AK/SK 写进 ConfigMap 或镜像。
- 迁到 COS 后，ingress 里的 `rustfs.agenticim.xyz` 控制台和 `/agents-im-media` → `agents-im-oss`
  路由不再有后端；确认媒体改走预签名 URL 后可以删除这两条规则（本次未删，避免影响主域名路由）。

## 上线检查

```bash
kubectl kustomize deploy/k8s > /tmp/rendered.yaml   # 渲染通过
kubectl -n agents-im get configmap agents-im-config -o yaml   # REDIS_ADDR / KAFKA_BROKERS 已替换
kubectl -n agents-im get secret agents-im-secrets -o jsonpath='{.data.DATABASE_URL}' | base64 -d   # 不打印真实值
```

日志链路只保留 Loki + Alloy + Grafana（7 天），metrics/tracing/LLM 观测已从
`deploy/k8s/kustomization.yaml` 移除；不要再把 `prometheus-grafana.yaml` / `tempo.yaml` /
`otel-collector.yaml` / `langfuse.yaml` 加回来。
