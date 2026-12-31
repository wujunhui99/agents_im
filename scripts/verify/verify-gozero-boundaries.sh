#!/usr/bin/env bash
# go-zero layering boundaries: no legacy compat layers, no cross-layer imports,
# api owns no data access, rpc mains own no business wiring, generated scaffold present.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
cd "$(git rev-parse --show-toplevel)"

# Old handwritten REST/RPC compatibility layers must be gone.
forbid_paths "old handwritten compatibility layer still exists" \
  internal/handler/handler.go \
  internal/handler/user_handler.go \
  internal/handler/friends_handler.go \
  internal/handler/groups_handler.go \
  internal/handler/message_handler.go \
  internal/auth/handler/handler.go \
  internal/rpc/user_server.go \
  internal/rpc/friends_server.go \
  internal/rpc/groups_server.go \
  internal/auth/rpc/auth_server.go

if [[ -d internal/rpc || -d internal/auth/rpc ]]; then
  echo "old rpc compatibility directory still exists" >&2
  exit 1
fi
if [[ -d internal/svc ]]; then
  echo "legacy root internal/svc package must not exist; use focused internal/servicecontext/<service> packages" >&2
  exit 1
fi
if [[ -d internal/auth/svc ]]; then
  echo "auth-api must use focused internal/servicecontext/auth, not the old internal/auth/svc compatibility context" >&2
  exit 1
fi

root_svc_import_files="$(rg -l '"github.com/wujunhui99/agents_im/internal/svc"' service/api-gateway service/msg-gateway pkg/gateway tests --glob '*.go' || true)"
if [[ -n "${root_svc_import_files}" ]]; then
  echo "core REST, gateway, and tests must not import legacy root internal/svc:" >&2
  echo "${root_svc_import_files}" >&2
  exit 1
fi

# Generated goctl rpc scaffold must exist for every rpc service.
# resource is a merged binary: it hosts two capability domains (media/mail),
# each keeping its own generated server/logic/svc triplet.
check_rpc_scaffold() {
  local dir="$1"; shift
  for sub in "$@"; do
    if [[ ! -d "$dir/internal/$sub" && ! -d "$dir/$sub" ]]; then
      echo "missing goctl rpc generated scaffold under: $dir/internal/$sub or $dir/$sub" >&2
      exit 1
    fi
  done
}
check_rpc_scaffold service/auth internal/rpc/user/server internal/rpc/user/logic internal/rpc/user/svc internal/rpc/auth/server internal/rpc/auth/logic internal/rpc/auth/svc
check_rpc_scaffold service/social friends/server friends/logic friends/svc groups/server groups/logic groups/svc organizations/server organizations/logic organizations/svc
check_rpc_scaffold service/messages server logic svc
check_rpc_scaffold service/resource media/server media/logic media/svc mail/server mail/logic mail/svc

# rpc mains must not re-import the old handwritten rpc wrapper.
for main_file in service/auth/main.go service/social/social.go service/resource/resource.go service/messages/msg.go; do
  if rg -n '"github.com/wujunhui99/agents_im/internal/(auth/)?rpc"' "$main_file"; then
    echo "rpc entrypoint imports old handwritten rpc wrapper: $main_file" >&2
    exit 1
  fi
done

# rpc mains must not own business wiring (deps stay behind generated rpc service contexts).
forbid_match "rpc service mains must not own business wiring; keep dependencies behind generated rpc service contexts" \
  -n '"github.com/wujunhui99/agents_im/internal/(logic|repository|auth/logic|auth/repository)"' \
  service/messages/msg.go service/auth/main.go service/social/social.go service/resource/resource.go

# Generated api/rpc logic must not still contain empty scaffold behavior.
forbid_match "generated rpc logic still contains empty scaffold behavior" \
  -n "todo: add your logic here|return &.*Response\{\}, nil" \
  service/auth/internal/rpc/user/logic service/auth/internal/rpc/auth/logic service/resource/internal/mail/logic

# rpc logic must be wired through svcCtx markers (logic talks to model/provider via svcCtx).
rpc_logic_markers=(
  "service/auth/internal/rpc/user/logic:Accounts"
  "service/auth/internal/rpc/auth/logic:Credentials"
  "service/social/internal/friends/logic:FriendshipModel"
  "service/messages/internal/logic:Messages"
  "service/resource/internal/mail/logic:MailProvider"
)
for logic_spec in "${rpc_logic_markers[@]}"; do
  dir="${logic_spec%%:*}"
  marker="${logic_spec##*:}"
  rg -q "svcCtx\.${marker}" "$dir"
done

# Tests must not use old REST mux registration helpers.
forbid_match "tests still use old REST mux registration helpers" \
  -n "RegisterHandlers|RegisterUserHandlers|RegisterFriendsHandlers|RegisterGroupsHandlers|RegisterMessageHandlers|authhandler\.RegisterHandlers" tests
