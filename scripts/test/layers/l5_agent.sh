#!/usr/bin/env bash
# L5 agent layer — RESERVED.
#
# Planned interface: an agent-browser driven end-to-end scenario (an AI agent
# connects over MCP, sends/pulls messages and observes the web/WS result).
# Env contract reserved for that phase: AGENT_BROWSER_SCENARIO.
#
# Until it is wired this layer is an explicit skip, never a fake pass.
set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
test_skip "l5-agent" "agent-browser end-to-end scenario is not implemented yet (interface reserved; see docs/design-docs/test-architecture.md)"
test_exit
exit $?
