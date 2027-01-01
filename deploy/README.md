# agents_im Deployment

适用场景：修改或排查 Drone、k3s manifest、生产部署、rollout、运行时观测和部署后验证。

本项目是单节点 k3s 部署：

- 目标形态是 2C4G 单机 k3s：只运行 Go API/RPC/worker、Web、日志链路（Loki/Alloy/Grafana，7 天），
  以及 **Drone CI 本体**（namespace `drone`，见 `deploy/k8s/drone/README.md`）。metrics/tracing/LLM
  观测与 Python 代码执行已关闭。
- PostgreSQL/Redis/Kafka/对象存储使用云服务，环境变量与选型限制见
  [`deploy/k8s/external-middleware.md`](k8s/external-middleware.md)；`EXTERNAL_MIDDLEWARE=1` 时
  bootstrap 跳过集群内中间件。
- 集群内中间件 manifests 仍保留在 `deploy/k8s/middleware/`（回滚/参考），**不在 kustomization 内**，
  由 bootstrap 应用、人工运维（见 `deploy/k8s/middleware/README.md`）；docker compose 中间件已退役。
- Drone 负责 PR 验证和 `main` 部署；CI/CD 入口是 `.drone.yml`。
- 应用 namespace 是 `agents-im`；镜像发布到 `ghcr.io/wujunhui99/agents_im`。

## Bootstrap

新服务器（已装 k3s + docker）从仓库根目录执行：

```bash
# 先把第三方凭据写入 /opt/agents-im/creds.env（0600），键名见脚本头注释
# ADMIN_BOOTSTRAP_EMAIL / ADMIN_BOOTSTRAP_PASSWORD：管理员控制台账号与密码
# （邮箱验证码仍可备用登录；密码由该 secret 配置，更新后重启 api-gateway 即轮换）
ADMIN_BOOTSTRAP_EMAIL='admin@example.com' ADMIN_BOOTSTRAP_PASSWORD='[REDACTED]' ./scripts/bootstrap-server.sh

# 中间件用云服务时（跳过 deploy/k8s/middleware/*，DATABASE_URL 由 secrets.env 提供）：
EXTERNAL_MIDDLEWARE=1 ADMIN_BOOTSTRAP_EMAIL='admin@example.com' ADMIN_BOOTSTRAP_PASSWORD='[REDACTED]' ./scripts/bootstrap-server.sh
```

脚本完成：生成 `/opt/agents-im/secrets.env`（全新随机密码）、cert-manager + Let's Encrypt issuer、
`agents-im-secrets` 等 k8s secret、k8s 中间件（PG/Redis/RustFS）、langfuse 库与 media bucket、
数据库迁移、Drone server/runner。收尾的人工步骤（OAuth 登录、仓库激活/trusted/secrets、首次全量
部署）见脚本结尾输出。真实 secret 只能保存在服务器、k3s Secret 或 Drone repository secrets 中，
文档、Issue、PR 和聊天里只写 `[REDACTED]`。

## Reviewer password login（issue #796，默认关闭）

仅用于市场评审窗口：让**一个**指定的 `account_type=test` 测试账号在专用页面
`https://agtim.io/review-login` 用邮箱 + 密码登录，无需邮箱验证码/MFA；普通用户、
管理员和 Agent 账号一律拒绝，管理员控制台密码登录不变。评审账号登录后再连接
OAuth，共享 SSO 会话与邮箱验证码登录一致。

- 环境变量（占位值见 `.env.example` 与 `deploy/k8s/secrets.example.yaml`）：
  - `REVIEW_LOGIN_ENABLED`：默认 `false`；`api-gateway` 与 `identity-rpc` 都读取。
  - `REVIEW_LOGIN_EMAIL`：白名单邮箱；两个服务都读取，只有该精确邮箱可进入评审分支。
  - `REVIEW_LOGIN_PASSWORD_HASH`：bcrypt 哈希（**不要提交/写入明文**）；仅 `identity-rpc` 读取。
  - `REVIEW_LOGIN_EXPIRES_AT`（可选）：RFC3339 过期时间；仅 `identity-rpc` 读取。
  - 缺失、非法或关闭时 fail closed；`REVIEW_LOGIN_ENABLED` 未设置时其他残留值不会生效。
- 启用/轮换：把上述 keys 写入 `agents-im-secrets`（真实值只存在 k8s Secret），然后重启
  `api-gateway` 与 `identity-rpc`：

  ```bash
  kubectl -n agents-im rollout restart deployment/api-gateway deployment/identity-rpc
  ```

  两个 Deployment 已通过 `envFrom` 引用 `agents-im-secrets`，所以不需要在 manifests 中新增
  显式 `secretKeyRef`；未配置这些 keys 不会阻塞 Pod 启动，功能保持关闭。
- 评审窗口结束后：从 Secret 删除 `REVIEW_LOGIN_*`（或设 `REVIEW_LOGIN_ENABLED=false`），
  重启同样两个 Deployment，并轮换评审账号密码。审计日志只记录脱敏邮箱/用户 ID 与 IP，
  不记录密码或哈希。

## Drone

当前流水线：

1. `verification`：PR 到 `main` 时运行 branch/Issue 校验、backend verification、按变更触发的 frontend verification、PostgreSQL integration。
2. `devops-lab`：`devops` 分支用于构建/渲染部署计划验证。
3. `deploy-main`：`main` push 触发 detect -> build images -> deploy -> notify -> prune。

`deploy-main` 使用 `DRONE_DEPLOY_LOCAL=1`：Drone runner 容器通过 host volume 访问 `/opt/agents-im` 和 `/etc/rancher/k3s/k3s.yaml`，把仓库同步到 `/opt/agents-im/repo` 后在 runner host 上调用 `scripts/ci/drone-deploy.sh` 与 `scripts/deploy-k3s.sh`。历史 SSH 同步分支已经退役。

后端构建按 detector 选中的服务发布 `<service>:<sha>`，每个镜像只包含一个 Go binary；4 核 runner 默认最多并行 4 个 build。BuildKit builder/Go cache 在宿主持久化；`main` 热路径不导出 backend `mode=max` registry cache。部署按 provider RPC → auth → API/worker 分波次渲染、应用并等待，**默认每批只滚动 1 个 Deployment**（`DEPLOY_ROLLOUT_PARALLELISM=1`）：所有业务 Deployment 都是 `RollingUpdate`（`maxUnavailable: 0`、`maxSurge: 1`、`minReadySeconds: 10`），并行多批会在 2C4G 单节点上同时多出多个 Pod，可能触发 OOM。`publishNotReadyAddresses` 的 `msg-gateway-headless` 让滚动期两个 msg-gateway Pod 都能收到下行广播。除 `web` 外所有业务 Deployment 也不再使用 `hostNetwork`，Service/Ingress 走 ClusterIP DNS，因此新 Pod 可以先启动并 Ready，再摘掉旧 Pod；`agents-im-minio-proxy` 已随 MinIO 迁入集群而删除。

必须存在的 Drone secret 名称：

- `ghcr_username`
- `ghcr_token`
- `telegram_bot_token`
- `telegram_chat_id`

只核验 secret 名称是否存在，不打印、不记录 secret 值。后台执行 `scripts/drone-watch.sh`；前台执行或自行轮询后台日志，必须报告 Drone 结果。

## Deploy Selection

部署选择由 `scripts/ci/drone-detect-deploy.sh` 调用 `scripts/detect-deploy-changes.py` 生成 `.drone-deploy.env`。关键输出包括 `build_required`、`deploy_required`、`migration_required`、`image_services_space`、`rollout_services`、`restart_services`。

当前可构建/部署镜像以 `scripts/detect-deploy-changes.py` 的 `BACKEND_SERVICES` / `ALL_IMAGE_SERVICES` 和 `scripts/deploy-k3s.sh` 的 `IMAGE_DEPLOYMENTS` 为准；不要在文档里复制一份长期服务清单。

选择规则：

- `web/**` 或 `console-web/**` 只构建部署 `web`（共享 web 镜像包含 main web、mail-web 和 console-web）。
- `service/<domain>/api/**` -> `<domain>-api`；`service/<domain>/rpc/**` -> `<domain>-rpc`。
- `service/api-gateway/**`、`service/msg-gateway/**` 直接映射同名边缘服务（REST BFF / WebSocket+push）。
- `api/<domain>.api` 映射对应 API；`proto/**`、`go.mod`、`go.sum`、`Dockerfile`、`internal/**`、`common/**` 等共享输入 fail safe 到所有后端。
- `deploy/k8s/**`、`.drone.yml`、`scripts/ci/**`、`scripts/deploy-k3s.sh` 是 config-only 部署入口；Markdown-only 不部署。
- `db/migrations/*.sql` 或 `scripts/migrate-postgres.sh` 触发迁移。

## Runtime

生产入口：

- User Web / Browser API / OAuth：`https://agtim.io/`（旧 `agtim.xyz`、`www.agtim.xyz`、`agenticim.xyz`、`www.agenticim.xyz` 以及 `www.agtim.io` 永久 301 到 `https://agtim.io`）
- Agent Mail：`https://mail.agtim.io/`（独立 mail-web SPA + 同源 `/api`，保持不变）
- MCP（完整 Agents IM + Agent Mail）：`https://agtim.io/mcp`（Streamable HTTP）
- Agent Mail MCP（仅 Mail 工具）：`https://mail.agtim.io/mcp`（与 `https://agtim.io/mcp` 共享 Agent OAuth 身份与受众 `https://agtim.io`）
- Agents IM Admin Console：`https://console.agtim.io/`（独立 console-web SPA，管理员邮箱+密码登录，邮箱验证码备用；密码由 `ADMIN_BOOTSTRAP_PASSWORD` 设置/轮换；旧 `https://agtim.io/admin` 301 到 `https://console.agtim.io/`）
- Agent Mail REST：`https://agtim.io/api/mail/v1`
- OAuth issuer：`https://agtim.io`；full MCP/REST protected resource metadata：`https://agtim.io/.well-known/oauth-protected-resource`（`resource=https://agtim.io`）；mail-only MCP protected resource metadata：`https://mail.agtim.io/.well-known/oauth-protected-resource`（`resource=https://mail.agtim.io`，`authorization_servers=[https://agtim.io]`，token audience 仍为 `https://agtim.io`）
- 旧 MCP host `mcp.agtim.xyz` 已退役（不再配置 TLS/路由）
- Management System（独立 console-web SPA，issue #743、#749）：`https://console.agtim.io/`（旧 `ms.agenticim.xyz`、`ms.agtim.xyz`、`admin.agtim.xyz`、`admin.agenticim.xyz` 已退役）
- Grafana / 日志入口：旧 `ms.agenticim.xyz` 观测入口已随 #743 退役；日志仅保留集群内 Loki/Alloy（见 `deploy/k8s/observability-logs.yaml`），不提供公网 host
- RustFS Console：`https://rustfs.agenticim.xyz/rustfs/console/`（集群内 RustFS 保留时；迁 COS 后该入口可删除）

Ingress 路由要点（issue #719、#743）：

路由事实源是 `deploy/k8s/ingress.yaml`、`ingress-agtim.yaml`、`ingress-mcp-agtim.yaml`、
`api-host-prod.yaml`、`ingress-legacy-redirect.yaml`、`ingress-mail-agtim-io.yaml` 与
`ingress-mail-mcp.yaml`；下列内容只作排查入口概览。

- 所有公网 HTTP 入口必须永久跳转到 HTTPS，并对浏览器响应 HSTS。浏览器 WebSocket 使用 query token，禁止让用户页面停留在 `http://agtim.io` 后生成明文 `ws://agtim.io/ws?token=[REDACTED]`。
- `agtim.io`：`/` -> `web`（main web SPA；旧 `/admin`、`/admin/*` 由 nginx 301 到 `https://console.agtim.io/`）；`/ws` -> `msg-gateway`；`/mcp`、`/api/mail/v1`、`/.well-known/oauth-protected-resource` -> `mcp-gateway`；`/internal/inbound` -> `mailbox`；`/oauth`、`/.well-known/oauth-authorization-server`、`/auth/{google,github}/*` -> `oauth`；`/me/credit`、`/me/subscription` -> `web`（main-web SPA 页面）；其余 `/auth`、`/me`、`/users`、`/friends`、`/groups`、`/messages`、`/conversations`、`/organizations`、`/media`、`/healthz`、`/readyz`、`/features` -> `api-gateway`；`/credit` -> `credit`；管理 API 统一经 `/api/admin/*`（`strip-api`）访问。
  - `agtim.io/.well-known/oauth-protected-resource` 与 RFC 9728 路径插入形式 `/.well-known/oauth-protected-resource/mcp` 都由 `mcp-gateway` 返回 JSON（`resource=https://agtim.io`）。
- `www.agtim.io`：`ingress-agtim.yaml` 中 TLS 复用 `agtim-io-tls`，仅 `/` -> `web`；nginx 返回 `301 https://agtim.io$request_uri`（保留路径与查询串）。
- `mail.agtim.io`：`/` -> `web`（mail-web SPA）；`/api` -> `api-gateway`；`/mcp` 与 `/.well-known/oauth-protected-resource`（Prefix，含 `/mcp` 后缀）-> `mcp-gateway`（独立高优先级 `agents-im-mail-mcp` Ingress，返回 `resource=https://mail.agtim.io`、`authorization_servers=[https://agtim.io]`）；`/.well-known/oauth-authorization-server`、`/auth/{google,github}/start|exchange` -> `oauth`；其余保持原路由。mail-only MCP 的 401 `resource_metadata` 指向 `https://mail.agtim.io/.well-known/oauth-protected-resource`。
- `console.agtim.io`（独立 console-web 管理员后台）：`ingress-agtim.yaml` 仅把 `/` 指向共享 `web` 服务（nginx 用 `/usr/share/nginx/console` 提供 SPA），不路由 `/auth/*`、OAuth 或 `/ws`；`/api`、`/api/credit` 仍走 `api-host-prod.yaml` 的 `strip-api`。TLS 为 `console-agtim-io-tls`；OAuth `ExtraReturnOrigins` 不再包含 `https://console.agtim.io`。nginx 在 `agtim.io` 上将旧 `/admin`、`/admin/*` 301 重定向到 `https://console.agtim.io/`。
- `agtim.io/api`（`strip-api` 中间件）-> `api-gateway`；`/api/credit` -> `credit`；`/payment-api` -> `payment-bff`。
- `console.agtim.io/api`（`strip-api` 中间件）-> `api-gateway`；`/api/credit` -> `credit`。
- `mail.agtim.io`：`/mcp`（Exact，独立高优先级 Ingress `agents-im-mail-mcp`，priority 1000）-> `mcp-gateway`（仅 Agent Mail 工具；`/mcp-email.html` 仍走 mail SPA）、`/` -> `web`（mail SPA）、`/api` -> `api-gateway`、`/api/mailpay` -> `mailpay`；`/auth/*` 共享登录保持不变。
- 旧 web host `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` 与 `www.agtim.io` 别名：ingress 全部落到 `web`，由 nginx Host 分支返回 `301 https://agtim.io$request_uri`；TLS 证书继续由 cert-manager 维护（`www.agtim.io` 复用 `agtim-io-tls`）。
- 旧管理 admin host（`ms.agtim.xyz`、`ms.agenticim.xyz`、`admin.agtim.xyz`、`admin.agenticim.xyz`）已退役（ingress/TLS 均删除）；`api.agtim.xyz`、`uat.agtim.xyz` 保持原有入口。

Observability：

- 只保留日志：`deploy/k8s/observability-logs.yaml`（Loki 单进程 filesystem + Alloy DaemonSet + Grafana），
  Loki `retention_period: 168h`，compactor 负责删除过期数据。
- metrics/tracing/LLM 观测已从 kustomization 移除（Prometheus/Tempo/OTel Collector/Langfuse 不再部署）。
- Loki 不暴露公网域名，通过 Grafana Explore 或 MS `/observability/logs` redirect 查询。
- 日志 label 禁止加入 account id、conversation id、message id、trace id、prompt、message content 等高基数字段或敏感内容。

## Migrations

迁移只在 detect 判定 `migration_required=true` 时执行。Drone 本地部署路径会先运行迁移（连 k3s
postgres ClusterIP + `--network host`），再调用 `deploy-k3s.sh` 且传入 `SKIP_MIGRATIONS=true`，
避免重复迁移。中间件在 k8s（`deploy/k8s/middleware/`），由 bootstrap/人工管理，部署流水线
不涉及（docker compose 中间件及其 `SKIP_MIDDLEWARE` 开关已退役，#486）。

规则：

- 已发布 migration 不可修改，新增变更写下一号 `db/migrations/*.sql`。
- 迁移脚本读取 k3s `agents-im-secrets` 中的数据库连接信息，但日志不得输出连接串。
- `scripts/migrate-postgres.sh` 通过 `schema_migrations` 跳过已应用版本。

## Subscriptions（issue #767）

- Deployment/Service `subscription`（ClusterIP，:8792，仅集群内访问；镜像由 `.woodpecker/subscription.yaml` 以 `SERVICE=subscription` 构建，仅 main push/manual 部署）。
- 非密钥配置在 `deploy/k8s/configmap.yaml`：`SUBSCRIPTION_PUBLIC_BASE_URL`、`IDENTITY_INTERNAL_URL`、`MAILBOX_URL`、`SUBSCRIPTION_RECONCILE_INTERVAL`、`CREEM_API_BASE_URL`、`CREEM_ENV`、`SUBSCRIPTION_PRODUCT_{STARTER,PLUS,PRO,MAX}`。商品 ID 是占位符，部署前须在服务器上替换为 Creem `Agent IM` 店铺的真实 recurring/monthly 商品 ID。
- Secret `subscription-prod`（必需，非 optional）：`CREEM_API_KEY`、`CREEM_WEBHOOK_SECRET`；缺失时 Pod 无法启动。示例见 `deploy/k8s/secrets.example.yaml`。
- `agents-im-secrets` 新增/复用共享 key：`IDENTITY_INTERNAL_TOKEN`（oauth + subscription）、`SUBSCRIPTION_INTERNAL_TOKEN`（api-gateway + subscription）、`MAILBOX_GRANT_TOKEN`（mailbox/mailpay + subscription）。subscription Deployment 用显式 `secretKeyRef` 读取这三个 key 和 `DATABASE_URL`；api-gateway/oauth 也显式引用各自 token key，缺 key 时 Pod 启动失败。
- 外部入口：API 为 `https://agtim.io/api/subscription/*`（`strip-api` 去掉 `/api` 后由 api-gateway 路由表处理）；Creem webhook 为 `https://agtim.io/api/subscription/webhook/creem`，由 api-gateway 透传 raw body 与 `creem-signature` 到 subscription `/webhook/creem`。`deploy/k8s/routes.yaml` 与 `deploy/k8s/etc/routes.yaml` 必须保持一致。
- SPA 页面 `/me/subscription` 与 `/me/credit` 一样在 `ingress-agtim.yaml` 显式指向 `web`；`/pricing.html` 等静态页走 `/` catch-all 到 `web`。
- 迁移 `054_subscription.sql`、`055_agent_plan_entitlements.sql`、`056_mailbox_owner_plan.sql` 由 migration workflow 在 main 自动应用。

## Operations

优先使用只读检查：

```bash
kubectl -n agents-im get deploy,pod,svc,ingress
kubectl -n agents-im rollout status deploy/web
kubectl -n agents-im get endpoints web auth api-gateway msg-gateway
kubectl -n agents-im logs deploy/messages --tail=100
bash scripts/drone-watch.sh
```

CI 绿不等于 runtime 绿。影响线上行为的变更合入后，至少核验相关 rollout、日志和一条真实 API/WS smoke 证据。

## Zero-downtime rollout（issue #704）

所有业务 Deployment（`auth`、`social`、`messages`、`api-gateway`、`msg-gateway`、
`oauth`、`admin`、`resource`、`credit`、`mcp-gateway`、`mailbox`、`mailpay`、
`subscription`、`web`）统一使用：

```yaml
strategy:
  type: RollingUpdate
  rollingUpdate: { maxUnavailable: 0, maxSurge: 1 }
minReadySeconds: 10
# pod spec
terminationGracePeriodSeconds: 30
# container
lifecycle: { preStop: { exec: { command: ["sleep", "5"] } } }
```

发布顺序（`scripts/deploy-k3s.sh` 的波次）：

1. `social` / `messages` / `resource` / `admin`（互相独立）；
2. `auth`（启动 backfill 依赖这些 provider）；
3. 其余应用（`api-gateway`、`msg-gateway`、`oauth`、`mcp-gateway`、`credit`、`web`）。

每个波次内部默认串行（`DEPLOY_ROLLOUT_PARALLELISM=1`），单节点同一时刻只多 1 个 Pod。
迁移在 `deploy-k3s.sh` 的 `apply_manifests` 之前完成（Drone 路径先跑迁移再传
`SKIP_MIGRATIONS=true`），新 Pod 不会对着半迁移的 schema 启动。

滚动窗口验证（不要只看 `kubectl get deploy`）：

```bash
kubectl -n agents-im get endpoints <service> -w   # 始终至少 1 个 ready address
kubectl -n agents-im rollout status deploy/<service> --timeout=180s
kubectl -n agents-im get pods -l app=<service> -w
```

回滚：`kubectl -n agents-im rollout undo deploy/<service>`（RollingUpdate 下同样零停机）；
必要时用上一个镜像 tag 重新走一次滚动，不需要改回 `Recreate`。

## Manual Render

本地只渲染部署清单：

```bash
IMAGE_TAG=test-sha IMAGE_SERVICES="web" ./scripts/deploy-k3s.sh --render-only >/tmp/rendered.yaml
```

渲染输出不应包含 `__IMAGE_TAG_REQUIRED__` 或 `:latest` 应用镜像。
