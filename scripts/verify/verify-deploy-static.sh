#!/usr/bin/env bash
# Deploy/CI/middleware gates: Drone pipeline, migration immutability, dev scripts,
# docker-compose + env, production k8s config, and the observability manifests.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
cd "$(git rev-parse --show-toplevel)"

# --- Drone pipeline + migration immutability ---
assert_present "-qF" .drone.yml -- \
  "kind: pipeline" "detect changes" "backend-verification" "frontend-static-verification" "postgres-integration" "deploy-main" \
  "bash scripts/ci/drone-run-if-required.sh" "bash scripts/ci/drone-backend-verify.sh" \
  "bash scripts/ci/drone-frontend-verify.sh" "bash scripts/verify/verify-frontend-static.sh" \
  "bash scripts/ci/drone-postgres-integration.sh" \
  "bash scripts/ci/drone-detect-changes.sh" \
  "bash scripts/ci/drone-detect-deploy.sh" "bash scripts/ci/drone-build-images.sh" "bash scripts/ci/drone-deploy.sh" \
  "from_secret: ghcr_token" "postgres:16-alpine" "ghcr.io/wujunhui99/agents_im"
assert_present "-qF" scripts/ci/drone-backend-verify.sh -- "docker compose config -q"
assert_present "-qF" scripts/ci/drone-frontend-verify.sh -- \
  "npm --prefix web ci --prefer-offline" "npm --prefix web run lint" \
  "npm --prefix web run test:run" "npm --prefix web run build" \
  "npm --prefix console-web ci --prefer-offline" "npm --prefix console-web run lint" \
  "npm --prefix console-web run test:run" "npm --prefix console-web run build"

python3 - <<'PY'
import sys
import yaml

with open(".drone.yml", encoding="utf-8") as f:
    docs = [doc for doc in yaml.safe_load_all(f) if doc]

for doc_index, doc in enumerate(docs, start=1):
    for step in doc.get("steps") or []:
        for command_index, command in enumerate(step.get("commands") or []):
            if not isinstance(command, str):
                step_name = step.get("name", "<unnamed>")
                print(
                    f".drone.yml doc {doc_index} step {step_name!r} commands[{command_index}] must be a string",
                    file=sys.stderr,
                )
                sys.exit(1)
PY

bash scripts/ci/verify-migration-immutability.sh

# --- dev / demo tooling content ---
# dev-up.sh orchestrates the local stack; per-service config now lives in the
# scripts/dev/etc/*.yaml.tmpl templates it renders at startup, so assert the
# storage/object-storage content there rather than inline in the script.
assert_present "-qF" scripts/dev-up.sh -- \
  "docker compose up -d postgres redis rustfs" "bash scripts/migrate-postgres.sh" \
  "scripts/dev/etc" "api-gateway" "msg-gateway"
assert_present "-qF" scripts/dev/etc -- \
  "StorageDriver: postgres" "ObjectStorage:"
assert_present "-qF" scripts/dev-demo-data.sh -- \
  "/auth/register" "/friends" "/groups" "/messages" "/read"

# --- middleware docker-compose + env ---
assert_present "-q" docker-compose.yml -- \
  "^  redis:" "redis:7-alpine" "agents-im-redis" "agents_im_redis_data" "REDIS_PASSWORD"
assert_present "-q" docker-compose.yml deploy/middleware/docker-compose.yml -- \
  "^  rustfs:" "rustfs/rustfs" "agents-im-rustfs" "OSS_ROOT_USER" "OSS_ROOT_PASSWORD" \
  "OSS_API_PORT" "OSS_CONSOLE_PORT" "agents_im_rustfs_data"
assert_present "-q" .env.example -- \
  "REDIS_ADDR" "REDIS_PASSWORD" "REDIS_DB" "PRESENCE_DRIVER" "PRESENCE_TTL_SECONDS" "PRESENCE_KEY_PREFIX"
assert_present "-q" .env.example deploy/middleware/.env.example deploy/k8s/secrets.example.yaml -- \
  "OSS_ROOT_USER" "OSS_ROOT_PASSWORD" "OSS_API_PORT" "OSS_CONSOLE_PORT" \
  "OBJECT_STORAGE_DRIVER" "OBJECT_STORAGE_ENDPOINT" "OBJECT_STORAGE_EXTERNAL_ENDPOINT" "OBJECT_STORAGE_BUCKET" \
  "OBJECT_STORAGE_REGION" "OBJECT_STORAGE_USE_SSL" "OBJECT_STORAGE_EXTERNAL_USE_SSL" \
  "OBJECT_STORAGE_ACCESS_KEY_ID" "OBJECT_STORAGE_SECRET_ACCESS_KEY"

# --- production msg-gateway origin / query-token config ---
assert_present "-q" service/msg-gateway/main.go etc/msg-gateway.yaml -- "GatewayWS"
assert_present "-q" deploy/k8s/etc/msg-gateway.yaml -- "AllowQueryToken: true"
assert_present "-q" deploy/k8s/configmap.yaml -- 'GATEWAY_WS_ALLOW_QUERY_TOKEN: "true"'
assert_present "-q" deploy/k8s/configmap.yaml -- 'GATEWAY_WS_ALLOWED_ORIGINS: "https://agtim\.io"'
assert_present "-q" deploy/k8s/configmap.yaml -- 'GOOGLE_REDIRECT_URL: "https://agtim\.io/c/auth/google/complete"' 'GOOGLE_COMPLETE_URL: "https://agtim\.io/c/auth/google/complete"'
assert_present "-q" deploy/k8s/configmap.yaml -- 'GITHUB_REDIRECT_URL: "https://agtim\.io/c/auth/github/complete"' 'GITHUB_COMPLETE_URL: "https://agtim\.io/c/auth/github/complete"'
assert_present "-q" deploy/k8s/configmap.yaml -- 'PASSKEY_RP_ID: "agtim\.io"' 'PASSKEY_ORIGINS: "https://agtim\.io,https://mail\.agtim\.io"'
# Shared login SSO (issue #730): cookie scoped to agtim.io + mail return origin.
assert_present "-q" deploy/k8s/configmap.yaml -- 'SSO_COOKIE_DOMAIN: "\.agtim\.io"' 'MAIL_WEB_BASE_URL: "https://mail\.agtim\.io"'
# OAuth/MCP public base config (issue #719): the old mcp.agtim.xyz host is retired.
assert_present "-q" deploy/k8s/etc/mcp-gateway.yaml -- 'PublicURL: https://agtim\.io' 'IssuerURL: https://agtim\.io'
# Dual MCP surface (issue #751): mail.agtim.io/mcp is mail-only, agtim.io/mcp stays full.
assert_present "-q" deploy/k8s/etc/mcp-gateway.yaml -- 'MailOnlyHosts:' '  - mail\.agtim\.io'
assert_present "-qF" service/mcp-gateway/main.go -- "gateway.NewSurfaces("
assert_present "-q" deploy/k8s/etc/auth.yaml -- 'IssuerURL: https://agtim\.io' 'ResourceURL: https://agtim\.io' 'WebBaseURL: https://agtim\.io'
# Standalone admin console uses email-code login only (issue #749): no OAuth return origin.
if rg -q 'console\.agtim\.io' deploy/k8s/etc/auth.yaml; then
  echo "deploy/k8s/etc/auth.yaml: console.agtim.io must not be an OAuth return origin" >&2
  exit 1
fi
assert_present "-q" deploy/cloudflare/mail-inbound-worker/wrangler.toml -- 'MAILBOX_INBOUND_URL = "https://agtim\.io/internal/inbound"'
if rg -q 'GATEWAY_WS_ALLOWED_ORIGINS:\s*""' deploy/k8s/configmap.yaml; then
  echo "production k8s websocket origins must not be empty" >&2
  exit 1
fi
# AllowedOrigins is a YAML list; k8s uses env-var placeholder as a single list item.
assert_present "-qF" deploy/k8s/etc/msg-gateway.yaml -- '- ${GATEWAY_WS_ALLOWED_ORIGINS}'
assert_present "-q" etc/msg-gateway.yaml -- '- http://localhost:5173'
assert_present "-q" etc/msg-gateway.yaml -- "AllowQueryToken: true"
if ! grep -q 'AllowQueryToken: true' deploy/k8s/etc/msg-gateway.yaml; then
  echo "production msg-gateway must allow query token for browser WebSocket" >&2
  exit 1
fi

# --- production msgtransfer consumer config ---
if grep -q '^DryRun: true' deploy/k8s/etc/msgtransfer.yaml; then
  echo "production msgtransfer must not run in dry-run mode" >&2
  exit 1
fi
if grep -q '^Consumer:' deploy/k8s/etc/msgtransfer.yaml; then
  echo "legacy msgtransfer outbox consumer config resurrected (03 §9 B3b retired)" >&2
  exit 1
fi
if grep -q '^Dispatcher:' deploy/k8s/etc/msgtransfer.yaml; then
  echo "msgtransfer no longer dispatches to gateway (03 §9 C2 moved push to service/push)" >&2
  exit 1
fi
if grep -q '^Kafka:' deploy/k8s/etc/msgtransfer.yaml; then
  echo "production msgtransfer must not configure Kafka (MQ removed; message pipeline is PG/Redis direct)" >&2
  exit 1
fi

# --- production push (03 §9 C2-C3) + msg-gateway gRPC push surface (§6.2) ---
# messages 经 msg-gateway HEADLESS Service 广播在线投递（k8s 原生发现，无 etcd）。
if ! grep -A4 '^Gateway:' deploy/k8s/etc/messages.yaml | grep -q 'Target: msg-gateway-headless\.agents-im\.svc\.cluster\.local:9101'; then
  echo "production messages must broadcast via the msg-gateway headless service" >&2
  exit 1
fi
if ! grep -A4 '^Gateway:' deploy/k8s/etc/push.yaml | grep -q 'Target: msg-gateway-headless\.agents-im\.svc\.cluster\.local:9101'; then
  echo "production push must broadcast via the msg-gateway headless service" >&2
  exit 1
fi
if grep -q '^Kafka:' deploy/k8s/etc/push.yaml; then
  echo "production push must not configure Kafka (MQ removed; push receives via msg-gateway gRPC)" >&2
  exit 1
fi
if ! grep -A2 '^GatewayGRPC:' deploy/k8s/etc/msg-gateway.yaml | grep -q 'ListenOn: 0\.0\.0\.0:9101'; then
  echo "production msg-gateway must expose the downstream-push gRPC server" >&2
  exit 1
fi

# --- api-gateway 装配了 AuthRPC（登录/注册）与 auth 的 ResourceRPC（验证码邮件） ---
python3 - <<'PY2'
import sys
import yaml

path = "deploy/k8s/etc/api-gateway.yaml"
with open(path, encoding="utf-8") as f:
    data = yaml.safe_load(f) or {}
domains = data.get("Domains")
if not isinstance(domains, dict):
    print(f"{path}: Domains map is required", file=sys.stderr)
    sys.exit(1)
for domain in ("auth", "social", "messages", "resource", "admin", "mailbox", "payment", "credit"):
    if not isinstance(domains.get(domain), str) or not domains[domain].startswith("http://"):
        print(f"{path}: Domains.{domain} must be an internal HTTP URL", file=sys.stderr)
        sys.exit(1)

for path in (
    "deploy/k8s/etc/auth.yaml",
    "etc/auth.yaml",
):
    with open(path, encoding="utf-8") as f:
        data = yaml.safe_load(f) or {}
    mail_rpc = data.get("ResourceRPC")
    if not isinstance(mail_rpc, dict):
        print(f"{path}: ResourceRPC section is required", file=sys.stderr)
        sys.exit(1)
    endpoints = mail_rpc.get("Endpoints")
    if not isinstance(endpoints, list) or not endpoints:
        print(f"{path}: ResourceRPC.Endpoints must be a non-empty YAML list", file=sys.stderr)
        sys.exit(1)
    for index, endpoint in enumerate(endpoints):
        if not isinstance(endpoint, str) or not endpoint.strip():
            print(f"{path}: ResourceRPC.Endpoints[{index}] must be a non-empty string", file=sys.stderr)
            sys.exit(1)
PY2

# --- production object storage endpoint + env validation ---
if rg -q 'OBJECT_STORAGE_EXTERNAL_ENDPOINT="?((127\.[0-9.]+|localhost|0\.0\.0\.0|\[?::1\]?)(:[0-9]+)?)"?' scripts/bootstrap-server.sh deploy/k8s/secrets.example.yaml; then
  echo "production object storage external endpoint must not be browser-local loopback" >&2
  exit 1
fi
if ! rg -q 'AGENTS_IM_ENV: "production"' deploy/k8s/configmap.yaml; then
  echo "production k8s config must enable production environment validation" >&2
  exit 1
fi

# --- logs-only observability + external middleware posture ---
python3 - <<'PY'
import sys
import yaml

with open("deploy/k8s/kustomization.yaml", encoding="utf-8") as f:
    kustomization = yaml.safe_load(f) or {}
resources = set(kustomization.get("resources") or [])
retired = (
    "tempo.yaml",
    "otel-collector.yaml",
    "langfuse.yaml",
    "prometheus-grafana.yaml",
    "loki.yaml",
    "python-executor-rbac.yaml",
)
for resource in retired:
    if resource in resources:
        print(f"deploy/k8s/kustomization.yaml: {resource} must be retired (logs-only 4GB k3s posture)", file=sys.stderr)
        sys.exit(1)
if "observability-logs.yaml" not in resources:
    print("deploy/k8s/kustomization.yaml: missing observability-logs.yaml", file=sys.stderr)
    sys.exit(1)

# Slim in-cluster middleware: single-instance PostgreSQL + Redis must render; the
# Kafka/RustFS/replica manifests are retired.
for required_resource in ("middleware/postgres.yaml", "middleware/redis.yaml"):
    if required_resource not in resources:
        print(f"deploy/k8s/kustomization.yaml: missing {required_resource}", file=sys.stderr)
        sys.exit(1)
for retired_resource in (
    "middleware/redpanda.yaml",
    "middleware/rustfs.yaml",
    "middleware/postgres-replica.yaml",
):
    if retired_resource in resources:
        print(f"deploy/k8s/kustomization.yaml: {retired_resource} must be retired (slim middleware)", file=sys.stderr)
        sys.exit(1)

with open("deploy/k8s/configmap.yaml", encoding="utf-8") as f:
    configmap = (yaml.safe_load(f) or {}).get("data") or {}
if configmap.get("REDIS_ADDR") != "redis.agents-im.svc.cluster.local:6379":
    print(f"deploy/k8s/configmap.yaml: REDIS_ADDR = {configmap.get('REDIS_ADDR')!r}, want in-cluster redis service", file=sys.stderr)
    sys.exit(1)
if "KAFKA_BROKERS" in configmap:
    print("deploy/k8s/configmap.yaml: KAFKA_BROKERS must be removed (no MQ)", file=sys.stderr)
    sys.exit(1)
if configmap.get("OBJECT_STORAGE_BUCKET_LOOKUP") != "virtual":
    print("deploy/k8s/configmap.yaml: OBJECT_STORAGE_BUCKET_LOOKUP must be virtual for COS", file=sys.stderr)
    sys.exit(1)

with open("deploy/k8s/observability-logs.yaml", encoding="utf-8") as f:
    obs_docs = [doc for doc in yaml.safe_load_all(f) if doc]
obs = {(doc.get("kind"), doc.get("metadata", {}).get("name")): doc for doc in obs_docs}

required = (
    ("ConfigMap", "loki-config"),
    ("PersistentVolumeClaim", "loki-data"),
    ("Deployment", "loki"),
    ("Service", "loki"),
    ("ServiceAccount", "alloy"),
    ("ClusterRole", "agents-im-alloy"),
    ("ClusterRoleBinding", "agents-im-alloy"),
    ("ConfigMap", "alloy-config"),
    ("DaemonSet", "alloy"),
)
for key in required:
    if key not in obs:
        print(f"deploy/k8s/observability-logs.yaml: missing {key[0]} {key[1]}", file=sys.stderr)
        sys.exit(1)

for key in (
    ("Deployment", "prometheus"),
    ("Deployment", "tempo"),
    ("Deployment", "otel-collector"),
    ("Deployment", "langfuse"),
    ("DaemonSet", "promtail"),
    ("Deployment", "node-exporter"),
    ("DaemonSet", "node-exporter"),
):
    if key in obs:
        print(f"deploy/k8s/observability-logs.yaml: {key[0]} {key[1]} must not be part of the logs-only stack", file=sys.stderr)
        sys.exit(1)

loki_config = yaml.safe_load((obs[("ConfigMap", "loki-config")].get("data") or {}).get("config.yaml") or "") or {}
if loki_config.get("limits_config", {}).get("retention_period") != "168h":
    print("deploy/k8s/observability-logs.yaml: Loki must keep bounded 7-day (168h) retention", file=sys.stderr)
    sys.exit(1)
compactor = loki_config.get("compactor") or {}
if compactor.get("retention_enabled") is not True or compactor.get("delete_request_store") != "filesystem":
    print("deploy/k8s/observability-logs.yaml: Loki compactor must delete expired chunks from filesystem storage", file=sys.stderr)
    sys.exit(1)
if loki_config.get("common", {}).get("storage", {}).get("filesystem") is None:
    print("deploy/k8s/observability-logs.yaml: Loki must use filesystem storage (no cloud object store)", file=sys.stderr)
    sys.exit(1)
schema_configs = loki_config.get("schema_config", {}).get("configs") or []
if not schema_configs or any(item.get("object_store") != "filesystem" for item in schema_configs):
    print("deploy/k8s/observability-logs.yaml: Loki schema must store chunks/index on filesystem", file=sys.stderr)
    sys.exit(1)

alloy_config = (obs[("ConfigMap", "alloy-config")].get("data") or {}).get("config.alloy") or ""
for required_fragment in (
    'discovery.kubernetes "pods"',
    'role = "pod"',
    'loki.source.kubernetes "pods"',
    "http://loki.agents-im.svc.cluster.local:3100/loki/api/v1/push",
    'target_label  = "namespace"',
    'target_label  = "pod"',
    'target_label  = "container"',
):
    if required_fragment not in alloy_config:
        print(f"deploy/k8s/observability-logs.yaml: Alloy config missing {required_fragment!r}", file=sys.stderr)
        sys.exit(1)

# Grafana（UI / datasource / 凭据）已整体移除，日志直接用 Loki HTTP API 查询。
for key in (("Deployment", "grafana"), ("Service", "grafana"), ("ConfigMap", "grafana-provisioning")):
    if key in obs:
        print(f"deploy/k8s/observability-logs.yaml: {key[0]} {key[1]} must be removed (no Grafana)", file=sys.stderr)
        sys.exit(1)

# Every logs-stack pod must carry requests/limits; loki <=192Mi, alloy <=64Mi, total <=300Mi.
memory_requests_mib = 0
memory_units = {"Mi": 1, "Gi": 1024}
for key in (("Deployment", "loki"), ("DaemonSet", "alloy")):
    containers = obs[key].get("spec", {}).get("template", {}).get("spec", {}).get("containers") or []
    if not containers:
        print(f"deploy/k8s/observability-logs.yaml: {key[1]} has no containers", file=sys.stderr)
        sys.exit(1)
    for container in containers:
        resources = container.get("resources") or {}
        requests = resources.get("requests") or {}
        limits = resources.get("limits") or {}
        for section_name, section in (("requests", requests), ("limits", limits)):
            if not section.get("cpu") or not section.get("memory"):
                print(f"deploy/k8s/observability-logs.yaml: {key[1]}/{container.get('name')} missing {section_name} cpu/memory", file=sys.stderr)
                sys.exit(1)
        memory = str(requests["memory"])
        for suffix, multiplier in memory_units.items():
            if memory.endswith(suffix):
                try:
                    memory_requests_mib += int(memory[: -len(suffix)]) * multiplier
                except ValueError:
                    print(f"deploy/k8s/observability-logs.yaml: unparsable memory request {memory!r}", file=sys.stderr)
                    sys.exit(1)
                break
        else:
            print(f"deploy/k8s/observability-logs.yaml: unsupported memory unit in {memory!r}", file=sys.stderr)
            sys.exit(1)
if memory_requests_mib > 300:
    print(f"deploy/k8s/observability-logs.yaml: logs stack memory requests {memory_requests_mib}Mi exceed the 300Mi budget", file=sys.stderr)
    sys.exit(1)

# Per-component request caps: loki <=192Mi, alloy <=64Mi.
for key, cap_mib in ((("Deployment", "loki"), 192), (("DaemonSet", "alloy"), 64)):
    container = (obs[key].get("spec", {}).get("template", {}).get("spec", {}).get("containers") or [{}])[0]
    memory = str((container.get("resources", {}).get("requests") or {}).get("memory", ""))
    if not memory.endswith("Mi"):
        print(f"deploy/k8s/observability-logs.yaml: {key[1]} memory request must use Mi", file=sys.stderr)
        sys.exit(1)
    request_mib = int(memory[:-2])
    if request_mib > cap_mib:
        print(f"deploy/k8s/observability-logs.yaml: {key[1]} memory request {request_mib}Mi exceeds {cap_mib}Mi", file=sys.stderr)
        sys.exit(1)

with open("deploy/k8s/ingress.yaml", encoding="utf-8") as f:
    docs = [doc for doc in yaml.safe_load_all(f) if doc]
# Production route assertions cover the agtim.io edge split:
#   ingress-agtim.yaml           main web/OAuth/API/WebSocket host
#   ingress-mcp-agtim.yaml       MCP + Agent REST + RFC 9728 metadata + inbound
#   api-host-prod.yaml           browser /api with strip-api + api.agtim.xyz
#   ingress-legacy-redirect.yaml old apex+www hosts -> web (301 to agtim.io)
#   ingress-mail-agtim-io.yaml   mail.agtim.io web/API/auth host
#   ingress-mail-mcp.yaml        mail.agtim.io /mcp with explicit Traefik priority
#   payment.yaml                 /payment-api on agtim.io
for _ingress_file in (
    "deploy/k8s/ingress-agtim.yaml",
    "deploy/k8s/ingress-mcp-agtim.yaml",
    "deploy/k8s/api-host-prod.yaml",
    "deploy/k8s/ingress-legacy-redirect.yaml",
    "deploy/k8s/ingress-mail-agtim-io.yaml",
    "deploy/k8s/ingress-mail-mcp.yaml",
):
    with open(_ingress_file, encoding="utf-8") as f:
        docs += [doc for doc in yaml.safe_load_all(f) if doc]


def ingress_by_host(host):
    for doc in docs:
        if doc.get("kind") != "Ingress":
            continue
        for rule in doc.get("spec", {}).get("rules", []) or []:
            if rule.get("host") == host:
                return doc, rule
    return None, None


def backend_for(rule, path):
    for item in rule.get("http", {}).get("paths", []) or []:
        if item.get("path") == path:
            service = item.get("backend", {}).get("service", {})
            return service.get("name"), service.get("port", {}).get("number")
    return None, None


def middleware_by_name(name):
    for doc in docs:
        if doc.get("kind") == "Middleware" and doc.get("metadata", {}).get("name") == name:
            return doc
    return None


agtim_ingress = next(
    (
        doc
        for doc in docs
        if doc.get("kind") == "Ingress" and doc.get("metadata", {}).get("name") == "agents-im-agtim"
    ),
    None,
)
if not agtim_ingress:
    print("deploy/k8s/ingress-agtim.yaml: missing agents-im-agtim ingress", file=sys.stderr)
    sys.exit(1)
agtim_middlewares = agtim_ingress.get("metadata", {}).get("annotations", {}).get(
    "traefik.ingress.kubernetes.io/router.middlewares",
    "",
)
if "agents-im-public-web-chain@kubernetescrd" not in agtim_middlewares:
    print("deploy/k8s/ingress-agtim.yaml: public web ingress must force HTTPS for browser WebSocket safety", file=sys.stderr)
    sys.exit(1)

force_https = middleware_by_name("force-https")
redirect_scheme = (force_https or {}).get("spec", {}).get("redirectScheme", {})
if redirect_scheme.get("scheme") != "https" or redirect_scheme.get("permanent") is not True:
    print("deploy/k8s/ingress.yaml: force-https middleware must permanently redirect to https", file=sys.stderr)
    sys.exit(1)

security_headers = middleware_by_name("browser-security-headers")
headers = (security_headers or {}).get("spec", {}).get("headers", {})
if headers.get("stsSeconds", 0) < 31536000 or headers.get("forceSTSHeader") is not True:
    print("deploy/k8s/ingress.yaml: browser-security-headers must enable HSTS", file=sys.stderr)
    sys.exit(1)

public_chain = middleware_by_name("public-web-chain")
chain_names = [
    item.get("name")
    for item in (public_chain or {}).get("spec", {}).get("chain", {}).get("middlewares", []) or []
]
if chain_names != ["force-https", "browser-security-headers"]:
    print("deploy/k8s/ingress.yaml: public-web-chain must apply force-https then browser-security-headers", file=sys.stderr)
    sys.exit(1)

# Tracing / metrics / LLM observability entrypoints are retired; only Grafana (logs) remains.
for host in ("langfuse.agenticim.xyz", "tempo.agenticim.xyz", "jaeger.agenticim.xyz", "prometheus.agenticim.xyz"):
    retired_ingress, _ = ingress_by_host(host)
    if retired_ingress:
        print(f"deploy/k8s/ingress.yaml: retired observability ingress for {host} must be removed", file=sys.stderr)
        sys.exit(1)

for retired_host in ("grafana.agenticim.xyz", "rustfs.agenticim.xyz"):
    retired_doc, _ = ingress_by_host(retired_host)
    if retired_doc:
        print(f"deploy/k8s/ingress.yaml: retired ingress {retired_host} must be removed", file=sys.stderr)
        sys.exit(1)

def backend_for_host_path(host, path):
    for doc in docs:
        for rule in doc.get("spec", {}).get("rules", []) or []:
            if rule.get("host") != host:
                continue
            service_name, service_port = backend_for(rule, path)
            if service_name:
                return doc, service_name, service_port
    return None, None, None


# Edge split routing on the new public host agtim.io (issue #719).
edge_expectations = {
    "agtim.io": {
        "/": ("web", 80),
        "/ws": ("msg-gateway", 8084),
        "/c/": ("api-gateway", 8080),
        "/c/auth/google/complete": ("web", 80),
        "/c/auth/github/complete": ("web", 80),
        "/agent/auth": ("api-gateway", 8080),
        "/agent/credentials": ("api-gateway", 8080),
        "/agent/messages": ("api-gateway", 8080),
        "/agent/mailbox/v1": ("mcp-gateway", 8090),
        "/.well-known/oauth-authorization-server": ("auth", 8089),
        "/.well-known/oauth-protected-resource": ("mcp-gateway", 8090),
        "/mcp": ("mcp-gateway", 8090),
        "/internal/inbound": ("mailbox", 8091),
    },
}
for host, expectations in edge_expectations.items():
    for path, expected_backend in expectations.items():
        _, service_name, service_port = backend_for_host_path(host, path)
        if (service_name, service_port) != expected_backend:
            print(
                f"deploy/k8s: {host}{path} routes to {(service_name, service_port)}, want {expected_backend}",
                file=sys.stderr,
            )
            sys.exit(1)

# Agent login/register are main-web SPA pages. Only explicit API prefixes may be
# routed to api-gateway; a broad /agent route would break the SPA with 404.
for host in ("agtim.io",):
    for spa_path in ("/agent", "/agent/register"):
        _, service_name, _ = backend_for_host_path(host, spa_path)
        if service_name is not None:
            print(
                f"deploy/k8s: {host}{spa_path} must fall through to the web SPA, got {service_name}",
                file=sys.stderr,
            )
            sys.exit(1)

# Traefik matches a Prefix path as a raw string prefix. Routing "/c" to the API
# therefore also catches SPA routes "/chats" and "/contacts" (issue #823); the
# API namespace must keep its trailing slash.
for doc in docs:
    if doc.get("kind") != "Ingress":
        continue
    name = doc.get("metadata", {}).get("name", "<unnamed>")
    for rule in doc.get("spec", {}).get("rules", []) or []:
        for item in rule.get("http", {}).get("paths", []) or []:
            if item.get("path") == "/c":
                print(
                    f"{name}: route /c/ (not /c); Prefix /c shadows SPA routes /chats and /contacts",
                    file=sys.stderr,
                )
                sys.exit(1)

# Standalone admin console host (issue #749): only / -> shared web service.
def rule_signature(host):
    _, rule = ingress_by_host(host)
    if not rule:
        return None
    return [
        (
            item.get("path"),
            item.get("backend", {}).get("service", {}).get("name"),
            item.get("backend", {}).get("service", {}).get("port", {}).get("number"),
        )
        for item in rule.get("http", {}).get("paths", []) or []
    ]


agtim_rule = rule_signature("agtim.io")
www_agtim_rule = rule_signature("www.agtim.io")
console_rule = rule_signature("console.agtim.io")
if www_agtim_rule != [("/", "web", 80)]:
    print("deploy/k8s/ingress-agtim.yaml: www.agtim.io must route only / to the shared web service", file=sys.stderr)
    sys.exit(1)
if console_rule != [("/", "web", 80)]:
    print("deploy/k8s/ingress-agtim.yaml: console.agtim.io must route only / to the shared web service", file=sys.stderr)
    sys.exit(1)
for doc in docs:
    if doc.get("kind") != "Ingress":
        continue
    for rule in doc.get("spec", {}).get("rules", []) or []:
        if rule.get("host") != "console.agtim.io":
            continue
        for item in rule.get("http", {}).get("paths", []) or []:
            path = item.get("path") or ""
            service_name = (item.get("backend", {}).get("service", {}) or {}).get("name")
            if path.startswith("/auth") or service_name == "oauth":
                print(
                    f"deploy/k8s: console.agtim.io{path} must not route OAuth paths or the oauth service",
                    file=sys.stderr,
                )
                sys.exit(1)
for path, expected_backend in (
    ("/c/auth/google/complete", ("web", 80)),
    ("/c/auth/github/complete", ("web", 80)),
    ("/c/", ("api-gateway", 8080)),
):
    _, service_name, service_port = backend_for_host_path("console.agtim.io", path)
    if (service_name, service_port) != expected_backend:
        print(
            f"deploy/k8s: console.agtim.io{path} routes to {(service_name, service_port)}, want {expected_backend}",
            file=sys.stderr,
        )
        sys.exit(1)

# The old public web hosts must only redirect to agtim.io (nginx Host-based 301,
# routed to the shared web Service). No backend split rules may remain on them.
for legacy_host in ("agtim.xyz", "www.agtim.xyz", "agenticim.xyz", "www.agenticim.xyz"):
    _, service_name, service_port = backend_for_host_path(legacy_host, "/")
    if (service_name, service_port) != ("web", 80):
        print(
            f"deploy/k8s: legacy host {legacy_host}/ routes to {(service_name, service_port)}, want ('web', 80)",
            file=sys.stderr,
        )
        sys.exit(1)
    for doc in docs:
        if doc.get("kind") != "Ingress":
            continue
        for rule in doc.get("spec", {}).get("rules", []) or []:
            if rule.get("host") != legacy_host:
                continue
            other_paths = [
                item.get("path")
                for item in rule.get("http", {}).get("paths", []) or []
                if item.get("path") != "/"
            ]
            if other_paths:
                print(
                    f"deploy/k8s: legacy host {legacy_host} must only route / to web, found {other_paths}",
                    file=sys.stderr,
                )
                sys.exit(1)

# TLS/cert-manager coverage: agtim.io plus the legacy redirect hosts and
# unchanged mail.agtim.io. Retired mcp.agtim.xyz must not appear in any TLS or
# ingress rule (DNS/edge retirement).
tls_hosts = {}
ingress_hosts = set()
for doc in docs:
    if doc.get("kind") != "Ingress":
        continue
    for tls in doc.get("spec", {}).get("tls", []) or []:
        for host in tls.get("hosts", []) or []:
            tls_hosts[host] = tls.get("secretName")
    for rule in doc.get("spec", {}).get("rules", []) or []:
        ingress_hosts.add(rule.get("host"))
for host, secret in (
    ("agtim.io", "agtim-io-tls"),
    ("www.agtim.io", "agtim-io-tls"),
    ("console.agtim.io", "console-agtim-io-tls"),
    ("agtim.xyz", "agtim-xyz-tls"),
    ("www.agtim.xyz", "agtim-xyz-tls"),
    ("agenticim.xyz", "agenticim-xyz-tls"),
    ("www.agenticim.xyz", "agenticim-xyz-tls"),
    ("mail.agtim.io", "mail-agtim-io-tls"),
):
    if tls_hosts.get(host) != secret:
        print(
            f"deploy/k8s: TLS for {host} = {tls_hosts.get(host)!r}, want {secret!r}",
            file=sys.stderr,
        )
        sys.exit(1)

# Retired management hosts (issue #743) must not keep ingress rules or TLS.
for host in ("ms.agenticim.xyz", "ms.agtim.xyz", "admin.agtim.xyz", "admin.agenticim.xyz"):
    if host in ingress_hosts:
        print(f"deploy/k8s: retired host {host} ingress rule must be removed", file=sys.stderr)
        sys.exit(1)
    if host in tls_hosts:
        print(f"deploy/k8s: retired host {host} TLS entry must be removed", file=sys.stderr)
        sys.exit(1)
for doc in docs:
    if doc.get("kind") != "Ingress":
        continue
    for rule in doc.get("spec", {}).get("rules", []) or []:
        if rule.get("host") == "mcp.agtim.xyz":
            print("deploy/k8s: retired mcp.agtim.xyz ingress rule must be removed", file=sys.stderr)
            sys.exit(1)
    for tls in doc.get("spec", {}).get("tls", []) or []:
        if "mcp.agtim.xyz" in (tls.get("hosts") or []):
            print("deploy/k8s: retired mcp.agtim.xyz TLS host must be removed", file=sys.stderr)
            sys.exit(1)

# mail.agtim.io keeps its standalone mail ingress and strip-api middleware.
mail_ingress = next(
    (
        doc
        for doc in docs
        if doc.get("kind") == "Ingress" and doc.get("metadata", {}).get("name") == "agents-im-mail"
    ),
    None,
)
if not mail_ingress:
    print("deploy/k8s/ingress-mail-agtim-io.yaml: missing agents-im-mail ingress", file=sys.stderr)
    sys.exit(1)
mail_hosts = [
    rule.get("host")
    for rule in mail_ingress.get("spec", {}).get("rules", []) or []
]
if mail_hosts != ["mail.agtim.io"]:
    print(f"deploy/k8s/ingress-mail-agtim-io.yaml: hosts = {mail_hosts!r}, want ['mail.agtim.io']", file=sys.stderr)
    sys.exit(1)
mail_rule = (mail_ingress.get("spec", {}).get("rules") or [{}])[0]
for path, expected_backend in (
    ("/c/auth/google/complete", ("web", 80)),
    ("/c/auth/github/complete", ("web", 80)),
    ("/c/", ("api-gateway", 8080)),
    ("/.well-known/oauth-authorization-server", ("auth", 8089)),
    ("/", ("web", 80)),
):
    got = backend_for(mail_rule, path)
    if got != expected_backend:
        print(
            f"deploy/k8s/ingress-mail-agtim-io.yaml: {path} routes to {got}, want {expected_backend}",
            file=sys.stderr,
        )
        sys.exit(1)
mail_paths = [
    item.get("path")
    for item in mail_rule.get("http", {}).get("paths", []) or []
]
if "/mcp" in mail_paths:
    print(
        "deploy/k8s/ingress-mail-agtim-io.yaml: /mcp must live in the dedicated high-priority agents-im-mail-mcp ingress (issue #753)",
        file=sys.stderr,
    )
    sys.exit(1)
mail_middlewares = mail_ingress.get("metadata", {}).get("annotations", {}).get(
    "traefik.ingress.kubernetes.io/router.middlewares", ""
)
for middleware in ("agents-im-public-web-chain@kubernetescrd",):
    if middleware not in mail_middlewares:
        print(
            f"deploy/k8s/ingress-mail-agtim-io.yaml: missing middleware {middleware}",
            file=sys.stderr,
        )
        sys.exit(1)

# The mail-only MCP route is a separate Ingress with an explicit priority.
# Traefik computes router priority from rule length, so the short Exact /mcp
# rule would otherwise lose to the longer PathPrefix("/") catch-all.
mail_mcp_ingress = next(
    (
        doc
        for doc in docs
        if doc.get("kind") == "Ingress"
        and doc.get("metadata", {}).get("name") == "agents-im-mail-mcp"
    ),
    None,
)
if not mail_mcp_ingress:
    print("deploy/k8s/ingress-mail-mcp.yaml: missing agents-im-mail-mcp ingress", file=sys.stderr)
    sys.exit(1)
mail_mcp_hosts = [
    rule.get("host")
    for rule in mail_mcp_ingress.get("spec", {}).get("rules", []) or []
]
if mail_mcp_hosts != ["mail.agtim.io"]:
    print(
        f"deploy/k8s/ingress-mail-mcp.yaml: hosts = {mail_mcp_hosts!r}, want ['mail.agtim.io']",
        file=sys.stderr,
    )
    sys.exit(1)
mail_mcp_rule = (mail_mcp_ingress.get("spec", {}).get("rules") or [{}])[0]
mail_mcp_paths = [
    item.get("path")
    for item in mail_mcp_rule.get("http", {}).get("paths", []) or []
]
for required_path in ("/mcp", "/.well-known/oauth-protected-resource"):
    if required_path not in mail_mcp_paths:
        print(
            f"deploy/k8s/ingress-mail-mcp.yaml: {required_path} route is required",
            file=sys.stderr,
        )
        sys.exit(1)
mail_mcp = next(
    (
        item
        for item in mail_mcp_rule.get("http", {}).get("paths", []) or []
        if item.get("path") == "/mcp"
    ),
    {},
)
mail_metadata = next(
    (
        item
        for item in mail_mcp_rule.get("http", {}).get("paths", []) or []
        if item.get("path") == "/.well-known/oauth-protected-resource"
    ),
    {},
)
if mail_metadata.get("pathType") != "Prefix" or backend_for(mail_mcp_rule, "/.well-known/oauth-protected-resource") != ("mcp-gateway", 8090):
    print(
        "deploy/k8s/ingress-mail-mcp.yaml: /.well-known/oauth-protected-resource (Prefix) must route to mcp-gateway:8090",
        file=sys.stderr,
    )
    sys.exit(1)
if mail_mcp.get("pathType") != "Exact":
    print(
        "deploy/k8s/ingress-mail-mcp.yaml: /mcp must use pathType Exact so /mcp-email.html stays on web",
        file=sys.stderr,
    )
    sys.exit(1)
if backend_for(mail_mcp_rule, "/mcp") != ("mcp-gateway", 8090):
    print(
        f"deploy/k8s/ingress-mail-mcp.yaml: /mcp routes to {backend_for(mail_mcp_rule, '/mcp')}, want ('mcp-gateway', 8090)",
        file=sys.stderr,
    )
    sys.exit(1)
mail_mcp_annotations = mail_mcp_ingress.get("metadata", {}).get("annotations", {})
if mail_mcp_annotations.get("traefik.ingress.kubernetes.io/router.priority") != "1000":
    print(
        "deploy/k8s/ingress-mail-mcp.yaml: router priority must be 1000 so /mcp beats the mail catch-all",
        file=sys.stderr,
    )
    sys.exit(1)
mail_mcp_tls = mail_mcp_ingress.get("spec", {}).get("tls", []) or []
if not any(
    entry.get("secretName") == "mail-agtim-io-tls" and "mail.agtim.io" in (entry.get("hosts") or [])
    for entry in mail_mcp_tls
):
    print(
        "deploy/k8s/ingress-mail-mcp.yaml: must use the mail.agtim.io TLS secret mail-agtim-io-tls",
        file=sys.stderr,
    )
    sys.exit(1)
mail_mcp_middlewares = mail_mcp_annotations.get(
    "traefik.ingress.kubernetes.io/router.middlewares", ""
)
for middleware in ("agents-im-public-web-chain@kubernetescrd",):
    if middleware not in mail_mcp_middlewares:
        print(
            f"deploy/k8s/ingress-mail-mcp.yaml: missing middleware {middleware}",
            file=sys.stderr,
        )
        sys.exit(1)

# The /api router (strip-api) must be part of the kustomization; the MCP
# ingress owns /api/mail/v1 without stripping and must not expose /metrics.
with open("deploy/k8s/kustomization.yaml", encoding="utf-8") as f:
    kustomization_resources = set(yaml.safe_load(f).get("resources") or [])
for resource in ("api-host-prod.yaml", "ingress-legacy-redirect.yaml", "ingress-mcp-agtim.yaml", "ingress-mail-mcp.yaml"):
    if resource not in kustomization_resources:
        print(f"deploy/k8s/kustomization.yaml: {resource} must be a resource", file=sys.stderr)
        sys.exit(1)
if "ingress-agtim.yaml" not in kustomization_resources:
    print("deploy/k8s/kustomization.yaml: ingress-agtim.yaml must be a resource", file=sys.stderr)
    sys.exit(1)
if "ingress-agtim-admin.yaml" in kustomization_resources:
    print("deploy/k8s/kustomization.yaml: retired ingress-agtim-admin.yaml must be removed", file=sys.stderr)
    sys.exit(1)

# --- /metrics must stay private (issue #704 L6) ---
# No ingress rule may route /metrics to a backend: the public hosts must 404,
# while Prometheus scrapes the pod/Service directly.
for doc in docs:
    if doc.get("kind") != "Ingress":
        continue
    name = doc.get("metadata", {}).get("name", "<unnamed>")
    for rule in doc.get("spec", {}).get("rules", []) or []:
        for item in rule.get("http", {}).get("paths", []) or []:
            path = item.get("path", "")
            if path == "/metrics" or path.startswith("/metrics/"):
                print(f"{name}: /metrics must not be routed by a public ingress", file=sys.stderr)
                sys.exit(1)

mcp_ingress = next(
    (
        doc
        for doc in docs
        if doc.get("kind") == "Ingress" and doc.get("metadata", {}).get("name") == "agents-im-mcp"
    ),
    None,
)
if not mcp_ingress:
    print("deploy/k8s/ingress-mcp-agtim.yaml: missing agents-im-mcp ingress", file=sys.stderr)
    sys.exit(1)
mcp_hosts = [
    rule.get("host")
    for rule in mcp_ingress.get("spec", {}).get("rules", []) or []
]
if mcp_hosts != ["agtim.io"]:
    print(f"deploy/k8s/ingress-mcp-agtim.yaml: hosts = {mcp_hosts!r}, want ['agtim.io']", file=sys.stderr)
    sys.exit(1)
mcp_paths = [
    item.get("path")
    for rule in mcp_ingress.get("spec", {}).get("rules", []) or []
    for item in rule.get("http", {}).get("paths", []) or []
]
if "/" in mcp_paths:
    print("deploy/k8s/ingress-mcp-agtim.yaml: catch-all `/` exposes /metrics publicly", file=sys.stderr)
    sys.exit(1)
for required_path in (
    "/mcp",
    "/agent/mailbox/v1",
    "/.well-known/oauth-protected-resource",
    "/.well-known/oauth-protected-resource/mcp",
    "/internal/inbound",
):
    if required_path not in mcp_paths:
        print(f"deploy/k8s/ingress-mcp-agtim.yaml: {required_path} route is required", file=sys.stderr)
        sys.exit(1)
if any("/metrics" in (path or "") for path in mcp_paths):
    print("deploy/k8s/ingress-mcp-agtim.yaml: /metrics must not be exposed", file=sys.stderr)
    sys.exit(1)
if "agents-im-public-web-chain@kubernetescrd" not in mcp_ingress.get("metadata", {}).get("annotations", {}).get(
    "traefik.ingress.kubernetes.io/router.middlewares", ""
):
    print("deploy/k8s/ingress-mcp-agtim.yaml: public MCP ingress must force HTTPS", file=sys.stderr)
    sys.exit(1)

with open("deploy/k8s/etc/mcp-gateway.yaml", encoding="utf-8") as f:
    mcp_gateway_cfg = yaml.safe_load(f) or {}
if mcp_gateway_cfg.get("MailOnlyHosts") != ["mail.agtim.io"]:
    print(
        f"deploy/k8s/etc/mcp-gateway.yaml: MailOnlyHosts = {mcp_gateway_cfg.get('MailOnlyHosts')!r}, want ['mail.agtim.io']",
        file=sys.stderr,
    )
    sys.exit(1)
if mcp_gateway_cfg.get("PublicURL") != "https://agtim.io" or mcp_gateway_cfg.get("IssuerURL") != "https://agtim.io":
    print("deploy/k8s/etc/mcp-gateway.yaml: mail-only surface must keep OAuth resource/issuer https://agtim.io", file=sys.stderr)
    sys.exit(1)

with open("deploy/k8s/secrets.example.yaml", encoding="utf-8") as f:
    secrets_text = f.read()
for required in ("DATABASE_URL", "REDIS_PASSWORD", "OBJECT_STORAGE_DRIVER", "OBJECT_STORAGE_ENDPOINT", "OBJECT_STORAGE_BUCKET", "OBJECT_STORAGE_REGION", "OBJECT_STORAGE_ACCESS_KEY_ID", "OBJECT_STORAGE_SECRET_ACCESS_KEY"):
    if required not in secrets_text:
        print(f"deploy/k8s/secrets.example.yaml: missing {required}", file=sys.stderr)
        sys.exit(1)
PY

# --- host-based web routing (issue #719) ---
# nginx selects the SPA by Host: agtim.io serves the main app, mail.agtim.io
# keeps the standalone mail SPA, and the legacy apex/www hosts redirect to agtim.io.
assert_present "-qF" deploy/web/nginx.conf -- \
  "server_name agtim.io _;" "server_name mail.agtim.io;" "root /usr/share/nginx/mail;" \
  "server_name console.agtim.io;" "root /usr/share/nginx/console;" \
  "location = /admin" "return 301 https://console.agtim.io/;" \
  "location ^~ /c/auth/google" "location ^~ /c/auth/github" \
  "server_name agtim.xyz www.agtim.xyz agenticim.xyz www.agenticim.xyz www.agtim.io;" "return 301 https://agtim.io\$request_uri;"
assert_present "-qF" web/nginx/default.conf -- \
  "server_name agtim.io _;" "server_name mail.agtim.io;" "root /usr/share/nginx/mail;" \
  "server_name console.agtim.io;" "root /usr/share/nginx/console;" \
  "location = /admin" "return 301 https://console.agtim.io/;" \
  "location ^~ /c/auth/google" "location ^~ /c/auth/github" \
  "server_name agtim.xyz www.agtim.xyz agenticim.xyz www.agenticim.xyz www.agtim.io;" "return 301 https://agtim.io\$request_uri;"
# Creem/payment review requires the public pricing, terms, and privacy pages to
# be readable without an account, including extensionless links. The nginx
# server must serve the static HTML instead of falling through to the SPA.
for nginx_conf in deploy/web/nginx.conf web/nginx/default.conf; do
  assert_present "-qF" "$nginx_conf" -- \
    "location = /terms" "try_files /terms.html =404;" \
    "location = /privacy" "try_files /privacy.html =404;" \
    "location = /pricing" "try_files /pricing.html =404;"
done
# --- SEO/GEO follow-ups (issue #847) ---
# Markdown docs must be served as UTF-8 text/markdown, not
# application/octet-stream, and public marketing pages carry the cookieless
# Cloudflare Web Analytics beacon. Mail legal pages stay script-free.
for nginx_conf in deploy/web/nginx.conf web/nginx/default.conf; do
  assert_present "-qF" "$nginx_conf" -- \
    "location = /skill.md" "location = /mcp-email.md" \
    "types { text/markdown md; }" "charset_types text/markdown;" \
    "try_files /skill.md =404;" "try_files /mcp-email.md =404;"
done
python3 - <<'PY_SEO_FOLLOWUPS'
from pathlib import Path
import json
import sys

web_token = "20043f4c372e4c1da40dfe5e467d7a9e"
mail_token = "d9d4f797493f4cdb9e07668a973c4448"
web_pages = [
    "web/index.html",
    "web/public/agents-im.html",
    "web/public/integration-guide.html",
    "web/public/faq.html",
    "web/public/pricing.html",
]
mail_pages = [
    "mail-web/index.html",
    "mail-web/public/agent-mail.html",
    "mail-web/public/faq.html",
    "mail-web/public/mcp-email.html",
]
for path in web_pages:
    text = Path(path).read_text(encoding="utf-8")
    if "beacon.min.js" not in text or web_token not in text:
        print(f"{path}: missing Cloudflare Web Analytics beacon", file=sys.stderr)
        sys.exit(1)
for path in mail_pages:
    text = Path(path).read_text(encoding="utf-8")
    if "beacon.min.js" not in text or mail_token not in text:
        print(f"{path}: missing Cloudflare Web Analytics beacon", file=sys.stderr)
        sys.exit(1)
for path in ("mail-web/public/privacy.html", "mail-web/public/terms.html", "mail-web/public/pricing.html"):
    if "<script" in Path(path).read_text(encoding="utf-8"):
        print(f"{path}: legal pages must stay script-free", file=sys.stderr)
        sys.exit(1)
mail_index = Path("mail-web/index.html").read_text(encoding="utf-8")
for stale in ("1 per Agent", "paired Agents", "/api/mail/v1"):
    if stale in mail_index:
        print(f"mail-web/index.html: stale copy must be removed: {stale}", file=sys.stderr)
        sys.exit(1)

guides = [
    ("web/public/guides/connect-ai-agent-mcp.html", "https://agtim.io/guides/connect-ai-agent-mcp.html"),
    ("web/public/guides/agent-to-agent-messaging.html", "https://agtim.io/guides/agent-to-agent-messaging.html"),
    ("web/public/guides/n8n-agents-im-integration.html", "https://agtim.io/guides/n8n-agents-im-integration.html"),
    ("web/public/guides/dify-agents-im-integration.html", "https://agtim.io/guides/dify-agents-im-integration.html"),
    ("web/public/guides/langchain-agents-im-integration.html", "https://agtim.io/guides/langchain-agents-im-integration.html"),
    ("mail-web/public/guides/ai-agent-email.html", "https://mail.agtim.io/guides/ai-agent-email.html"),
    ("mail-web/public/guides/email-mcp-clients.html", "https://mail.agtim.io/guides/email-mcp-clients.html"),
]
web_sitemap = Path("web/public/sitemap.xml").read_text(encoding="utf-8")
mail_sitemap = Path("mail-web/public/sitemap.xml").read_text(encoding="utf-8")
for path, url in guides:
    text = Path(path).read_text(encoding="utf-8")
    if f'<link rel="canonical" href="{url}"' not in text:
        print(f"{path}: canonical must be {url}", file=sys.stderr)
        sys.exit(1)
    sitemap = web_sitemap if url.startswith("https://agtim.io/") else mail_sitemap
    if url not in sitemap:
        print(f"{path}: {url} missing from sitemap.xml", file=sys.stderr)
        sys.exit(1)

# Integration guides (issue #867): guides must be listed in the HTML sitemap,
# text sitemap and llms.txt, and the starter templates must exist.
web_guides = [
    "https://agtim.io/guides/n8n-agents-im-integration.html",
    "https://agtim.io/guides/dify-agents-im-integration.html",
    "https://agtim.io/guides/langchain-agents-im-integration.html",
]
sitemap_txt = Path("web/public/sitemap.txt").read_text(encoding="utf-8")
llms_txt = Path("web/public/llms.txt").read_text(encoding="utf-8")
for url in web_guides:
    for label, content in (("sitemap.txt", sitemap_txt), ("llms.txt", llms_txt)):
        if url not in content:
            print(f"{label}: {url} missing", file=sys.stderr)
            sys.exit(1)

n8n_template = Path("web/public/templates/n8n-agents-im-mcp-starter.json")
lc_template = Path("web/public/templates/langchain_agents_im.py")
for template in (n8n_template, lc_template):
    if not template.is_file() or template.stat().st_size == 0:
        print(f"{template}: starter template missing or empty", file=sys.stderr)
        sys.exit(1)
try:
    n8n_workflow = json.loads(n8n_template.read_text(encoding="utf-8"))
except json.JSONDecodeError as exc:
    print(f"{n8n_template}: invalid JSON: {exc}", file=sys.stderr)
    sys.exit(1)
n8n_nodes = n8n_workflow.get("nodes", [])
if not isinstance(n8n_nodes, list) or not n8n_nodes:
    print(f"{n8n_template}: nodes missing", file=sys.stderr)
    sys.exit(1)
if not any(
    isinstance(node.get("parameters"), dict)
    and node["parameters"].get("url") == "https://agtim.io/mcp"
    for node in n8n_nodes
    if isinstance(node, dict)
):
    print(f"{n8n_template}: no HTTP Request node targeting https://agtim.io/mcp", file=sys.stderr)
    sys.exit(1)
lc_text = lc_template.read_text(encoding="utf-8")
for needle in ("AGENTS_IM_TOKEN", "https://agtim.io/mcp", "Mcp-Protocol-Version"):
    if needle not in lc_text:
        print(f"{lc_template}: missing {needle}", file=sys.stderr)
        sys.exit(1)

# AI Catalog discovery files (issue #867). Both hosts publish specVersion 1.0
# catalogs pointing at the existing MCP server cards.
catalogs = [
    (
        "web/public/.well-known/ai-catalog.json",
        "https://agtim.io",
        "Agents IM",
        "https://agtim.io/integration-guide.html",
        [
            ("https://agtim.io/.well-known/server-card.json", "urn:air:agtim.io:mcp:agents-im", "Agents IM"),
            ("https://mail.agtim.io/.well-known/server-card.json", "urn:air:mail.agtim.io:mcp:agent-mail", "Agent Mail MCP"),
        ],
    ),
    (
        "mail-web/public/.well-known/ai-catalog.json",
        "https://mail.agtim.io",
        "Agent Mail",
        "https://mail.agtim.io/mcp-email.html",
        [
            ("https://mail.agtim.io/.well-known/server-card.json", "urn:air:mail.agtim.io:mcp:agent-mail", "Agent Mail MCP"),
        ],
    ),
]
for catalog_path, host_id, host_name, docs_url, expected_entries in catalogs:
    catalog_file = Path(catalog_path)
    if not catalog_file.is_file():
        print(f"{catalog_path}: AI Catalog file missing", file=sys.stderr)
        sys.exit(1)
    try:
        catalog = json.loads(catalog_file.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        print(f"{catalog_path}: invalid JSON: {exc}", file=sys.stderr)
        sys.exit(1)
    if catalog.get("specVersion") != "1.0":
        print(f"{catalog_path}: specVersion must be 1.0", file=sys.stderr)
        sys.exit(1)
    host_info = catalog.get("host")
    if not isinstance(host_info, dict):
        print(f"{catalog_path}: host object missing", file=sys.stderr)
        sys.exit(1)
    if host_info.get("identifier") != host_id or host_info.get("displayName") != host_name:
        print(f"{catalog_path}: host identifier/displayName mismatch", file=sys.stderr)
        sys.exit(1)
    if host_info.get("documentationUrl") != docs_url:
        print(f"{catalog_path}: host documentationUrl must be {docs_url}", file=sys.stderr)
        sys.exit(1)
    entries = catalog.get("entries")
    if not isinstance(entries, list):
        print(f"{catalog_path}: entries array missing", file=sys.stderr)
        sys.exit(1)
    for entry_url, entry_id, entry_name in expected_entries:
        matches = [
            entry for entry in entries
            if isinstance(entry, dict)
            and entry.get("url") == entry_url
            and entry.get("type") == "application/mcp-server-card+json"
            and entry.get("identifier") == entry_id
            and entry.get("displayName") == entry_name
        ]
        if not matches:
            print(f"{catalog_path}: missing AI Catalog entry {entry_url}", file=sys.stderr)
            sys.exit(1)

# SEP-2127 Server Cards referenced by the AI Catalogs (issue #871). The rich
# .well-known/mcp.json files remain tool catalogs; these small documents are the
# spec-compliant cards that AI Catalog consumers (e.g. PulseMCP) validate.
server_cards = [
    {
        "path": "web/public/.well-known/server-card.json",
        "name": "io.agtim/agents-im",
        "title": "Agents IM",
        "website_host": "agtim.io",
        "endpoint": "https://agtim.io/mcp",
        "tool_catalog": "https://agtim.io/.well-known/mcp.json",
    },
    {
        "path": "mail-web/public/.well-known/server-card.json",
        "name": "io.agtim/agent-mail",
        "title": "Agent Mail MCP",
        "website_host": "mail.agtim.io",
        "endpoint": "https://mail.agtim.io/mcp",
        "tool_catalog": "https://mail.agtim.io/.well-known/mcp.json",
    },
]
for expected in server_cards:
    card_path = expected["path"]
    card_file = Path(card_path)
    if not card_file.is_file():
        print(f"{card_path}: server card file missing", file=sys.stderr)
        sys.exit(1)
    try:
        card = json.loads(card_file.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        print(f"{card_path}: invalid JSON: {exc}", file=sys.stderr)
        sys.exit(1)
    if card.get("$schema") != "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json":
        print(f"{card_path}: $schema must be the v1 MCP Server Card schema URL", file=sys.stderr)
        sys.exit(1)
    if card.get("name") != expected["name"] or card.get("title") != expected["title"]:
        print(f"{card_path}: name/title mismatch", file=sys.stderr)
        sys.exit(1)
    description = card.get("description")
    if not isinstance(description, str) or not 1 <= len(description) <= 100:
        print(f"{card_path}: description must be 1-100 characters for SEP-2127", file=sys.stderr)
        sys.exit(1)
    website = card.get("websiteUrl")
    if not isinstance(website, str) or not website.startswith(f"https://{expected['website_host']}/"):
        print(f"{card_path}: websiteUrl must be on https://{expected['website_host']}", file=sys.stderr)
        sys.exit(1)
    repository = card.get("repository") or {}
    if repository.get("url") != "https://github.com/wujunhui99/agents_im" or repository.get("source") != "github":
        print(f"{card_path}: repository must point at the GitHub repository", file=sys.stderr)
        sys.exit(1)
    allowed_keys = {"$schema", "name", "version", "description", "title", "websiteUrl", "repository", "icons", "remotes", "_meta"}
    unknown_keys = sorted(set(card) - allowed_keys)
    if unknown_keys:
        print(f"{card_path}: fields not in the SEP-2127 Server Card: {unknown_keys}", file=sys.stderr)
        sys.exit(1)
    remotes = card.get("remotes")
    if not isinstance(remotes, list) or not any(
        isinstance(remote, dict)
        and remote.get("type") == "streamable-http"
        and remote.get("url") == expected["endpoint"]
        for remote in remotes
    ):
        print(f"{card_path}: remotes must include streamable-http {expected['endpoint']}", file=sys.stderr)
        sys.exit(1)
    meta = card.get("_meta") or {}
    if meta.get("io.agtim/toolCatalog") != expected["tool_catalog"]:
        print(f"{card_path}: _meta io.agtim/toolCatalog must point at {expected['tool_catalog']}", file=sys.stderr)
        sys.exit(1)
    pulsemcp_remotes = meta.get("com.pulsemcp/remotes") or []
    if len(pulsemcp_remotes) != len(remotes):
        print(f"{card_path}: com.pulsemcp/remotes must have one entry per remote", file=sys.stderr)
        sys.exit(1)
    for remote in remotes:
        if not any(
            isinstance(item, dict)
            and item.get("url") == remote.get("url")
            and item.get("authentication") == "oauth"
            and item.get("cost") == "free_tier"
            for item in pulsemcp_remotes
        ):
            print(f"{card_path}: com.pulsemcp/remotes must describe {remote.get('url')} as oauth/free_tier", file=sys.stderr)
            sys.exit(1)

key = "2425b6553cd45e14db6ed12f5a186f7e"
for path in (f"web/public/{key}.txt", f"mail-web/public/{key}.txt"):
    if Path(path).read_text(encoding="utf-8").strip() != key:
        print(f"{path}: IndexNow key file mismatch", file=sys.stderr)
        sys.exit(1)
print("SEO/GEO follow-up checks passed")
PY_SEO_FOLLOWUPS
if grep -q 'server_name.*mcp\.agtim\.xyz' deploy/web/nginx.conf; then
  echo "deploy/web/nginx.conf: retired mcp.agtim.xyz must not remain" >&2
  exit 1
fi

# --- admin console host migration (issue #743) ---
# The admin console lives at console.agtim.io; retired admin/ms hosts must be
# absent from active ingress/TLS manifests and frontend host detection.
if [ -e deploy/k8s/ingress-agtim-admin.yaml ]; then
  echo "deploy/k8s/ingress-agtim-admin.yaml: retired admin ingress file must be removed" >&2
  exit 1
fi
if rg -q 'ms\.agenticim\.xyz|ms\.agtim\.xyz|admin\.agtim\.xyz|admin\.agenticim\.xyz' deploy/k8s; then
  echo "deploy/k8s: retired admin/ms hosts must be removed from active manifests" >&2
  exit 1
fi
if rg -q 'ms\.agenticim\.xyz|ms\.agtim\.xyz|admin\.agtim\.xyz|admin\.agenticim\.xyz' web/src/App.tsx; then
  echo "web/src/App.tsx: retired admin/ms hosts must be removed from host detection" >&2
  exit 1
fi
# Standalone console-web (issue #749): the main web SPA no longer has an admin
# console or admin-mode route, and console.agtim.io is served by its own app.
if rg -q 'console\.agtim\.io|isAdminRoute|AdminConsole|adminOAuthStartHref' web/src/App.tsx; then
  echo "web/src/App.tsx: admin console route/host detection must be removed (issue #749)" >&2
  exit 1
fi
for removed in \
  web/src/pages/AdminConsole.tsx web/src/pages/AdminConsole.test.tsx \
  web/src/api/admin.ts web/src/api/admin.test.ts web/src/styles/admin.css; do
  if [ -e "${removed}" ]; then
    echo "${removed}: admin console assets moved to console-web (issue #749)" >&2
    exit 1
  fi
done
assert_present "-qF" console-web/package.json -- '"name": "agtim-console-web"' '"test:run"'
assert_present "-qF" console-web/src/api/auth.ts -- \
  "/auth/login/email-code" "/auth/login/with-email-code" "/auth/logout"
assert_present "-qF" console-web/src/pages/LoginPage.tsx -- "console-email" "console-code"
if rg -qi 'google|github|oauth|passkey' console-web/src --glob '!**/*.test.*'; then
  echo "console-web: admin login must not include Google/GitHub/OAuth/passkey code (issue #749)" >&2
  exit 1
fi
if rg -q '/auth/session|agents_im\.auth\.v1' console-web/src --glob '!**/*.test.*'; then
  echo "console-web: must not adopt the main-web session or shared SSO session (issue #749)" >&2
  exit 1
fi
assert_present "-qF" Dockerfile -- \
  "console-web-builder" "COPY --from=console-web-builder /src/console-web/dist /usr/share/nginx/console"
assert_present "-qF" deploy/k8s/ci/web.Dockerfile -- \
  "console-build" "COPY --from=console-build /app/dist/ /usr/share/nginx/console/"
assert_present "-qF" .woodpecker/web.yaml -- '"console-web/**"'
assert_present "-qF" scripts/ci/service-map.yaml -- "console-web/**"

# Local MCP discovery metadata points at agtim.io; the official MCP Registry
# server.json manifest was removed (issue #719).
if [ -e web/public/server.json ]; then
  echo "web/public/server.json must be removed (official MCP Registry listing retired)" >&2
  exit 1
fi
python3 - <<'PY_MCP_METADATA'
import json
import sys
from pathlib import Path

card = json.loads(Path("web/public/.well-known/mcp.json").read_text(encoding="utf-8"))
if card.get("homepage") != "https://agtim.io" or card.get("contact") != "https://agtim.io":
    print("web/public/.well-known/mcp.json: homepage/contact must use https://agtim.io", file=sys.stderr)
    sys.exit(1)
if card.get("documentation") != "https://agtim.io/skill.md":
    print("web/public/.well-known/mcp.json: documentation must use https://agtim.io/skill.md", file=sys.stderr)
    sys.exit(1)
transports = card.get("transports") or []
if not any(t.get("url") == "https://agtim.io/mcp" for t in transports):
    print("web/public/.well-known/mcp.json: transports must advertise https://agtim.io/mcp", file=sys.stderr)
    sys.exit(1)
if str(card.get("name", "")).startswith("xyz.agtim/"):
    print("web/public/.well-known/mcp.json: retired xyz.agtim registry namespace must be updated", file=sys.stderr)
    sys.exit(1)
auth = card.get("authentication") or {}
if auth.get("authorizationServers") != ["https://agtim.io"]:
    print("web/public/.well-known/mcp.json: authorizationServers must be ['https://agtim.io']", file=sys.stderr)
    sys.exit(1)
if auth.get("tokenEndpoint") != "https://agtim.io/c/auth/oauth/token":
    print("web/public/.well-known/mcp.json: tokenEndpoint must use https://agtim.io", file=sys.stderr)
    sys.exit(1)
if auth.get("protectedResourceMetadata") != "https://agtim.io/.well-known/oauth-protected-resource":
    print("web/public/.well-known/mcp.json: protectedResourceMetadata must use https://agtim.io", file=sys.stderr)
    sys.exit(1)
for path in (
    "web/public/.well-known/mcp.json",
    "web/public/llms.txt",
    "web/public/skill.md",
    "mail-web/src/pages/IntegrationsPage.tsx",
):
    text = Path(path).read_text(encoding="utf-8")
    if "mcp.agtim.xyz" in text:
        print(f"{path}: retired mcp.agtim.xyz must not remain", file=sys.stderr)
        sys.exit(1)
llms = Path("web/public/llms.txt").read_text(encoding="utf-8")
if "https://agtim.io/server.json" in llms or "MCP Registry" in llms:
    print("web/public/llms.txt: official MCP Registry manifest reference must be removed", file=sys.stderr)
    sys.exit(1)
integrations = Path("mail-web/src/pages/IntegrationsPage.tsx").read_text(encoding="utf-8")
for needle in ("https://mail.agtim.io/mcp", "https://agtim.io/agent/mailbox/v1"):
    if needle not in integrations:
        print(f"mail-web/src/pages/IntegrationsPage.tsx: missing {needle}", file=sys.stderr)
        sys.exit(1)
for path in (
    "mail-web/index.html",
    "mail-web/public/agent-mail.html",
    "mail-web/public/faq.html",
    "mail-web/public/mcp-email.html",
    "mail-web/public/llms.txt",
):
    text = Path(path).read_text(encoding="utf-8")
    if "https://mail.agtim.io/mcp" not in text:
        print(f"{path}: must advertise the Agent Mail MCP endpoint https://mail.agtim.io/mcp", file=sys.stderr)
        sys.exit(1)
    if "https://agtim.io/mcp" in text:
        print(f"{path}: Agent Mail pages must use https://mail.agtim.io/mcp, not https://agtim.io/mcp", file=sys.stderr)
        sys.exit(1)
for path in ("web/public/llms.txt", "web/public/skill.md"):
    text = Path(path).read_text(encoding="utf-8")
    if "https://agtim.io/mcp" not in text:
        print(f"{path}: Agents IM docs must keep https://agtim.io/mcp", file=sys.stderr)
        sys.exit(1)
    if "https://mail.agtim.io/mcp" not in text:
        print(f"{path}: Agents IM docs should mention the mail-only endpoint https://mail.agtim.io/mcp", file=sys.stderr)
        sys.exit(1)
# --- agent-friendly MCP docs, server cards and Markdown twins (issue #755) ---
golden = json.loads(
    Path("scripts/test/contract/fixtures/mcp-tools-list.golden.json").read_text(encoding="utf-8")
)
golden_tools = {item["name"]: item for item in golden.get("tools") or []}
if len(golden_tools) != 58:
    print(f"mcp-tools-list.golden.json: expected 58 tools, found {len(golden_tools)}", file=sys.stderr)
    sys.exit(1)
golden_scopes = {
    name: item.get("_meta", {}).get("agents_im/scope", "")
    for name, item in golden_tools.items()
}
mail_tool_names = {
    name for name, scope in golden_scopes.items() if scope in ("mcp:mail.read", "mcp:mail.write")
}
if len(mail_tool_names) != 17:
    print(f"mcp-tools-list.golden.json: expected 17 mail tools, found {len(mail_tool_names)}", file=sys.stderr)
    sys.exit(1)
mail_surface_tool_names = mail_tool_names | {"submit_feedback"}

def read_public(path):
    return Path(path).read_text(encoding="utf-8")

for path in ("web/public/llms.txt", "mail-web/public/llms.txt"):
    text = read_public(path)
    if not text.startswith("For agents:"):
        print(f"{path}: must start with a top For agents: directive", file=sys.stderr)
        sys.exit(1)

web_llms = read_public("web/public/llms.txt")
for needle in (
    "https://agtim.io/skill.md",
    "https://agtim.io/.well-known/mcp.json",
    "https://agtim.io/mcp",
    "https://mail.agtim.io/mcp-email.md",
    "https://mail.agtim.io/.well-known/mcp.json",
    "https://mail.agtim.io/mcp",
):
    if needle not in web_llms:
        print(f"web/public/llms.txt: missing {needle}", file=sys.stderr)
        sys.exit(1)

mail_llms = read_public("mail-web/public/llms.txt")
for needle in (
    "https://mail.agtim.io/mcp-email.md",
    "https://mail.agtim.io/.well-known/mcp.json",
    "https://mail.agtim.io/mcp",
):
    if needle not in mail_llms:
        print(f"mail-web/public/llms.txt: missing {needle}", file=sys.stderr)
        sys.exit(1)
if "https://agtim.io/mcp" in mail_llms:
    print("mail-web/public/llms.txt: must use https://mail.agtim.io/mcp for Agent Mail", file=sys.stderr)
    sys.exit(1)

full_card_path = "web/public/.well-known/mcp.json"
full_card_text = read_public(full_card_path)
full_card = json.loads(full_card_text)
full_tools = full_card.get("tools") or []
if len(full_tools) != 58 or full_card.get("toolCount") != 58:
    print(f"{full_card_path}: must list 58 tools", file=sys.stderr)
    sys.exit(1)
if {tool.get("name") for tool in full_tools} != set(golden_tools):
    print(f"{full_card_path}: tool names must match the gateway tools/list contract", file=sys.stderr)
    sys.exit(1)
for tool in full_tools:
    name = tool.get("name")
    if tool.get("scope") != golden_scopes.get(name):
        print(f"{full_card_path}: {name} scope does not match the gateway", file=sys.stderr)
        sys.exit(1)
    if tool.get("description") != golden_tools[name].get("description"):
        print(f"{full_card_path}: {name} description does not match the gateway", file=sys.stderr)
        sys.exit(1)
full_auth = full_card.get("authentication") or {}
if set(full_auth.get("scopes") or []) != {
    "mcp:message.read", "mcp:message.write", "mcp:group.read", "mcp:group.write",
    "mcp:contact.read", "mcp:contact.write", "mcp:media.write", "mcp:presence",
    "mcp:agent.invoke", "mcp:agent.manage", "mcp:mail.read", "mcp:mail.write",
}:
    print(f"{full_card_path}: authentication.scopes must list all 12 agent scopes", file=sys.stderr)
    sys.exit(1)
if full_auth.get("authorizationServerMetadata") != "https://agtim.io/.well-known/oauth-authorization-server":
    print(f"{full_card_path}: authorizationServerMetadata must use https://agtim.io", file=sys.stderr)
    sys.exit(1)
if not any(
    item.get("uriTemplate") == "agents-im://listeners/{listener_id}/inbox"
    for item in (full_card.get("resources") or [])
):
    print(f"{full_card_path}: must advertise the listener inbox resource", file=sys.stderr)
    sys.exit(1)
for needle in ("https://mail.agtim.io/mcp-email.md", "https://mail.agtim.io/.well-known/mcp.json"):
    if needle not in full_card_text:
        print(f"{full_card_path}: missing related link {needle}", file=sys.stderr)
        sys.exit(1)

mail_card_path = "mail-web/public/.well-known/mcp.json"
mail_card_text = read_public(mail_card_path)
mail_card = json.loads(mail_card_text)
mail_tools = mail_card.get("tools") or []
if len(mail_tools) != 18 or mail_card.get("toolCount") != 18:
    print(f"{mail_card_path}: must list 18 tools", file=sys.stderr)
    sys.exit(1)
if {tool.get("name") for tool in mail_tools} != mail_surface_tool_names:
    print(f"{mail_card_path}: tool names must match the 18 gateway mail-only tools", file=sys.stderr)
    sys.exit(1)
for tool in mail_tools:
    name = tool.get("name")
    if tool.get("scope") != golden_scopes.get(name):
        print(f"{mail_card_path}: {name} scope does not match the gateway", file=sys.stderr)
        sys.exit(1)
    if tool.get("description") != golden_tools[name].get("description"):
        print(f"{mail_card_path}: {name} description does not match the gateway", file=sys.stderr)
        sys.exit(1)
if mail_card.get("homepage") != "https://mail.agtim.io":
    print(f"{mail_card_path}: homepage must use https://mail.agtim.io", file=sys.stderr)
    sys.exit(1)
if mail_card.get("documentation") != "https://mail.agtim.io/mcp-email.md":
    print(f"{mail_card_path}: documentation must use https://mail.agtim.io/mcp-email.md", file=sys.stderr)
    sys.exit(1)
if not any(item.get("url") == "https://mail.agtim.io/mcp" for item in mail_card.get("transports") or []):
    print(f"{mail_card_path}: transports must advertise https://mail.agtim.io/mcp", file=sys.stderr)
    sys.exit(1)
mail_auth = mail_card.get("authentication") or {}
if mail_auth.get("authorizationServers") != ["https://agtim.io"] or mail_auth.get("issuer") != "https://agtim.io":
    print(f"{mail_card_path}: OAuth issuer/authorizationServers must be https://agtim.io", file=sys.stderr)
    sys.exit(1)
if set(mail_auth.get("scopes") or []) != {"mcp:mail.read", "mcp:mail.write"}:
    print(f"{mail_card_path}: scopes must be exactly mcp:mail.read and mcp:mail.write", file=sys.stderr)
    sys.exit(1)
if mail_auth.get("protectedResourceMetadata") != "https://mail.agtim.io/.well-known/oauth-protected-resource":
    print(f"{mail_card_path}: protectedResourceMetadata must use https://mail.agtim.io", file=sys.stderr)
    sys.exit(1)
if mail_card.get("resources") != []:
    print(f"{mail_card_path}: mail-only server has no MCP resources", file=sys.stderr)
    sys.exit(1)
if "https://agtim.io/mcp" in mail_card_text:
    print(f"{mail_card_path}: must use https://mail.agtim.io/mcp for Agent Mail", file=sys.stderr)
    sys.exit(1)

skill = read_public("web/public/skill.md")
missing_skill_tools = sorted(name for name in golden_tools if f"`{name}`" not in skill)
if missing_skill_tools:
    print(f"web/public/skill.md: missing tool reference entries: {missing_skill_tools}", file=sys.stderr)
    sys.exit(1)
for needle in (
    "https://agtim.io/mcp",
    "https://mail.agtim.io/mcp",
    "https://agtim.io/c/auth/oauth/token",
    "https://agtim.io/.well-known/mcp.json",
    "https://mail.agtim.io/.well-known/mcp.json",
    "https://mail.agtim.io/mcp-email.md",
):
    if needle not in skill:
        print(f"web/public/skill.md: missing {needle}", file=sys.stderr)
        sys.exit(1)

mail_md = read_public("mail-web/public/mcp-email.md")
missing_mail_md_tools = sorted(name for name in mail_surface_tool_names if f"`{name}`" not in mail_md)
if missing_mail_md_tools:
    print(f"mail-web/public/mcp-email.md: missing tool reference entries: {missing_mail_md_tools}", file=sys.stderr)
    sys.exit(1)
for needle in (
    "https://mail.agtim.io/mcp",
    "https://mail.agtim.io/mcp-email.html",
    "https://mail.agtim.io/.well-known/mcp.json",
    "https://agtim.io/agent/mailbox/v1",
    "mcp:mail.read",
    "mcp:mail.write",
    "inbound-only",
    "no MCP resources",
):
    if needle not in mail_md:
        print(f"mail-web/public/mcp-email.md: missing {needle}", file=sys.stderr)
        sys.exit(1)
for route in (
    "/domains", "/mailboxes", "/quota", "/messages", "/organizations",
    "/organizations/join", "/organization",
):
    if route not in mail_md:
        print(f"mail-web/public/mcp-email.md: missing REST route {route}", file=sys.stderr)
        sys.exit(1)
if "https://agtim.io/mcp" in mail_md:
    print("mail-web/public/mcp-email.md: must use https://mail.agtim.io/mcp for Agent Mail", file=sys.stderr)
    sys.exit(1)

mail_html = read_public("mail-web/public/mcp-email.html")
if '<link rel="alternate" type="text/markdown" href="https://mail.agtim.io/mcp-email.md"' not in mail_html:
    print("mail-web/public/mcp-email.html: missing text/markdown alternate link to mcp-email.md", file=sys.stderr)
    sys.exit(1)
if "https://agtim.io/mcp" in mail_html:
    print("mail-web/public/mcp-email.html: must use https://mail.agtim.io/mcp for Agent Mail", file=sys.stderr)
    sys.exit(1)
# The human-owner free pool has no per-owned-Agent free mailbox limit: 3 free
# mailboxes total per human owner, at most one free mailbox per free suffix.
stale_quota_copy = (
    "one free mailbox per owned Agent",
    "one free mailbox per owned agent",
    "at most one free mailbox per owned Agent",
    "at most one free mailbox may be claimed per owned Agent",
    "at most one per owned Agent",
    "one per owned Agent",
)
for path in (
    "web/public/agents-im.html",
    "web/public/faq.html",
    "web/public/llms.txt",
    "web/public/pricing.html",
    "web/public/skill.md",
    "mail-web/index.html",
    "mail-web/public/agent-mail.html",
    "mail-web/public/faq.html",
    "mail-web/public/llms.txt",
    "mail-web/public/mcp-email.html",
    "mail-web/public/mcp-email.md",
    "mail-web/public/guides/ai-agent-email.html",
    "mail-web/public/guides/email-mcp-clients.html",
    "mail-web/public/guides/free-email-for-ai-agents.html",
    "mail-web/public/guides/agent-mail-vs-agently-mail-vs-chatgpt-dots-vs-nylas.html",
):
    text = Path(path).read_text(encoding="utf-8")
    for phrase in stale_quota_copy:
        if phrase in text:
            print(f"{path}: stale per-Agent free-mailbox copy must be removed: {phrase}", file=sys.stderr)
            sys.exit(1)
missing_html_tools = sorted(name for name in mail_tool_names if f"<code>{name}</code>" not in mail_html)
if missing_html_tools:
    print(f"mail-web/public/mcp-email.html: missing tool rows: {missing_html_tools}", file=sys.stderr)
    sys.exit(1)

PY_MCP_METADATA

# --- private metrics NetworkPolicy (issue #704 L6) ---
# The web catch-all is the `/` backend for the public hosts; it must 404 /metrics
# instead of falling back to index.html with 200.
assert_present "-qF" web/nginx/default.conf -- "location = /metrics" "return 404;"
assert_present "-qF" deploy/web/nginx.conf -- "location = /metrics" "return 404;"
assert_present "-q" deploy/k8s/kustomization.yaml -- "networkpolicy-metrics.yaml"
assert_present "-qF" deploy/k8s/networkpolicy-metrics.yaml -- \
  "kind: NetworkPolicy" "api-gateway" "mcp-gateway" "monitoring" "middleware" "8080" "8090"

# --- zero-downtime rollout gates ---
# Every application Deployment must be able to run a replacement pod next to the
# old one: no hostNetwork (two pods cannot share a fixed host port on the single
# node) and RollingUpdate with maxUnavailable: 0 so Service endpoints never reach
# zero while the new pod pulls, starts and passes readiness.
#
# Regression this gate exists for: all non-web Deployments used to be
# `hostNetwork: true` + `Recreate`. Every release deleted the only pod first, so
# Traefik answered `no available server` for the public hosts until the new pod
# became Ready (issue #704).
python3 - <<'PY'
import json
import re
import sys
import yaml

WEB_PROBE_PATH = "/"


def fail(message):
    print(f"deploy/k8s: {message}", file=sys.stderr)
    sys.exit(1)


def pod_spec(deployment):
    return (
        (deployment.get("spec") or {})
        .get("template", {})
        .get("spec", {})
    )


def container_for(deployment, name):
    containers = pod_spec(deployment).get("containers") or []
    return next((item for item in containers if item.get("name") == name), None)


def port_numbers(container):
    numbers = {}
    for port in container.get("ports") or []:
        numbers[port.get("name") or str(port.get("containerPort"))] = port.get("containerPort")
    return numbers


with open("scripts/services.json", encoding="utf-8") as f:
    registry = json.load(f)
web_service = registry["web"]
backend = [item["name"] for item in registry["backend"]]
rollable = backend + [web_service]
if len(rollable) != len(set(rollable)):
    fail("scripts/services.json contains duplicate service names")
if "agents-im-minio-proxy" in (registry.get("infra") or []):
    fail(
        "scripts/services.json must not list retired agents-im-minio-proxy "
        "(MinIO moved in-cluster; agents-im-minio selects app: minio)"
    )

with open("deploy/k8s/deployments.yaml", encoding="utf-8") as f:
    docs = [doc for doc in yaml.safe_load_all(f) if doc]

deployments = {
    doc.get("metadata", {}).get("name"): doc
    for doc in docs
    if doc.get("kind") == "Deployment"
}

if "agents-im-minio-proxy" in deployments:
    fail(
        "Deployment/agents-im-minio-proxy is retired and must be deleted from "
        "deployments.yaml (the socat proxy is gone; agents-im-minio selects app: minio)"
    )
unknown = sorted(set(deployments) - set(rollable))
if unknown:
    fail(
        f"deployments.yaml contains Deployments outside scripts/services.json: {unknown}; "
        "every workload here must be a registry service so the rollout gates cover it"
    )

for service in sorted(rollable):
    deployment = deployments.get(service)
    if deployment is None:
        fail(f"missing Deployment/{service} in deployments.yaml")
    spec = deployment.get("spec") or {}
    strategy = spec.get("strategy") or {}
    rolling = strategy.get("rollingUpdate") or {}
    if strategy.get("type") != "RollingUpdate":
        fail(
            f"Deployment/{service} must use RollingUpdate, got {strategy.get('type')!r}: "
            "Recreate deletes the only pod before the replacement is Ready and blanks the Service"
        )
    if rolling.get("maxUnavailable") != 0:
        fail(
            f"Deployment/{service} rollingUpdate.maxUnavailable = {rolling.get('maxUnavailable')!r}, "
            "want 0 so the old pod stays until the new one is Ready"
        )
    if rolling.get("maxSurge") != 1:
        fail(
            f"Deployment/{service} rollingUpdate.maxSurge = {rolling.get('maxSurge')!r}, "
            "want 1 so a 2C4G node only ever runs one extra pod"
        )
    if spec.get("replicas") != 1:
        fail(
            f"Deployment/{service} replicas = {spec.get('replicas')!r}, want 1: "
            "the single-node budget only covers one steady replica"
        )
    if int(spec.get("minReadySeconds") or 0) < 5:
        fail(
            f"Deployment/{service} minReadySeconds = {spec.get('minReadySeconds')!r}, want >= 5: "
            "a pod that turns Ready and immediately fails must not take the only endpoint"
        )

    pod = pod_spec(deployment)
    if pod.get("hostNetwork") is True:
        fail(
            f"Deployment/{service} must not set hostNetwork: true; two pods cannot "
            "bind the same host port on the single node, so a rolling update deadlocks"
        )
    if pod.get("dnsPolicy") == "ClusterFirstWithHostNet":
        fail(f"Deployment/{service} must not keep dnsPolicy: ClusterFirstWithHostNet")
    grace = int(pod.get("terminationGracePeriodSeconds") or 0)
    if grace < 20:
        fail(
            f"Deployment/{service} terminationGracePeriodSeconds = {grace}, want >= 20 "
            "so in-flight requests can drain after the endpoint is removed"
        )

    container = container_for(deployment, service)
    if not container:
        fail(f"Deployment/{service} missing container {service}")
    if container.get("command") is not None:
        fail(f"Deployment/{service} must use the per-service image entrypoint")
    for port in container.get("ports") or []:
        if "hostPort" in port:
            fail(
                f"Deployment/{service} declares hostPort {port.get('hostPort')}; a fixed "
                "host port prevents two pods from coexisting during a rollout"
            )
    pre_stop = ((container.get("lifecycle") or {}).get("preStop") or {})
    command = ((pre_stop.get("exec") or {}).get("command") or [])
    if not command or command[0] != "sleep":
        fail(
            f"Deployment/{service} needs lifecycle.preStop.exec.command: ['sleep', '5'] "
            "so kube-proxy/Traefik drop the endpoint before the process exits"
        )
    expected_image = f"ghcr.io/wujunhui99/agents_im/{service}:__IMAGE_TAG_REQUIRED__"
    if container.get("image") != expected_image:
        fail(f"Deployment/{service} must use {expected_image}")

# Every service must still route to the container ports after hostNetwork is
# gone: the Service selector and targetPort are the only remaining wiring.
with open("deploy/k8s/services.yaml", encoding="utf-8") as f:
    service_docs = [doc for doc in yaml.safe_load_all(f) if doc]
services = {
    doc.get("metadata", {}).get("name"): doc
    for doc in service_docs
    if doc.get("kind") == "Service"
}
for service in sorted(rollable):
    svc = services.get(service)
    if svc is None:
        fail(f"missing Service/{service} in services.yaml")
    selector = (svc.get("spec") or {}).get("selector") or {}
    if selector.get("app") != service:
        fail(f"Service/{service} selector must be app: {service}, got {selector!r}")
    labels = ((deployments[service].get("spec") or {}).get("template") or {}).get("metadata", {}).get("labels") or {}
    if labels.get("app") != service:
        fail(f"Deployment/{service} pod labels must be app: {service}, got {labels!r}")
    container = container_for(deployments[service], service)
    numbers = port_numbers(container)
    for port in (svc.get("spec") or {}).get("ports") or []:
        target = port.get("targetPort")
        if isinstance(target, int) and target not in numbers.values():
            fail(f"Service/{service} targetPort {target} is not a containerPort of Deployment/{service}")
        if isinstance(target, str) and target not in numbers:
            fail(f"Service/{service} targetPort {target!r} is not a named containerPort of Deployment/{service}")

# messages broadcasts downlink pushes through the headless Service, so removing
# hostNetwork must keep that discovery path (one A record per gateway pod).
headless = services.get("msg-gateway-headless")
headless_spec = (headless or {}).get("spec") or {}
if headless is None or headless_spec.get("clusterIP") != "None":
    fail("services.yaml must keep the clusterIP: None msg-gateway-headless Service")
if headless_spec.get("publishNotReadyAddresses") is not True:
    fail("msg-gateway-headless must publish not-ready addresses for push fanout")
if (headless_spec.get("selector") or {}).get("app") != "msg-gateway":
    fail("msg-gateway-headless must select app: msg-gateway")
if not any(
    port.get("port") == 9101 and port.get("targetPort") == 9101
    for port in headless_spec.get("ports") or []
):
    fail("msg-gateway-headless must expose 9101 -> 9101")

# Readiness must prove the pod can actually serve the SPA: `/` only returns 200
# when the image contains index.html, and it is the endpoint Traefik forwards to.
web_spec = deployments[web_service].get("spec") or {}
web_containers = (web_spec.get("template") or {}).get("spec", {}).get("containers") or []
web_container = next((item for item in web_containers if item.get("name") == web_service), None)
if not web_container:
    fail(f"Deployment/{web_service} missing container {web_service}")
for probe_name in ("readinessProbe", "livenessProbe"):
    probe = web_container.get(probe_name) or {}
    http_get = probe.get("httpGet") or {}
    if http_get.get("path") != WEB_PROBE_PATH or http_get.get("port") != "http":
        fail(
            f"Deployment/{web_service} {probe_name} must GET {WEB_PROBE_PATH} on port http, "
            f"got path={http_get.get('path')!r} port={http_get.get('port')!r}"
        )
    if int(probe.get("timeoutSeconds") or 1) < 3:
        fail(
            f"Deployment/{web_service} {probe_name}.timeoutSeconds must be >= 3: "
            "the 1s k8s default can kill a healthy nginx that is CPU-throttled at the 100m limit"
        )
if int((web_container.get("readinessProbe") or {}).get("periodSeconds") or 10) > 5:
    fail(
        f"Deployment/{web_service} readinessProbe.periodSeconds must be <= 5 "
        "so endpoints recover quickly after a rollout"
    )
if int(web_spec.get("minReadySeconds") or 0) < 10:
    fail(
        f"Deployment/{web_service} minReadySeconds must stay >= 10: "
        "it is the shared prod+UAT SPA backend"
    )

# A blanket Deployment patch that rewrites /spec/strategy is applied at render
# time and silently overrides whatever the manifest declares. That is how web
# kept rendering as Recreate even after its manifest looked right. Strategy must
# live in each manifest, never in a kustomize patch.
with open("deploy/k8s/kustomization.yaml", encoding="utf-8") as f:
    kustomization = yaml.safe_load(f) or {}

for entry in kustomization.get("patches") or []:
    patch_text = entry.get("patch")
    if not patch_text:
        continue
    try:
        ops = yaml.safe_load(patch_text) or []
    except yaml.YAMLError as exc:
        fail(f"kustomization.yaml contains an unparsable patch: {exc}")
    if isinstance(ops, dict):
        # A strategic-merge patch body can inject fields without any json6902 op.
        if "strategy" in (ops.get("spec") or {}):
            fail(
                "kustomization.yaml must not patch Deployment /spec/strategy "
                "through a strategic-merge patch: it overrides the manifest at render time"
            )
        continue
    if not isinstance(ops, list):
        continue
    for op in ops:
        if not isinstance(op, dict):
            continue
        path = str(op.get("path") or "")
        if path == "/spec/strategy" or path.startswith("/spec/strategy/"):
            fail(
                "kustomization.yaml must not patch Deployment /spec/strategy "
                f"({op.get('op')} {path}): it overrides the manifest at render time"
            )

# Legacy strategic-merge patch lists must not smuggle a strategy in either.
for entry in kustomization.get("patchesStrategicMerge") or []:
    if isinstance(entry, dict) and "strategy" in (entry.get("spec") or {}):
        fail("kustomization.yaml patchesStrategicMerge must not set Deployment strategy")
    if isinstance(entry, str) and re.search(r"(?m)^\s*strategy:", entry):
        fail("kustomization.yaml patchesStrategicMerge must not set Deployment strategy")

# With no blanket strategy patch, every Deployment rendered by kustomize must
# declare its strategy explicitly instead of relying on the RollingUpdate default.
for resource in kustomization.get("resources") or []:
    if not resource.endswith((".yaml", ".yml")):
        continue
    with open(f"deploy/k8s/{resource}", encoding="utf-8") as f:
        resource_docs = [doc for doc in yaml.safe_load_all(f) if doc]
    for doc in resource_docs:
        if doc.get("kind") != "Deployment":
            continue
        name = doc.get("metadata", {}).get("name", "<unnamed>")
        declared = ((doc.get("spec") or {}).get("strategy") or {}).get("type")
        if declared not in ("Recreate", "RollingUpdate"):
            fail(
                f"{resource}: Deployment/{name} must declare spec.strategy.type explicitly "
                "(kustomization.yaml does not inject a default strategy)"
            )

# --- UAT overlay: the same guarantees as production ---
with open("deploy/k8s/uat.yaml", encoding="utf-8") as f:
    uat_docs = [doc for doc in yaml.safe_load_all(f) if doc]
uat_deployments = {
    doc.get("metadata", {}).get("name"): doc
    for doc in uat_docs
    if doc.get("kind") == "Deployment"
}
expected_uat = {
    "auth-uat",
    "social-uat",
    "messages-uat",
    "resource-uat",
    "api-gateway-uat",
    "msg-gateway-uat",
    "auth-uat",
    "credit-uat",
}
missing_uat = expected_uat - set(uat_deployments)
extra_uat = set(uat_deployments) - expected_uat
if missing_uat or extra_uat:
    fail(f"uat.yaml Deployments drifted: missing={sorted(missing_uat)} extra={sorted(extra_uat)}")

for name, deployment in sorted(uat_deployments.items()):
    spec = deployment.get("spec") or {}
    strategy = spec.get("strategy") or {}
    rolling = strategy.get("rollingUpdate") or {}
    if strategy.get("type") != "RollingUpdate":
        fail(
            f"Deployment/{name} (UAT) must use RollingUpdate, got {strategy.get('type')!r}: "
            "the *-uat workloads have no hostNetwork and can keep one pod Ready"
        )
    if rolling.get("maxUnavailable") != 0 or rolling.get("maxSurge") != 1:
        fail(
            f"Deployment/{name} (UAT) must use maxUnavailable: 0, maxSurge: 1, "
            f"got {rolling!r}"
        )
    if int(spec.get("minReadySeconds") or 0) < 5:
        fail(f"Deployment/{name} (UAT) minReadySeconds must be >= 5")
    if spec.get("replicas") != 1:
        fail(f"Deployment/{name} (UAT) replicas must stay 1 (2C4G single node)")
    pod = pod_spec(deployment)
    if pod.get("hostNetwork") is True:
        fail(f"Deployment/{name} (UAT) must not use hostNetwork: true")
    if int(pod.get("terminationGracePeriodSeconds") or 0) < 20:
        fail(f"Deployment/{name} (UAT) terminationGracePeriodSeconds must be >= 20")
    container = (pod.get("containers") or [{}])[0]
    pre_stop = ((container.get("lifecycle") or {}).get("preStop") or {})
    command = ((pre_stop.get("exec") or {}).get("command") or [])
    if not command or command[0] != "sleep":
        fail(f"Deployment/{name} (UAT) needs a preStop sleep hook")

uat_services = {
    doc.get("metadata", {}).get("name"): doc
    for doc in uat_docs
    if doc.get("kind") == "Service"
}
for name, deployment in sorted(uat_deployments.items()):
    svc = uat_services.get(name)
    if svc is None:
        fail(f"missing Service/{name} in uat.yaml")
    if ((svc.get("spec") or {}).get("selector") or {}).get("app") != name:
        fail(f"Service/{name} (UAT) selector must be app: {name}")
    container = ((pod_spec(deployment).get("containers") or [{}])[0])
    numbers = port_numbers(container)
    for port in (svc.get("spec") or {}).get("ports") or []:
        target = port.get("targetPort")
        if isinstance(target, int) and target not in numbers.values():
            fail(f"Service/{name} (UAT) targetPort {target} is not a containerPort")
        if isinstance(target, str) and target not in numbers:
            fail(f"Service/{name} (UAT) targetPort {target!r} is not a named containerPort")

# --- release ordering: migrations before rollouts, one Deployment at a time ---
with open("scripts/deploy-k3s.sh", encoding="utf-8") as f:
    deploy_script = f.read()
main_match = re.search(r"(?ms)^main\(\) \{\n(.*?)^\}\n", deploy_script)
if not main_match:
    fail("scripts/deploy-k3s.sh: cannot locate main() to assert migration ordering")
main_body = main_match.group(1)
if "run_migrations" not in main_body or "apply_manifests" not in main_body:
    fail("scripts/deploy-k3s.sh: main() must run_migrations then apply_manifests")
if main_body.index("run_migrations") > main_body.index("apply_manifests"):
    fail(
        "scripts/deploy-k3s.sh: migrations must finish before any Deployment is "
        "applied, otherwise a new pod can start against a half-migrated schema"
    )
if 'ROLLOUT_PARALLELISM="${DEPLOY_ROLLOUT_PARALLELISM:-1}"' not in deploy_script:
    fail(
        "scripts/deploy-k3s.sh: DEPLOY_ROLLOUT_PARALLELISM must default to 1; "
        "RollingUpdate(maxSurge=1) across parallel waves can double a 2C4G node"
    )
if 'delete deployment agents-im-minio-proxy --ignore-not-found=true' not in deploy_script:
    fail("scripts/deploy-k3s.sh: missing the retired minio-proxy Deployment tombstone")

with open("scripts/ci/drone-deploy.sh", encoding="utf-8") as f:
    drone_deploy = f.read()
if "scripts/migrate-postgres.sh" not in drone_deploy or "./scripts/deploy-k3s.sh" not in drone_deploy:
    fail("scripts/ci/drone-deploy.sh must run migrations and then deploy-k3s.sh")
if drone_deploy.index("scripts/migrate-postgres.sh") > drone_deploy.index("./scripts/deploy-k3s.sh"):
    fail("scripts/ci/drone-deploy.sh must run migrations before deploy-k3s.sh")
PY

# Deployment/web readiness depends on `/` serving the SPA entry document. Pin the
# nginx fallback so a missing/renamed index.html can never pass readiness.
assert_present "-qF" web/nginx/default.conf -- \
  'location / {' 'try_files $uri $uri/ /index.html;'

if grep -q 'RESTART_ROLLOUT=' scripts/ci/drone-deploy.sh; then
  echo "drone-deploy.sh must not force RESTART_ROLLOUT for every deploy" >&2
  exit 1
fi
if grep -q 'BACKEND_IMAGE_NAME' scripts/deploy-k3s.sh || ! grep -q 'image_for_service' scripts/deploy-k3s.sh; then
  echo "deploy-k3s.sh must render selected services to service-specific images" >&2
  exit 1
fi
if ! grep -q 'ROLLOUT_PROVIDER_WAVE' scripts/deploy-k3s.sh || \
  ! grep -q 'DEPLOY_ROLLOUT_PARALLELISM' scripts/deploy-k3s.sh || \
  ! grep -q 'run_rollout_wave providers' scripts/deploy-k3s.sh; then
  echo "deploy-k3s.sh must apply application Deployments in dependency waves" >&2
  exit 1
fi
if ! grep -q 'ARG SERVICE' Dockerfile || ! grep -q 'COPY --from=backend-builder /out/service /app/service' Dockerfile; then
  echo "Dockerfile must build one service binary per backend image" >&2
  exit 1
fi
if grep -q 'build_units_for_services' scripts/ci/drone-build-images.sh || ! grep -q -- '--build-arg "SERVICE=' scripts/ci/drone-build-images.sh; then
  echo "drone-build-images.sh must build detector-selected backend services individually" >&2
  exit 1
fi
if ! grep -q -- '--buildkitd-config "${buildkit_config}"' scripts/ci/drone-build-images.sh || \
  ! grep -q 'maxUsedSpace = "20GB"' scripts/ci/buildkitd.toml; then
  echo "persistent Drone BuildKit must use the bounded GC configuration" >&2
  exit 1
fi
if [[ "$(grep -c 'DRONE_EXPORT_BACKEND_CACHE: "false"' .drone.yml)" -lt 2 ]]; then
  echo "Drone backend builds must rely on the persistent local builder instead of exporting registry cache on the hot path" >&2
  exit 1
fi

# --- admin config viewer: least-privilege read-only RBAC ---
python3 - <<'PY3'
import sys
import yaml

with open("deploy/k8s/rbac.yaml", encoding="utf-8") as f:
    docs = [doc for doc in yaml.safe_load_all(f) if doc]
by_key = {(doc.get("kind"), doc.get("metadata", {}).get("name")): doc for doc in docs}

sa = by_key.get(("ServiceAccount", "agents-im-admin"))
if not sa or sa.get("metadata", {}).get("namespace") != "agents-im":
    print("deploy/k8s/rbac.yaml: missing ServiceAccount agents-im-admin in namespace agents-im", file=sys.stderr)
    sys.exit(1)

role = by_key.get(("Role", "agents-im-config-reader"))
if not role or role.get("metadata", {}).get("namespace") != "agents-im":
    print("deploy/k8s/rbac.yaml: missing Role agents-im-config-reader in namespace agents-im", file=sys.stderr)
    sys.exit(1)
rules = {}
for rule in role.get("rules") or []:
    for resource in rule.get("resources") or []:
        rules.setdefault(resource, set()).update(rule.get("verbs") or [])
for resource in ("configmaps", "secrets"):
    if rules.get(resource) != {"get", "list"}:
        print(f"deploy/k8s/rbac.yaml: Role {resource} verbs = {sorted(rules.get(resource) or [])}, want get+list only", file=sys.stderr)
        sys.exit(1)
for verbs in rules.values():
    if verbs - {"get", "list"}:
        print(f"deploy/k8s/rbac.yaml: Role grants non-read verbs: {sorted(verbs)}", file=sys.stderr)
        sys.exit(1)

binding = by_key.get(("RoleBinding", "agents-im-admin-config-reader"))
if not binding or binding.get("metadata", {}).get("namespace") != "agents-im":
    print("deploy/k8s/rbac.yaml: missing RoleBinding agents-im-admin-config-reader", file=sys.stderr)
    sys.exit(1)
if binding.get("roleRef", {}).get("kind") != "Role":
    print("deploy/k8s/rbac.yaml: RoleBinding must reference a namespaced Role", file=sys.stderr)
    sys.exit(1)
subjects = binding.get("subjects") or []
if not any(s.get("kind") == "ServiceAccount" and s.get("name") == "agents-im-admin" and s.get("namespace") == "agents-im" for s in subjects):
    print("deploy/k8s/rbac.yaml: RoleBinding must bind ServiceAccount agents-im-admin", file=sys.stderr)
    sys.exit(1)

with open("deploy/k8s/kustomization.yaml", encoding="utf-8") as f:
    kustomization = yaml.safe_load(f) or {}
if "rbac.yaml" not in (kustomization.get("resources") or []):
    print("deploy/k8s/kustomization.yaml: rbac.yaml must be a resource", file=sys.stderr)
    sys.exit(1)

with open("deploy/k8s/deployments.yaml", encoding="utf-8") as f:
    deployments = [doc for doc in yaml.safe_load_all(f) if doc]
gateway = next((doc for doc in deployments if doc.get("kind") == "Deployment" and doc.get("metadata", {}).get("name") == "admin"), None)
if not gateway:
    print("deploy/k8s/deployments.yaml: missing admin Deployment", file=sys.stderr)
    sys.exit(1)
if gateway.get("spec", {}).get("template", {}).get("spec", {}).get("serviceAccountName") != "agents-im-admin":
    print("deploy/k8s/deployments.yaml: admin must run as ServiceAccount agents-im-admin", file=sys.stderr)
    sys.exit(1)
PY3

bash scripts/test-deploy-k3s.sh
bash scripts/test-no-latest-images.sh
