# shellcheck shell=bash
# Shared helpers for the layered test harness (scripts/test).
#
# Conventions used by every layer script:
#   - no `set -e`: a failed check must not abort the remaining checks;
#   - print `CHECK PASS|FAIL|SKIP <name>` for every check;
#   - for a skip, also print a `SKIP: <reason>` line;
#   - call `test_exit` and use its return value as the script exit code:
#       0  at least one check passed, none failed
#       1  at least one check failed
#       77 every check was skipped
# The runner (run.sh) maps exit code 77 to a SKIP result and any other
# non-zero code to FAIL; a skip is never reported as a pass.

# Repository root (scripts/test/lib.sh -> ../..).
test_repo_root() {
  local here
  here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  (cd "${here}/../.." && pwd)
}

TEST_PASSES=0
TEST_FAILS=0

test_check_run() {
  local name="$1"
  shift
  printf 'CHECK RUN  %s\n' "${name}"
  "$@"
  local rc=$?
  if [[ ${rc} -eq 0 ]]; then
    TEST_PASSES=$((TEST_PASSES + 1))
    printf 'CHECK PASS %s\n' "${name}"
  else
    TEST_FAILS=$((TEST_FAILS + 1))
    printf 'CHECK FAIL %s (exit %d)\n' "${name}" "${rc}"
  fi
  return 0
}

# test_check_run_soft_skip: like test_check_run, but a nested script that
# exits 77 (skipped) marks its own check as skipped instead of failed. Used by
# aggregating layers (e.g. L3 runs REST/MCP/OAuth/WS sub-checks).
test_check_run_soft_skip() {
  local name="$1"
  shift
  printf 'CHECK RUN  %s\n' "${name}"
  "$@"
  local rc=$?
  case "${rc}" in
    0)
      TEST_PASSES=$((TEST_PASSES + 1))
      printf 'CHECK PASS %s\n' "${name}"
      ;;
    77)
      printf 'CHECK SKIP %s\n' "${name}"
      ;;
    *)
      TEST_FAILS=$((TEST_FAILS + 1))
      printf 'CHECK FAIL %s (exit %d)\n' "${name}" "${rc}"
      ;;
  esac
  return 0
}

test_skip() {
  printf 'CHECK SKIP %s\n' "$1"
  printf 'SKIP: %s\n' "$2"
}

test_exit() {
  if [[ ${TEST_FAILS} -gt 0 ]]; then
    return 1
  fi
  if [[ ${TEST_PASSES} -eq 0 ]]; then
    return 77
  fi
  return 0
}

# test_need_cmd <command> <hint>: fail the current layer with an actionable
# message instead of a bare "command not found".
test_need_cmd() {
  local cmd="$1"
  local hint="${2:-}"
  if command -v "${cmd}" >/dev/null 2>&1; then
    return 0
  fi
  TEST_FAILS=$((TEST_FAILS + 1))
  printf 'CHECK FAIL prerequisite:%s (missing)\n' "${cmd}"
  printf 'missing required command: %s' "${cmd}"
  if [[ -n "${hint}" ]]; then
    printf ' — %s' "${hint}"
  fi
  printf '\n'
  return 1
}
