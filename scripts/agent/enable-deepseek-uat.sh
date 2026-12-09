#!/usr/bin/env bash
# Switch the UAT internal-agent runtime from the deterministic mock provider to
# DeepSeek.  The API key is read from the environment (or the first argument)
# and written only to the existing UAT Secret; it is never written to disk or
# committed.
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
SECRET="${AGENT_RUNTIME_SECRET:-agents-im-secrets-uat}"
DEPLOY="${AGENT_RUNTIME_DEPLOYMENT:-agent-runtime-uat}"

encoded="$(printf '%s' "$KEY" | base64 | tr -d '\n')"

"$KUBECTL" -n "$NS" patch configmap "$CM" --type merge -p \
  '{"data":{"LLM_PROVIDER":"deepseek","LLM_BASE_URL":"https://api.deepseek.com","LLM_MODEL":"deepseek-chat"}}'
"$KUBECTL" -n "$NS" patch secret "$SECRET" --type merge -p \
  "{\"data\":{\"LLM_API_KEY\":\"$encoded\"}}"
"$KUBECTL" -n "$NS" rollout restart "deploy/$DEPLOY"
"$KUBECTL" -n "$NS" rollout status "deploy/$DEPLOY" --timeout=180s

echo "--- runtime info ---"
"$KUBECTL" -n "$NS" exec "deploy/$DEPLOY" -- wget -qO- http://127.0.0.1:8095/info
echo
