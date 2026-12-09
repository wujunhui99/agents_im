#!/usr/bin/env bash
# Switch the UAT internal-agent runtime from the deterministic mock provider to
# DeepSeek using the same per-provider Secret contract as the Admin UI.
#
# The key is read from the environment (or the first argument) and written only
# to `llm-deepseek-api-key` (data key `api-key`). It is never put in a ConfigMap,
# a Deployment env value, or this repository.
#
# Prefer the Admin UI (Admin → LLM 管理) for normal operation; this script is the
# break-glass equivalent and is safe to re-run.
#
# Usage:
#   DEEPSEEK_API_KEY=sk-... ./scripts/agent/enable-deepseek-uat.sh
#   ./scripts/agent/enable-deepseek-uat.sh sk-...
set -euo pipefail

KEY="${DEEPSEEK_API_KEY:-${1:-}}"
if [[ -z "$KEY" ]]; then
  echo "DEEPSEEK_API_KEY is required (env or first argument)" >&2
  exit 2
fi

KUBECTL="${KUBECTL:-kubectl}"
NS="${AGENT_RUNTIME_NAMESPACE:-agents-im}"
CM="${AGENT_RUNTIME_CONFIGMAP:-agent-runtime-uat}"
SECRET="${AGENT_RUNTIME_SECRET:-llm-deepseek-api-key}"
DEPLOY="${AGENT_RUNTIME_DEPLOYMENT:-agent-runtime-uat}"
CONTAINER="${AGENT_RUNTIME_CONTAINER:-agent-runtime}"

# Secret first: `create ... --dry-run=client -o yaml | apply` is create-or-update.
"$KUBECTL" -n "$NS" create secret generic "$SECRET" \
  --from-literal=api-key="$KEY" \
  --dry-run=client -o yaml | "$KUBECTL" apply -f -

"$KUBECTL" -n "$NS" patch configmap "$CM" --type merge -p \
  '{"data":{"LLM_PROVIDER":"deepseek","LLM_BASE_URL":"https://api.deepseek.com","LLM_MODEL":"deepseek-chat"}}'

# Point the runtime at the per-provider Secret without embedding the key in the
# pod spec; the annotation forces a rolling restart.
PATCH="$(cat <<JSON
{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"$(date -u +%Y-%m-%dT%H:%M:%SZ)"}},"spec":{"containers":[{"name":"${CONTAINER}","env":[{"name":"LLM_API_KEY","valueFrom":{"secretKeyRef":{"name":"${SECRET}","key":"api-key","optional":true}}}]}]}}}}
JSON
)"
"$KUBECTL" -n "$NS" patch deployment "$DEPLOY" --type strategic -p "$PATCH"
"$KUBECTL" -n "$NS" rollout status "deploy/$DEPLOY" --timeout=180s

echo "--- runtime info (provider/model must be deepseek/deepseek-chat) ---"
"$KUBECTL" -n "$NS" exec "deploy/$DEPLOY" -- wget -qO- http://127.0.0.1:8095/info
echo
