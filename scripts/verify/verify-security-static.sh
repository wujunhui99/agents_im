#!/usr/bin/env bash
# Secrets, key material, shell-exec, and auth-secret-leak gates.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
cd "$(git rev-parse --show-toplevel)"

# No real-looking provider API keys / key assignments in tracked files.
if git grep -n -I -E 'sk-[A-Za-z0-9_-]{20,}' -- . ':!docs/references' ':!web/node_modules'; then
  echo "tracked files must not contain real-looking provider API keys (sk-...)" >&2
  exit 1
fi
if git grep -n -I -E "(DEEPSEEK_API_KEY|OPENAI_API_KEY|ANTHROPIC_API_KEY)[[:space:]]*[:=][[:space:]]*['\"]?sk-[A-Za-z0-9_-]{8,}" -- . ':!docs/references' ':!web/node_modules'; then
  echo "tracked files must not contain real provider API key assignments" >&2
  exit 1
fi

# db/migrations SQL (the single schema source of truth) must not carry secrets,
# DSNs, tokens, or private keys.
if find db/migrations -maxdepth 1 -type f -name '*.sql' -print0 | xargs -0 -r rg -n "(postgres://|mysql://|password=|passwd=|token=|secret=|AKIA|BEGIN RSA PRIVATE KEY|BEGIN OPENSSH PRIVATE KEY)"; then
  echo "db/migrations SQL must not contain secrets, DSNs, tokens, or private keys" >&2
  exit 1
fi

# Production Go code must not directly execute shell/python commands.
forbid_match "production Go code must not directly execute shell or python commands" \
  -n '"os/exec"|exec\.Command|CommandContext\(|"(/bin/bash|/bin/sh|bash|sh|python|python3)"' \
  service/api-gateway service/msg-gateway pkg/gateway --glob '*.go' --glob '!*_test.go'

# Header-based current-user auth is forbidden; tests must use Bearer JWT or an explicit reject helper.
forbid_match "production API/code still contains header-based current user auth" \
  -n "X-User-Id|CurrentUserID|currentUserID" service/api-gateway service/msg-gateway pkg/gateway service/msg

legacy_x_user_id_sets="$(rg -n 'Header\.Set\("X-User-Id"' tests || true)"
if [[ -n "$legacy_x_user_id_sets" ]]; then
  disallowed_legacy_x_user_id_sets="$(printf '%s\n' "$legacy_x_user_id_sets" | rg -v 'legacy X-User-Id rejection helper' || true)"
  if [[ -n "$disallowed_legacy_x_user_id_sets" ]]; then
    printf '%s\n' "$disallowed_legacy_x_user_id_sets" >&2
    echo "legacy X-User-Id header writes in tests must use Authorization Bearer JWT or an explicit rejection helper/comment" >&2
    exit 1
  fi
fi

# Observability helpers must not log/inspect secrets, auth headers, bodies, or query strings.
# redact_log.go is the one deliberate place that names credential keys: it masks
# them before any writer sees the line, so it is excluded from this scan.
forbid_match "observability helpers must not log or inspect secrets, auth headers, bodies, or query strings" \
  -n "RequestURI|RawQuery|DumpRequest|Authorization|password|token" pkg/observability \
  --glob '!redact_log.go' --glob '!redact_log_test.go' 

# Forbidden auth-secret fields must not leak into service / data-layer / message-contract source.
# 顶层 internal/{servicecontext,repository} 已随 #618 退役；共享鉴权运行时在 pkg/authruntime，
# 数据层在各 service/<domain>/rpc/internal/model（goctl）。
forbid_match "forbidden auth secret field found in service source" \
  -n "password|password_hash|verification_code|oauth_token|credential" \
  service/api-gateway/api/user.api \
  service/api-gateway/main.go service/msg-gateway/main.go \
  service/identity/rpc/internal/user service/identity/rpc/userclient

forbid_match "forbidden auth secret field found in data-layer source" \
  -n "password|password_hash|verification_code|oauth_token|credential" \
  service/identity/rpc/internal/user/model service/messages/internal/model

forbid_match "forbidden auth secret field found in message contract source" \
  -n "password|password_hash|verification_code|oauth_token|credential" \
  service/api-gateway/api/msg.api \
  service/messages/internal/model/messages_model.go
