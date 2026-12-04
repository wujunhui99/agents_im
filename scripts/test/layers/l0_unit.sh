#!/usr/bin/env bash
# L0 unit layer: fast, hermetic, no network and no database.
#
#   - Go unit tests (go test ./... -count=1)
#   - web unit/component tests (vitest run)
#
# Both are required. A missing web/node_modules is a failure with an actionable
# hint, never a silent skip: L0 is the gate every developer can and must run.
# Go still runs when only the web toolchain is broken, so one problem does not
# hide the other.
set -uo pipefail
# shellcheck source=../lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
ROOT="$(test_repo_root)"
cd "${ROOT}"

if ! test_need_cmd go "install Go 1.25+ (see go.mod)"; then
  test_exit
  exit $?
fi
test_check_run "go-test-all" go test ./... -count=1

if ! test_need_cmd npm "install Node.js 20+ and npm"; then
  :
elif [[ ! -d "${ROOT}/web/node_modules" ]]; then
  TEST_FAILS=$((TEST_FAILS + 1))
  printf 'CHECK FAIL prerequisite:web-deps (missing)\n'
  printf 'missing web/node_modules — run: npm --prefix web ci\n'
else
  test_check_run "web-vitest" npm --prefix web run test:run
fi

test_exit
exit $?
