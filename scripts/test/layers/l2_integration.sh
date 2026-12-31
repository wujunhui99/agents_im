#!/usr/bin/env bash
# L2 integration layer: real PostgreSQL (and optionally Redis/Kafka).
#
# Skips (exit 77) when no DSN is configured. Never invents a pass: with a DSN
# set, an unreachable DB or a failed migration is a failure.
#
# Environment:
#   DATABASE_URL | AGENTS_IM_POSTGRES_DSN   required to run (test database!)
#   TEST_DB_MIGRATE=1                       apply db/migrations first (needs psql)
#   REDIS_ADDR                              enables ./service/messages/... tests
#   KAFKA_BROKERS (+ REDIS_ADDR)            enables ./service/msgtransfer/... tests
set -uo pipefail
# shellcheck source=../lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib.sh"
ROOT="$(test_repo_root)"
cd "${ROOT}"

DSN="${DATABASE_URL:-${AGENTS_IM_POSTGRES_DSN:-}}"
if [[ -z "${DSN}" ]]; then
  test_skip "l2-database" \
    "DATABASE_URL / AGENTS_IM_POSTGRES_DSN is not set — point it at a disposable test database (e.g. postgres://agents_im:agents_im_dev_password@localhost:5432/agents_im?sslmode=disable) and re-run"
  test_exit
  exit $?
fi

export DATABASE_URL="${DSN}"
test_need_cmd go "install Go 1.25+ (see go.mod)" || exit 1

if [[ "${TEST_DB_MIGRATE:-0}" == "1" ]]; then
  test_need_cmd psql "install the PostgreSQL client (TEST_DB_MIGRATE=1 uses --host-psql)" || exit 1
  test_check_run "migrations-apply" \
    bash "${ROOT}/scripts/migrate-postgres.sh" --host-psql
fi

packages=("./db/..." "./tests/..." "./service/mcp-gateway/internal/store")
if [[ -n "${REDIS_ADDR:-}" ]]; then
  packages+=("./service/messages/...")
fi
if [[ -n "${KAFKA_BROKERS:-}" && -n "${REDIS_ADDR:-}" ]]; then
  packages+=("./service/msgtransfer/...")
fi

printf 'integration packages: %s\n' "${packages[*]}"
test_check_run "go-integration" \
  go test -tags=integration -count=1 -timeout 300s "${packages[@]}"

test_exit
exit $?
