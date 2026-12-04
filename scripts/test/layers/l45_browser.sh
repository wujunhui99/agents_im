#!/usr/bin/env bash
# L4.5 browser layer — RESERVED.
#
# Planned interface: Playwright smoke for the web shell, reusing the
# `web-quality-audit` skill for loading/rendering regressions. Env contract
# reserved for that phase: BROWSER_BASE_URL, and the existing
# tests/e2e/*.mjs harnesses (which require an external Playwright install).
#
# Until it is wired this layer is an explicit skip, never a fake pass.
set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
test_skip "l4.5-browser" "Playwright/browser checks are not wired yet (use the web-quality-audit skill or tests/e2e/*.mjs manually); see docs/design-docs/test-architecture.md"
test_exit
exit $?
