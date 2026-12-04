#!/usr/bin/env bash
# L3 protocol layer: REST / MCP / OAuth / WebSocket against a running stack.
#
# Each protocol check is independent and may SKIP with an explicit reason when
# its endpoint or credential is missing. A credential that IS supplied but is
# rejected is a failure, never a skip.
#
# Environment:
#   BASE_URL       api-gateway origin, e.g. http://127.0.0.1:8080
#   WEB_TOKEN      human/agent JWT for REST and WebSocket checks
#   MCP_BASE_URL   MCP gateway origin, e.g. http://127.0.0.1:8090
#   MCP_TOKEN      OAuth access token for MCP
#   WS_URL         WebSocket URL, e.g. ws://127.0.0.1:8084/ws
#   ISSUER_URL     OAuth authorization-server origin
#   TEST_INSECURE_TLS=1  skip TLS verification (self-signed local stacks only)
set -uo pipefail
# shellcheck source=../lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
ROOT="$(test_repo_root)"
cd "${ROOT}"

test_need_cmd python3 "install Python 3 (REST/MCP/OAuth checks use the stdlib)" || exit 1

test_check_run_soft_skip "rest-protocol" python3 "${ROOT}/scripts/test/protocol/rest_smoke.py"
test_check_run_soft_skip "mcp-protocol" python3 "${ROOT}/scripts/test/protocol/mcp_smoke.py"
test_check_run_soft_skip "oauth-discovery" python3 "${ROOT}/scripts/test/protocol/oauth_smoke.py"
if command -v node >/dev/null 2>&1; then
  test_check_run_soft_skip "websocket-protocol" node "${ROOT}/scripts/test/protocol/ws_smoke.mjs"
else
  test_skip "websocket-protocol" "Node.js is not installed — WS smoke needs Node 22+ (global WebSocket); install Node or run tests/e2e/*.mjs separately"
fi

test_exit
exit $?
