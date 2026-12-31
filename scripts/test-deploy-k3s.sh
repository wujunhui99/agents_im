#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

CALL_LOG="${TMP_DIR}/kubectl-calls.log"
FAKE_KUBECTL="${TMP_DIR}/kubectl"

cat >"${FAKE_KUBECTL}" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
log="${FAKE_KUBECTL_LOG:?}"
printf '%q ' "$@" >>"${log}"
printf '\n' >>"${log}"

ns_args=()
if [[ "${1:-}" == "-n" ]]; then
  ns_args=("$1" "$2")
  shift 2
fi

case "${1:-}" in
  get)
    if [[ "${2:-}" == "secret" ]]; then
      if [[ "${*: -1}" == *DATABASE_URL* || " ${*} " == *" jsonpath={.data.DATABASE_URL} "* ]]; then
        printf 'cG9zdGdyZXM6Ly9mcm9tLXNlY3JldA=='
      fi
      exit 0
    fi
    if [[ "${2:-}" == "deployment" || "${2:-}" == "deploy" ]]; then
      service="${3:-}"
      release_image="ghcr.io/wujunhui99/agents_im/${service}:${IMAGE_TAG:-}"
      if [[ -n "${IMAGE_TAG:-}" ]] && grep -Fq "image: ${release_image}" "${log}"; then
        echo "${release_image}"
      else
        echo "ghcr.io/wujunhui99/agents_im/${service}:stable-backend"
      fi
      exit 0
    fi
    if [[ "${2:-}" == "pods" && " ${*} " == *" -o json "* ]]; then
      selector=""
      for ((i=1; i <= $#; i++)); do
        arg="${!i}"
        if [[ "${arg}" == "-l" ]]; then
          next=$((i + 1))
          selector="${!next}"
        fi
      done
      service="${selector#app=}"
      image="ghcr.io/wujunhui99/agents_im/${service}:stable-backend"
      release_image="ghcr.io/wujunhui99/agents_im/${service}:${IMAGE_TAG:-}"
      if [[ -n "${IMAGE_TAG:-}" ]] && grep -Fq "image: ${release_image}" "${log}"; then
        image="${release_image}"
      fi
      cat <<JSON
{"items":[{"metadata":{"name":"${service}-pod"},"status":{"phase":"Running","containerStatuses":[{"name":"${service}","ready":true,"imageID":"ghcr.io/wujunhui99/agents_im/${service}@sha256:testdigest"}]},"spec":{"containers":[{"name":"${service}","image":"${image}"}]}}]}
JSON
      exit 0
    fi
    exit 0
    ;;
  apply)
    if [[ "${2:-}" == "-f" && "${3:-}" == "-" ]]; then
      stdin="$(cat)"
      printf 'STDIN_START\n%s\nSTDIN_END\n' "${stdin}" >>"${log}"
    fi
    exit 0
    ;;
  kustomize)
    cat <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/web:__IMAGE_TAG_REQUIRED__
          name: web
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: identity-rpc
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/identity-rpc:__IMAGE_TAG_REQUIRED__
          name: identity-rpc
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api-gateway
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/api-gateway:__IMAGE_TAG_REQUIRED__
          name: api-gateway
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: msg-gateway
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/msg-gateway:__IMAGE_TAG_REQUIRED__
          name: msg-gateway
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: resource-rpc
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/resource-rpc:__IMAGE_TAG_REQUIRED__
          name: resource-rpc
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: social-rpc
  namespace: agents-im
spec:
  template:
    spec:
      containers:
        - image: ghcr.io/wujunhui99/agents_im/social-rpc:__IMAGE_TAG_REQUIRED__
          name: social-rpc
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: agents-im-config
  namespace: agents-im
data:
  AGENTS_IM_ENV: production
---
apiVersion: v1
kind: Service
metadata:
  name: web
  namespace: agents-im
YAML
    if [[ "${FAKE_KUSTOMIZE_UNRENDERED_PLACEHOLDER:-}" == "true" ]]; then
      cat <<'YAML'
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: bad-placeholder
  namespace: agents-im
data:
  image: ghcr.io/wujunhui99/agents_im/web:__IMAGE_TAG_REQUIRED__
YAML
    fi
    exit 0
    ;;
  set)
    if [[ "${2:-}" == "image" ]]; then
      exit 0
    fi
    ;;
  rollout)
    exit 0
    ;;
  create)
    exit 0
    ;;
esac
exit 0
FAKE
chmod +x "${FAKE_KUBECTL}"

DETECT_OUTPUT="$(python3 "${ROOT_DIR}/scripts/detect-deploy-changes.py" \
  --event-name push \
  --ref refs/heads/main \
  deploy/k8s/observability-logs.yaml)"
if ! grep -Fq "config_only=true" <<<"${DETECT_OUTPUT}" || \
  ! grep -Fq "rollout_services='loki alloy'" <<<"${DETECT_OUTPUT}" || \
  ! grep -Fq "restart_services='loki alloy'" <<<"${DETECT_OUTPUT}"; then
  echo "expected logs-only observability manifest change to restart loki and alloy" >&2
  printf '%s\n' "${DETECT_OUTPUT}" >&2
  exit 1
fi


DETECT_OUTPUT="$(python3 "${ROOT_DIR}/scripts/detect-deploy-changes.py" \
  --event-name push \
  --ref refs/heads/main \
  service/api-gateway/internal/http/msg/logic/msg/send_message_logic.go \
  web/src/api/feedback.ts)"
if ! grep -Fq "backend_services='[\"api-gateway\"]'" <<<"${DETECT_OUTPUT}" || \
  grep -Fq 'msg-gateway' <<<"${DETECT_OUTPUT}" || \
  grep -Fq 'msg-rpc' <<<"${DETECT_OUTPUT}" || \
  grep -Fq 'identity-rpc' <<<"${DETECT_OUTPUT}" || \
  ! grep -Fq "image_services_space='api-gateway web'" <<<"${DETECT_OUTPUT}"; then
  echo "expected API route/web changes to rebuild API backends plus web, not every backend/RPC/worker" >&2
  printf '%s\n' "${DETECT_OUTPUT}" >&2
  exit 1
fi


DETECT_OUTPUT="$(python3 "${ROOT_DIR}/scripts/detect-deploy-changes.py" \
  --event-name push \
  --ref refs/heads/main \
  db/migrations/202605260001_example.sql)"
if ! grep -Fq "migration_required=true" <<<"${DETECT_OUTPUT}" || \
  ! grep -Fq "backend_services='[\"api-gateway\",\"msg-gateway\",\"mcp-gateway\",\"resource-rpc\",\"identity-rpc\",\"oauth\",\"social-rpc\",\"msg-rpc\",\"admin-rpc\",\"credit\",\"mailbox\",\"mailpay\",\"subscription\"]'" <<<"${DETECT_OUTPUT}"; then
  echo "expected executable migration changes to require migrations and rebuild all backends" >&2
  printf '%s\n' "${DETECT_OUTPUT}" >&2
  exit 1
fi

cat >"${TMP_DIR}/psql" <<'FAKEPSQL'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "postgres://override-dsn" ]]; then
  shift
fi
case " ${*} " in
  *"select checksum from schema_migrations"*) exit 0 ;;
  *) exit 0 ;;
esac
FAKEPSQL
chmod +x "${TMP_DIR}/psql"
export PATH="${TMP_DIR}:${PATH}"

FAKE_KUBECTL_LOG="${CALL_LOG}" \
NAMESPACE=agents-im \
KUBECTL="${FAKE_KUBECTL}" \
SKIP_MIGRATIONS=true \
IMAGE_REGISTRY=ghcr.io/wujunhui99/agents_im \
IMAGE_TAG=new-web-sha \
IMAGE_SERVICES=web \
ROLLOUT_SERVICES=web \
"${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test.out

if grep -Fq "apply -k" "${CALL_LOG}"; then
  echo "deploy must not apply the full kustomization because it contains Deployment image defaults" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "delete ingress agents-im-prometheus --ignore-not-found=true" "${CALL_LOG}"; then
  echo "deploy must delete the retired prometheus.agenticim.xyz ingress" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "name: agents-im-config" "${CALL_LOG}"; then
  echo "expected non-application resources to still be applied" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "delete deployment agents-im-minio-proxy --ignore-not-found=true" "${CALL_LOG}"; then
  echo "deploy must prune the retired minio-proxy Deployment with a tombstone" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "name: agents-im-minio-proxy" "${CALL_LOG}"; then
  echo "retired Deployment/agents-im-minio-proxy must not be rendered or applied" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "image: ghcr.io/wujunhui99/agents_im/web:new-web-sha" "${CALL_LOG}"; then
  echo "expected rendered application Deployment to use the immutable selected image tag" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "  name: identity-rpc" "${CALL_LOG}"; then
  echo "expected web-only deploy not to re-apply non-selected application Deployments" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "__IMAGE_TAG_REQUIRED__" "${CALL_LOG}"; then
  echo "rendered manifests must not apply placeholder image tags" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "get pods -l app=web -o json" "${CALL_LOG}"; then
  echo "expected web image deploy to verify running pod image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "verified image service=web pod=web-pod ready=True image=ghcr.io/wujunhui99/agents_im/web:new-web-sha" /tmp/deploy-k3s-test.out; then
  echo "expected web deploy to print verified running image evidence" >&2
  cat /tmp/deploy-k3s-test.out >&2
  exit 1
fi

if grep -Fq "set image deployment/" "${CALL_LOG}"; then
  echo "render-first deploy must not use post-apply kubectl set image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "rollout status deployment/identity-rpc --timeout=180s" "${CALL_LOG}"; then
  echo "web-only deploy must not wait on non-selected identity-rpc rollout" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

# Config-only deploy must apply non-application resources and restart only selected services.
: >"${CALL_LOG}"
FAKE_KUBECTL_LOG="${CALL_LOG}" \
NAMESPACE=agents-im \
KUBECTL="${FAKE_KUBECTL}" \
SKIP_MIGRATIONS=true \
SKIP_SET_IMAGE=true \
ROLLOUT_SERVICES=social-rpc \
RESTART_SERVICES=social-rpc \
"${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-config-only.out

# Config-only deploy checks must run before the next scenario resets CALL_LOG.
if grep -Fq "apply -k" "${CALL_LOG}"; then
  echo "config-only deploy must not apply the full kustomization because it contains Deployment image defaults" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "delete ingress agents-im-prometheus --ignore-not-found=true" "${CALL_LOG}"; then
  echo "config-only deploy must delete the retired prometheus.agenticim.xyz ingress" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "set image deployment/identity-rpc" "${CALL_LOG}"; then
  echo "config-only deploy must not touch non-selected identity-rpc image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "rollout restart deployment/social-rpc" "${CALL_LOG}"; then
  echo "expected config-only deploy to restart the selected social-rpc deployment" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "rollout status deployment/social-rpc --timeout=180s" "${CALL_LOG}"; then
  echo "expected config-only deploy to wait for the selected social-rpc rollout" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "get pods -l app=social-rpc -o json" "${CALL_LOG}"; then
  echo "config-only deploy must not verify image tag for restart-only services" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "rollout status deployment/identity-rpc --timeout=180s" "${CALL_LOG}"; then
  echo "config-only deploy must not wait for non-selected identity-rpc rollout" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "identity-rpc=new-web-sha" "${CALL_LOG}"; then
  echo "config-only deploy must not set identity-rpc to the new release tag" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

# Config-only deploys must be able to restart observability workloads that do
# not use application images. Alloy is a DaemonSet, so restart/status must use
# the daemonset kind; Loki stays a Deployment.
: >"${CALL_LOG}"
FAKE_KUBECTL_LOG="${CALL_LOG}" \
NAMESPACE=agents-im \
KUBECTL="${FAKE_KUBECTL}" \
SKIP_MIGRATIONS=true \
SKIP_SET_IMAGE=true \
ROLLOUT_SERVICES=alloy \
RESTART_SERVICES=alloy \
"${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-alloy-restart.out

if ! grep -Fq "rollout restart daemonset/alloy" "${CALL_LOG}"; then
  echo "expected config-only deploy to restart the alloy daemonset" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "rollout status daemonset/alloy --timeout=180s" "${CALL_LOG}"; then
  echo "expected config-only deploy to wait for alloy daemonset rollout" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "alloy=ghcr.io/wujunhui99/agents_im/alloy" "${CALL_LOG}"; then
  echo "observability deploys must not receive application image overrides" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

# Non-config-only deploys should use an explicit DATABASE_URL when supplied by
# the caller. This covers local Drone deploys where 127.0.0.1 inside the deploy
# container is not the middleware host, while the k3s secret still contains the
# application in-cluster DSN.
: >"${CALL_LOG}"
FAKE_KUBECTL_LOG="${CALL_LOG}" \
NAMESPACE=agents-im \
KUBECTL="${FAKE_KUBECTL}" \
DATABASE_URL=postgres://override-dsn \
IMAGE_REGISTRY=ghcr.io/wujunhui99/agents_im \
IMAGE_TAG=new-message-sha \
IMAGE_SERVICES=api-gateway \
ROLLOUT_SERVICES=api-gateway \
"${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-explicit-dsn.out

if grep -Fq "jsonpath={.data.DATABASE_URL}" "${CALL_LOG}"; then
  echo "expected explicit DATABASE_URL deploy to avoid reading DATABASE_URL from k8s secret" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "image: ghcr.io/wujunhui99/agents_im/api-gateway:new-message-sha" "${CALL_LOG}"; then
  echo "expected api-gateway image to use its service-specific immutable release tag" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "set image deployment/" "${CALL_LOG}"; then
  echo "explicit DATABASE_URL deploy must not use post-apply kubectl set image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "get pods -l app=api-gateway -o json" "${CALL_LOG}"; then
  echo "expected api-gateway deploy to verify running pod image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "identity-rpc=new-message-sha" "${CALL_LOG}"; then
  echo "explicit DATABASE_URL deploy must not set identity-rpc to the new release tag" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

# Application rollouts must run in dependency waves: provider RPCs, then
# identity-rpc, then API/worker services. Each wave is rendered independently and
# the default parallelism is 1, so a 2C4G node only runs one maxSurge pod at a time.
: >"${CALL_LOG}"
FAKE_KUBECTL_LOG="${CALL_LOG}" \
NAMESPACE=agents-im \
KUBECTL="${FAKE_KUBECTL}" \
SKIP_MIGRATIONS=true \
IMAGE_REGISTRY=ghcr.io/wujunhui99/agents_im \
IMAGE_TAG=wave-sha \
IMAGE_SERVICES="resource-rpc identity-rpc msg-gateway" \
ROLLOUT_SERVICES="resource-rpc identity-rpc msg-gateway" \
"${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-waves.out

provider_line="$(grep -nF "rollout status deployment/resource-rpc --timeout=180s" "${CALL_LOG}" | cut -d: -f1)"
account_line="$(grep -nF "rollout status deployment/identity-rpc --timeout=180s" "${CALL_LOG}" | cut -d: -f1)"
application_line="$(grep -nF "rollout status deployment/msg-gateway --timeout=180s" "${CALL_LOG}" | cut -d: -f1)"
if [[ -z "${provider_line}" || -z "${account_line}" || -z "${application_line}" ]] || \
  ! ((provider_line < account_line && account_line < application_line)); then
  echo "expected provider, account, and application rollout waves in dependency order" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

for service in resource-rpc identity-rpc msg-gateway; do
  if ! grep -Fq "image: ghcr.io/wujunhui99/agents_im/${service}:wave-sha" "${CALL_LOG}"; then
    echo "expected ${service} wave to apply its service-specific image" >&2
    cat "${CALL_LOG}" >&2
    exit 1
  fi
done

# Deploys that update images must provide an immutable image tag.
: >"${CALL_LOG}"
if FAKE_KUBECTL_LOG="${CALL_LOG}" \
  NAMESPACE=agents-im \
  KUBECTL="${FAKE_KUBECTL}" \
  SKIP_MIGRATIONS=true \
  IMAGE_REGISTRY=ghcr.io/wujunhui99/agents_im \
  IMAGE_SERVICES=web \
  ROLLOUT_SERVICES=web \
  "${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-missing-tag.out 2>/tmp/deploy-k3s-test-missing-tag.err; then
  echo "expected deploy without IMAGE_TAG to fail" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "IMAGE_TAG must be a non-empty immutable tag" /tmp/deploy-k3s-test-missing-tag.err; then
  echo "expected missing IMAGE_TAG error" >&2
  cat /tmp/deploy-k3s-test-missing-tag.err >&2
  exit 1
fi

# Mutable latest must be rejected even when the caller supplies it explicitly.
: >"${CALL_LOG}"
if FAKE_KUBECTL_LOG="${CALL_LOG}" \
  NAMESPACE=agents-im \
  KUBECTL="${FAKE_KUBECTL}" \
  SKIP_MIGRATIONS=true \
  IMAGE_REGISTRY=ghcr.io/wujunhui99/agents_im \
  IMAGE_TAG=latest \
  IMAGE_SERVICES=web \
  ROLLOUT_SERVICES=web \
  "${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-latest-tag.out 2>/tmp/deploy-k3s-test-latest-tag.err; then
  echo "expected deploy with IMAGE_TAG=latest to fail" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if grep -Fq "set image deployment/" "${CALL_LOG}"; then
  echo "deploy with IMAGE_TAG=latest must not set image" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "mutable latest" /tmp/deploy-k3s-test-latest-tag.err; then
  echo "expected explicit latest IMAGE_TAG error" >&2
  cat /tmp/deploy-k3s-test-latest-tag.err >&2
  exit 1
fi

# Rendering must fail closed if any placeholder survives after image overrides.
: >"${CALL_LOG}"
if FAKE_KUBECTL_LOG="${CALL_LOG}" \
  FAKE_KUSTOMIZE_UNRENDERED_PLACEHOLDER=true \
  NAMESPACE=agents-im \
  KUBECTL="${FAKE_KUBECTL}" \
  SKIP_MIGRATIONS=true \
  SKIP_SET_IMAGE=true \
  ROLLOUT_SERVICES=social-rpc \
  RESTART_SERVICES=social-rpc \
  "${ROOT_DIR}/scripts/deploy-k3s.sh" >/tmp/deploy-k3s-test-placeholder-guard.out 2>/tmp/deploy-k3s-test-placeholder-guard.err; then
  echo "expected deploy with an unrendered placeholder to fail" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi

if ! grep -Fq "refusing to apply unsafe images" /tmp/deploy-k3s-test-placeholder-guard.err; then
  echo "expected placeholder guard error" >&2
  cat /tmp/deploy-k3s-test-placeholder-guard.err >&2
  exit 1
fi

if grep -Fq "bad-placeholder" "${CALL_LOG}"; then
  echo "placeholder guard must not apply manifests containing placeholders" >&2
  cat "${CALL_LOG}" >&2
  exit 1
fi
