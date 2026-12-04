#!/usr/bin/env bash
# Error-code enum contract.
#
# The codes in pkg/apperror/error.go are part of the wire contract (REST
# {code,message,data} envelopes, MCP structuredContent.error.code and the
# WebSocket error envelope). This check freezes the enum set so adding,
# renaming or deleting a code is a reviewed change, not an accident.
#
# Refresh intentionally with:
#   UPDATE_GOLDEN=1 bash scripts/test/contract/error_codes.sh
# and review the golden diff in the same PR.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
SOURCE="${ROOT}/pkg/apperror/error.go"
GOLDEN="${ERROR_CODES_GOLDEN:-${ROOT}/scripts/test/contract/fixtures/error-codes.golden.txt}"

if [[ ! -f "${SOURCE}" ]]; then
  echo "error-code contract: missing ${SOURCE}" >&2
  exit 1
fi

codes="$(
  grep -oE 'Code[A-Za-z]*[[:space:]]+Code[[:space:]]*=[[:space:]]*"[A-Z_]+"' "${SOURCE}" |
    sed -E 's/.*"([A-Z_]+)"$/\1/' |
    sort -u
)"
if [[ -z "${codes}" ]]; then
  echo "error-code contract: no Code constants parsed from ${SOURCE}" >&2
  exit 1
fi

duplicates="$(printf '%s\n' "${codes}" | uniq -d)"
if [[ -n "${duplicates}" ]]; then
  echo "error-code contract: duplicate code values: ${duplicates}" >&2
  exit 1
fi

if [[ "${UPDATE_GOLDEN:-0}" == "1" ]]; then
  mkdir -p "$(dirname "${GOLDEN}")"
  printf '%s\n' "${codes}" >"${GOLDEN}"
  echo "updated error-code golden: ${GOLDEN}"
  exit 0
fi

if [[ ! -f "${GOLDEN}" ]]; then
  echo "error-code contract: missing golden ${GOLDEN}" >&2
  echo "generate it with: UPDATE_GOLDEN=1 bash scripts/test/contract/error_codes.sh" >&2
  exit 1
fi

if ! diff -u "${GOLDEN}" <(printf '%s\n' "${codes}"); then
  echo "" >&2
  echo "error-code enum changed. If intentional, refresh the golden and review it:" >&2
  echo "  UPDATE_GOLDEN=1 bash scripts/test/contract/error_codes.sh" >&2
  exit 1
fi

echo "error-code enum matches golden ($(printf '%s\n' "${codes}" | wc -l | tr -d ' ') codes)"
