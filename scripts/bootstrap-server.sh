#!/usr/bin/env bash
# 新服务器引导（2026-11 精简版）：中间件只跑集群内 PostgreSQL + Redis + Loki + Alloy，
# Drone CI 跑 k3s（deploy/k8s/drone），不再使用 docker compose 中间件。
#
# 前置（脚本会检查）：
#   - k3s 已装（kubectl 可用，KUBECONFIG=/etc/rancher/k3s/k3s.yaml）
#   - docker 已装（Drone docker runner 的 step 容器跑在宿主 docker）
#   - 仓库已在本机（从仓库根目录执行）
#   - /opt/agents-im/creds.env 已就位（0600），提供第三方凭据：
#       DRONE_GITHUB_CLIENT_ID / DRONE_GITHUB_CLIENT_SECRET（GitHub OAuth App，
#         callback https://drone.agenticim.xyz/login）
#       GHCR_USERNAME / GHCR_TOKEN（read:packages + write:packages）
#       TELEGRAM_BOT_TOKEN / TELEGRAM_CHAT_ID
#       DEEPSEEK_API_KEY
#       OBJECT_STORAGE_ACCESS_KEY_ID / OBJECT_STORAGE_SECRET_ACCESS_KEY（腾讯云 COS 最小权限 AK/SK）
#       OBJECT_STORAGE_BUCKET / OBJECT_STORAGE_REGION（可选，默认 ap-guangzhou 与占位 bucket）
#       TAVILY_API_KEY（可选，web.search 联网搜索工具；缺失则该工具 fail-closed 不可用）
#       TENCENT_SES_SECRET_ID / TENCENT_SES_SECRET_KEY / TENCENT_SES_REGION /
#         TENCENT_SES_FROM_EMAIL / TENCENT_SES_DEFAULT_TEMPLATE_ID
#   - ADMIN_BOOTSTRAP_EMAIL / ADMIN_BOOTSTRAP_PASSWORD 经环境变量传入（独立管理
#     控制台管理员邮箱与密码；更新密码后重启 api-gateway 即生效；邮箱验证码仍可备用）
#
# 应用部署不在本脚本内：bootstrap 完成后由 Drone deploy-main（merge 到 main）部署，
# 或手工 `IMAGE_TAG=<sha> SKIP_MIGRATIONS=true ./scripts/deploy-k3s.sh`。
#
# 中间件形态：单实例 PostgreSQL + Redis（deploy/k8s/middleware/*）与日志栈
# Loki + Alloy（deploy/k8s/observability-logs.yaml）。没有 Kafka/Redpanda、RustFS、
# Grafana、Prometheus/OTel/Tempo/Langfuse；对象存储使用外部 COS（S3 兼容）。
# 变量清单见 deploy/k8s/external-middleware.md。
set -euo pipefail

APP_DIR="${APP_DIR:-/opt/agents-im}"
ENV_FILE="${APP_DIR}/secrets.env"
CREDS_FILE="${APP_DIR}/creds.env"
NAMESPACE="${NAMESPACE:-agents-im}"
CERT_MANAGER_VERSION="${CERT_MANAGER_VERSION:-v1.18.2}"
export KUBECONFIG="${KUBECONFIG:-/etc/rancher/k3s/k3s.yaml}"

bool_true() {
  [[ "$1" == "true" || "$1" == "1" || "$1" == "yes" ]]
}

require() {
  command -v "$1" >/dev/null 2>&1 || { echo "required command not found: $1" >&2; exit 1; }
}
require kubectl
require docker
require openssl

if [[ ! -f "${CREDS_FILE}" ]]; then
  echo "missing ${CREDS_FILE}; create it (0600) with third-party credentials first" >&2
  exit 1
fi
: "${ADMIN_BOOTSTRAP_EMAIL:?ADMIN_BOOTSTRAP_EMAIL env is required (real mailbox for admin email-code fallback)}"
: "${ADMIN_BOOTSTRAP_PASSWORD:?ADMIN_BOOTSTRAP_PASSWORD env is required (admin console password, 8-128 chars)}"

install -d -m 0700 "${APP_DIR}"
install -d -m 0755 "${APP_DIR}/backups"

# ---------- 1. 生成/加载本机 secrets ----------
if [[ ! -f "${ENV_FILE}" ]]; then
  cat > "${ENV_FILE}" <<ENV
POSTGRES_USER=agents_im
POSTGRES_DB=agents_im
POSTGRES_PASSWORD=$(openssl rand -hex 24)
REDIS_PASSWORD=$(openssl rand -hex 24)
JWT_ACCESS_SECRET=$(openssl rand -hex 32)
DRONE_RPC_SECRET=$(openssl rand -hex 16)
DRONE_ADMIN_TOKEN=$(openssl rand -hex 16)
ENV
  chmod 600 "${ENV_FILE}"
  echo "generated ${ENV_FILE}"
fi
set -a
# shellcheck disable=SC1090
source "${ENV_FILE}"
# shellcheck disable=SC1090
source "${CREDS_FILE}"
set +a

# in-cluster 单实例 PostgreSQL：库名/用户/口令与 deploy/k8s/middleware/postgres.yaml 一致。
PG_HOST=postgres.${NAMESPACE}.svc.cluster.local
DATABASE_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@${PG_HOST}:5432/${POSTGRES_DB}?sslmode=disable"

# ---------- 2. namespace + cert-manager ----------
kubectl apply -f deploy/k8s/namespace.yaml
if ! kubectl get ns cert-manager >/dev/null 2>&1; then
  kubectl apply -f "https://github.com/cert-manager/cert-manager/releases/download/${CERT_MANAGER_VERSION}/cert-manager.yaml"
fi
kubectl -n cert-manager rollout status deploy/cert-manager-webhook --timeout=300s
kubectl apply -f deploy/k8s/cert-manager-issuers.yaml

# ---------- 3. 应用 secrets ----------
kubectl -n "${NAMESPACE}" create secret generic agents-im-secrets \
  --from-literal=JWT_ACCESS_SECRET="${JWT_ACCESS_SECRET}" \
  --from-literal=ADMIN_BOOTSTRAP_EMAIL="${ADMIN_BOOTSTRAP_EMAIL}" \
  --from-literal=ADMIN_BOOTSTRAP_PASSWORD="${ADMIN_BOOTSTRAP_PASSWORD}" \
  --from-literal=ADMIN_BOOTSTRAP_DISPLAY_NAME="${ADMIN_BOOTSTRAP_DISPLAY_NAME:-管理后台管理员}" \
  --from-literal=DATABASE_URL="${DATABASE_URL}" \
  --from-literal=POSTGRES_USER="${POSTGRES_USER}" \
  --from-literal=POSTGRES_PASSWORD="${POSTGRES_PASSWORD}" \
  --from-literal=POSTGRES_DB="${POSTGRES_DB}" \
  --from-literal=REDIS_PASSWORD="${REDIS_PASSWORD}" \
  --from-literal=OBJECT_STORAGE_DRIVER="${OBJECT_STORAGE_DRIVER:-s3}" \
  --from-literal=OBJECT_STORAGE_ENDPOINT="${OBJECT_STORAGE_ENDPOINT:-cos.ap-guangzhou.myqcloud.com}" \
  --from-literal=OBJECT_STORAGE_EXTERNAL_ENDPOINT="${OBJECT_STORAGE_EXTERNAL_ENDPOINT:-cos.ap-guangzhou.myqcloud.com}" \
  --from-literal=OBJECT_STORAGE_BUCKET="${OBJECT_STORAGE_BUCKET:-agents-im-media-CHANGE_ME_APPID}" \
  --from-literal=OBJECT_STORAGE_REGION="${OBJECT_STORAGE_REGION:-ap-guangzhou}" \
  --from-literal=OBJECT_STORAGE_USE_SSL="${OBJECT_STORAGE_USE_SSL:-true}" \
  --from-literal=OBJECT_STORAGE_EXTERNAL_USE_SSL="${OBJECT_STORAGE_EXTERNAL_USE_SSL:-true}" \
  --from-literal=OBJECT_STORAGE_ACCESS_KEY_ID="${OBJECT_STORAGE_ACCESS_KEY_ID:?set COS SecretId in creds.env}" \
  --from-literal=OBJECT_STORAGE_SECRET_ACCESS_KEY="${OBJECT_STORAGE_SECRET_ACCESS_KEY:?set COS SecretKey in creds.env}" \
  --from-literal=DEEPSEEK_API_KEY="${DEEPSEEK_API_KEY:?missing in creds.env}" \
  --from-literal=TAVILY_API_KEY="${TAVILY_API_KEY:-}" \
  --from-literal=TENCENT_SES_SECRET_ID="${TENCENT_SES_SECRET_ID:?missing in creds.env}" \
  --from-literal=TENCENT_SES_SECRET_KEY="${TENCENT_SES_SECRET_KEY:?missing in creds.env}" \
  --from-literal=TENCENT_SES_REGION="${TENCENT_SES_REGION:-ap-hongkong}" \
  --from-literal=TENCENT_SES_FROM_EMAIL="${TENCENT_SES_FROM_EMAIL:?missing in creds.env}" \
  --from-literal=TENCENT_SES_DEFAULT_TEMPLATE_ID="${TENCENT_SES_DEFAULT_TEMPLATE_ID:?missing in creds.env}" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl -n "${NAMESPACE}" create secret docker-registry ghcr-pull-secret \
  --docker-server=ghcr.io \
  --docker-username="${GHCR_USERNAME:?missing in creds.env}" \
  --docker-password="${GHCR_TOKEN:?missing in creds.env}" \
  --dry-run=client -o yaml | kubectl apply -f -

# ---------- 4. 精简中间件（in-cluster 单实例）：PostgreSQL + Redis ----------
kubectl apply -f deploy/k8s/middleware/postgres.yaml
kubectl apply -f deploy/k8s/middleware/redis.yaml
kubectl -n "${NAMESPACE}" rollout status statefulset/postgres --timeout=300s
kubectl -n "${NAMESPACE}" rollout status statefulset/redis --timeout=300s

# ---------- 5. 日志栈：Loki（7 天保留）+ Alloy（DaemonSet）----------
kubectl apply -f deploy/k8s/observability-logs.yaml
kubectl -n "${NAMESPACE}" rollout status deployment/loki --timeout=300s
kubectl -n "${NAMESPACE}" rollout status daemonset/alloy --timeout=300s

# ---------- 6. 数据库迁移（集群内 ClusterIP；psql 缺失时用一次性 postgres 容器）----------
PG_IP="$(kubectl -n "${NAMESPACE}" get svc postgres -o jsonpath='{.spec.clusterIP}')"
MIGRATION_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@${PG_IP}:5432/${POSTGRES_DB}?sslmode=disable"
if command -v psql >/dev/null 2>&1; then
  DATABASE_URL="${MIGRATION_URL}" bash scripts/migrate-postgres.sh --host-psql
else
  docker run --rm --network host -v "${PWD}:/repo" -w /repo \
    -e DATABASE_URL="${MIGRATION_URL}" postgres:16-alpine \
    sh -lc 'apk add --no-cache bash coreutils >/dev/null && bash scripts/migrate-postgres.sh --host-psql'
fi

# ---------- 7. Drone CI on k3s ----------
kubectl create namespace drone --dry-run=client -o yaml | kubectl apply -f -
kubectl -n drone create secret generic drone-secrets \
  --from-literal=DRONE_GITHUB_CLIENT_ID="${DRONE_GITHUB_CLIENT_ID:?missing in creds.env}" \
  --from-literal=DRONE_GITHUB_CLIENT_SECRET="${DRONE_GITHUB_CLIENT_SECRET:?missing in creds.env}" \
  --from-literal=DRONE_RPC_SECRET="${DRONE_RPC_SECRET}" \
  --from-literal=DRONE_USER_CREATE="username:wujunhui99,admin:true,token:${DRONE_ADMIN_TOKEN}" \
  --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f deploy/k8s/drone/drone.yaml
kubectl -n drone rollout status deploy/drone-server --timeout=300s
kubectl -n drone rollout status deploy/drone-runner-docker --timeout=300s

cat <<'NEXT'
bootstrap complete. 接下来人工完成：
  1. 浏览器打开 https://drone.agenticim.xyz 用 GitHub 登录授权 OAuth（同步仓库列表必需）。
  2. 用 DRONE_ADMIN_TOKEN（secrets.env）经 API 激活仓库并配置：
       POST /api/user/repos?async=false
       POST /api/repos/wujunhui99/agents_im            # activate（自动建 webhook）
       PATCH /api/repos/wujunhui99/agents_im {"trusted": true}   # .drone.yml host volume 必需
       POST /api/repos/wujunhui99/agents_im/secrets    # ghcr_username/ghcr_token/telegram_bot_token/telegram_chat_id
  3. 首次全量部署：push devops 分支触发全量镜像构建，然后
       IMAGE_TAG=<sha> SKIP_MIGRATIONS=true ./scripts/deploy-k3s.sh
NEXT
