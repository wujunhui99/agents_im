#!/usr/bin/env bash
# L4 webmcp layer — RESERVED for Phase 2.
#
# Planned interface: drive the web app's WebMCP-exposed tools in a real browser
# session (tool discovery + invocation parity with the MCP gateway contract).
# Env contract reserved for that phase: WEBMCP_BASE_URL, WEB_TOKEN.
#
# Until Phase 2 lands this layer is an explicit skip, never a fake pass.
set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
test_skip "l4-webmcp" "Phase 2 — WebMCP tool-surface checks are not implemented yet (interface reserved; see docs/design-docs/test-architecture.md)"
test_exit
exit $?
