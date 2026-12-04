#!/usr/bin/env bash
# L1 contract layer: schemas and wire contracts, no running service required.
#
#   1. MCP tools/list golden (required fields, enums, annotations, cache TTL)
#   2. error-code enum golden (pkg/apperror wire codes)
#   3. migration schema contract (db/schema_contract_test.go and friends)
#   4. migration immutability gate
#   5. API/proto/schema contract markers (verify-contract-markers.sh)
set -uo pipefail
# shellcheck source=../lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
ROOT="$(test_repo_root)"
cd "${ROOT}"

test_need_cmd go "install Go 1.25+ (see go.mod)" || exit 1
test_need_cmd rg "install ripgrep (contract markers use rg)" || exit 1

test_check_run "mcp-tools-list-golden" \
  go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$' -count=1
test_check_run "error-code-enum" \
  bash "${ROOT}/scripts/test/contract/error_codes.sh"
test_check_run "migration-schema-contract" \
  go test ./db -count=1
test_check_run "migration-immutability" \
  bash "${ROOT}/scripts/ci/verify-migration-immutability.sh"
test_check_run "api-proto-schema-markers" \
  bash "${ROOT}/scripts/verify/verify-contract-markers.sh"

test_exit
exit $?
