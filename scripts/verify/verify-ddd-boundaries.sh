#!/usr/bin/env bash
# DDD layering boundaries for the messages context (issue #704 Phase 1).
#
#   internal/domain         pure domain: no framework, proto, DB driver, cache client
#   internal/application    use cases + ports: no infrastructure, no framework
#   internal/infrastructure adapters: may use framework/DB (they implement ports)
#   internal/logic          gRPC adapter: no SQL, no transactions, no batcher wiring
#
# Run standalone or from scripts/verify-static.sh.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
cd "$(git rev-parse --show-toplevel)"

MSG_ROOT="service/messages/internal"
DOMAIN_DIR="${MSG_ROOT}/domain"
APPLICATION_DIR="${MSG_ROOT}/application"
LOGIC_DIR="${MSG_ROOT}/logic"

for dir in "${DOMAIN_DIR}" "${APPLICATION_DIR}" "${MSG_ROOT}/infrastructure" "${LOGIC_DIR}"; do
  if [[ ! -d "${dir}" ]]; then
    echo "missing DDD layer directory: ${dir}" >&2
    exit 1
  fi
done

# --- domain purity ----------------------------------------------------------
# The domain must stay importable by any context: no protobuf, no go-zero, no
# Postgres/Redis drivers, no SQL, no gRPC, no transport error packages and no
# dependency on any outward layer of this service.
DOMAIN_FORBIDDEN='github\.com/wujunhui99/agents_im_protocol|github\.com/zeromicro/go-zero|github\.com/jackc/pgx|github\.com/redis/go-redis|database/sql|google\.golang\.org/grpc|github\.com/wujunhui99/agents_im/pkg/apperror|github\.com/wujunhui99/agents_im/pkg/rpcerror|github\.com/wujunhui99/agents_im/pkg/observability|github\.com/wujunhui99/agents_im/pkg/gateway|service/messages/internal/(svc|logic|model|application|infrastructure|interfaces)'
forbid_match "domain layer imports a forbidden framework/proto/DB/outward package (${DOMAIN_DIR})" \
  -n "${DOMAIN_FORBIDDEN}" "${DOMAIN_DIR}" --glob '*.go' --glob '!*_test.go'

# --- application purity -----------------------------------------------------
# Use cases may depend on the domain and on their own ports, never on adapters.
APPLICATION_FORBIDDEN='github\.com/wujunhui99/agents_im_protocol|github\.com/zeromicro/go-zero|github\.com/jackc/pgx|github\.com/redis/go-redis|database/sql|google\.golang\.org/grpc|github\.com/wujunhui99/agents_im/pkg/apperror|github\.com/wujunhui99/agents_im/pkg/rpcerror|github\.com/wujunhui99/agents_im/pkg/observability|github\.com/wujunhui99/agents_im/pkg/gateway|service/messages/internal/(svc|logic|model|infrastructure|interfaces|writebatch|pipeline|stateapply|groupsrpc|friendsrpc|membercache|relationcache)'
forbid_match "application layer imports a forbidden framework/DB/adapter package (${APPLICATION_DIR})" \
  -n "${APPLICATION_FORBIDDEN}" "${APPLICATION_DIR}" --glob '*.go' --glob '!*_test.go'

# --- infrastructure must not depend on the inbound adapter ------------------
forbid_match "infrastructure layer imports the gRPC adapter or the composition root" \
  -n 'service/messages/internal/(logic|svc|interfaces)' "${MSG_ROOT}/infrastructure" --glob '*.go' --glob '!*_test.go'

# --- the gRPC adapter owns no SQL / transaction / batch wiring --------------
forbid_match "messages gRPC adapter still owns SQL or transaction code" \
  -n 'database/sql|go-zero/core/stores|jackc/pgx|\.Transact\(|QueryRowCtx|QueryRowsCtx|ExecCtx' "${LOGIC_DIR}" --glob '*.go' --glob '!*_test.go'
forbid_match "messages gRPC adapter wires the write batcher / state applier directly" \
  -n 'internal/(writebatch|stateapply)"' "${LOGIC_DIR}" --glob '*.go' --glob '!*_test.go'

echo "ddd boundaries passed (messages context)"
