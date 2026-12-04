#!/usr/bin/env bash
# Regenerate the TypeScript bindings for the binary WebSocket wire format
# (ws.v1) from the contract repository.
#
# The generated files are committed, so `npm run build` / `npm run test:run`
# never need protoc or network access. Re-run this script only when the
# `github.com/wujunhui99/agents_im_protocol` version in the root go.mod changes:
#
#   npm --prefix web run gen:ws
#
# Proto source resolution order:
#   1. WS_PROTO_SOURCE=/absolute/path/to/ws.proto
#   2. the agents_im_protocol module resolved by `go list -m` from the repo root
#      (module cache for the tagged version, or a local `replace` during dev)
#
# Toolchain (pinned in web/package.json devDependencies):
#   protobufjs-cli 1.3.3 (pbjs/pbts) + protobufjs 7.6.6 runtime.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WEB_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${WEB_DIR}/.." && pwd)"
OUT_DIR="${WEB_DIR}/src/api/generated/ws/v1"

PROTO_SOURCE="${WS_PROTO_SOURCE:-}"
if [[ -z "${PROTO_SOURCE}" ]]; then
  MODULE_DIR="$(cd "${REPO_ROOT}" && go list -m -f '{{.Dir}}' github.com/wujunhui99/agents_im_protocol)"
  PROTO_SOURCE="${MODULE_DIR}/proto/ws/v1/ws.proto"
fi
if [[ ! -f "${PROTO_SOURCE}" ]]; then
  echo "ws.proto not found at ${PROTO_SOURCE}" >&2
  exit 1
fi

PBJS="${WEB_DIR}/node_modules/.bin/pbjs"
PBTS="${WEB_DIR}/node_modules/.bin/pbts"
if [[ ! -x "${PBJS}" || ! -x "${PBTS}" ]]; then
  echo "protobufjs-cli is missing: run 'npm --prefix web install' first" >&2
  exit 1
fi

mkdir -p "${OUT_DIR}"
cp "${PROTO_SOURCE}" "${OUT_DIR}/ws.proto"

# --force-number: int64 fields are exposed as JS numbers (seq/timestamps fit in
# 2^53). wsProtocol.ts additionally disables protobufjs' Long at runtime.
"${PBJS}" -t static-module -w es6 \
  --force-number --no-verify --no-convert --no-delimited \
  -o "${OUT_DIR}/ws_pb.js" "${OUT_DIR}/ws.proto"
"${PBTS}" -o "${OUT_DIR}/ws_pb.d.ts" "${OUT_DIR}/ws_pb.js"

# pbts always emits this import even when no field uses Long after
# --force-number; TS rejects `import = require` under module=ESNext.
python3 - "${OUT_DIR}/ws_pb.d.ts" <<'PY'
import sys
path = sys.argv[1]
with open(path) as handle:
    source = handle.read()
source = source.replace('import Long = require("long");\n', '')
with open(path, 'w') as handle:
    handle.write(source)
PY

echo "generated ${OUT_DIR}/ws_pb.js + ws_pb.d.ts from ${PROTO_SOURCE}"
