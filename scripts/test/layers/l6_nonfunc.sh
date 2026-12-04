#!/usr/bin/env bash
# L6 non-functional layer — RESERVED.
#
# Planned interface: performance (wsbench / k6), security (auth negative paths,
# token leakage, rate limits) and chaos (middleware outage) suites.
# Env contract reserved for that phase: PERF_TARGET, PERF_PROFILE.
#
# Never run load/chaos against production without an explicit window. Until it
# is wired this layer is an explicit skip, never a fake pass.
set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
test_skip "l6-nonfunc" "perf/security/chaos suites are not implemented yet (interface reserved; never point this at production)"
test_exit
exit $?
