#!/usr/bin/env bash
# Static verification orchestrator (backend / infra gates).
#
# Preflight (required files + shell syntax) then runs the themed gates under
# scripts/verify/. Each gate is also runnable standalone:
#   scripts/verify/verify-security-static.sh    secrets / key material / auth-leak
#   scripts/verify/verify-layout.sh             target-layout / no top-level god-packages
#   scripts/verify/verify-gozero-boundaries.sh  go-zero layering boundaries
#   scripts/verify/verify-ddd-boundaries.sh    DDD layering boundaries (messages)
#   scripts/verify/verify-contract-markers.sh   API/proto/schema/code contract surface
#   scripts/verify/verify-deploy-static.sh      deploy / CI / middleware / k8s config
#   scripts/verify/verify-uat-oauth.sh          UAT social-login ingress / OAuth-only URLs
#   scripts/verify/verify-frontend-static.sh    web/ frontend gates (NOT run here;
#       runs in the frontend-verification CI step — this orchestrator is backend-only)
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/verify/lib.sh"
cd "$(git rev-parse --show-toplevel)"

required_files=(
  # Structural anchors whose silent DELETION no other gate catches.
  # Inclusion criterion — a deleted file here surfaces only at runtime/deploy,
  # never at PR time, because it is NOT covered by:
  #   - go build / go test (any import-reachable *.go is already covered there)
  #   - goctl api validate (runs over a glob, so a missing *.api is just skipped)
  #   - frontend tsc / vitest (covers web/ *.tsx/*.ts)
  #   - verify-deploy-static / migration-immutability / content greps below
  # So we keep ONLY: codegen sources (*.proto, *.api) and runtime configs (etc/*.yaml).
  # Adding a new service? Add its proto/api/etc entries here.
  "service/api-gateway/api/media.api"
  "service/api-gateway/api/user.api"
  "service/api-gateway/api/auth.api"
  "service/api-gateway/api/friends.api"
  "service/api-gateway/api/groups.api"
  "service/api-gateway/api/organizations.api"
  "service/api-gateway/api/msg.api"
  "etc/api-gateway.yaml"
  "etc/msg-gateway.yaml"
  "etc/msgtransfer.yaml"
  "etc/push.yaml"
  "etc/msg-rpc.yaml"
  "service/resource/rpc/etc/resource-rpc.yaml"
  "service/credit/etc/credit.yaml"
  ".drone.yml"
)
require_files "${required_files[@]}"

# Contracts live in a dedicated repo (contract-first). The module requirement is
# the runtime-critical bit: if it is dropped, every generated client breaks.
if ! rg -q '^\s*github\.com/wujunhui99/agents_im_protocol v' go.mod; then
  echo "go.mod must require github.com/wujunhui99/agents_im_protocol" >&2
  exit 1
fi

syntax_check \
  scripts/migrate-postgres.sh \
  scripts/verify-postgres-local.sh \
  scripts/dev-up.sh \
  scripts/dev-demo-data.sh \
  scripts/deploy-k3s.sh \
  scripts/bootstrap-server.sh \
  scripts/test-deploy-k3s.sh \
  scripts/test-no-latest-images.sh \
  scripts/verify-static.sh \
  scripts/verify/lib.sh \
  scripts/ci/pr-markdown-link-check.sh \
  scripts/verify/verify-security-static.sh \
  scripts/verify/verify-layout.sh \
  scripts/verify/verify-gozero-boundaries.sh \
  scripts/verify/verify-ddd-boundaries.sh \
  scripts/verify/verify-contract-markers.sh \
  scripts/verify/verify-deploy-static.sh \
  scripts/verify/verify-uat-oauth.sh \
  scripts/verify/verify-frontend-static.sh \
  scripts/test/run.sh \
  scripts/test/lib.sh \
  scripts/test/layers/l0_unit.sh \
  scripts/test/layers/l1_contract.sh \
  scripts/test/layers/l2_integration.sh \
  scripts/test/layers/l3_protocol.sh \
  scripts/test/layers/l4_webmcp.sh \
  scripts/test/layers/l45_browser.sh \
  scripts/test/layers/l5_agent.sh \
  scripts/test/layers/l6_nonfunc.sh \
  scripts/test/contract/error_codes.sh

bash "${SCRIPT_DIR}/verify/verify-security-static.sh"
bash "${SCRIPT_DIR}/verify/verify-layout.sh"
bash "${SCRIPT_DIR}/verify/verify-gozero-boundaries.sh"
bash "${SCRIPT_DIR}/verify/verify-ddd-boundaries.sh"
bash "${SCRIPT_DIR}/verify/verify-contract-markers.sh"
bash "${SCRIPT_DIR}/verify/verify-deploy-static.sh"
bash "${SCRIPT_DIR}/verify/verify-uat-oauth.sh"
# verify-frontend-static.sh deliberately runs in the frontend-verification CI
# step (scripts/ci/drone-frontend-verify.sh), not here: the backend step should
# not gate on frontend (web/) source.

echo "static verification passed"
