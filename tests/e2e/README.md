# E2E regression harnesses

This directory contains permanent regression harnesses that can run against production or a local dev stack. Generated evidence belongs under `/tmp/...` and must never be committed.

> 更新（#729）：人类密码登录 `POST /auth/login` 已移除，`POST /auth/register` 也不再接受 password。
> 依赖旧密码注册/登录的 harness（`auth_register_login_regression.mjs`、`ws_live_push_regression.mjs`、
> `ws_bidirectional_send_regression.mjs`、`group_chat_regression.mjs`、`avatar_upload_visibility_regression.mjs`、
> `image_message_regression.mjs`）尚未迁移到邮箱验证码登录或内部测试会话，不能作为当前回归依据；
> 仅 `email_register_login_regression.mjs` 已迁移到“注册验证码 → 无密码注册 → 邮箱验证码登录”。

## Playwright setup

Playwright is intentionally not added as a repo dependency. If it is not already available, install it outside the checkout and expose it with `NODE_PATH`:

```bash
mkdir -p /tmp/ws-e2e-run
npm --prefix /tmp/ws-e2e-run install playwright
NODE_PATH=/tmp/ws-e2e-run/node_modules npx --prefix /tmp/ws-e2e-run playwright install chromium
```

Run scripts from the repo root. Local mode assumes the relevant local backend services and, for browser harnesses, the Vite frontend are already running; scripts do not start services.

For local Vite mode, `http://127.0.0.1:5173` should be the Vite server for the current checkout. As a proxy sanity check, `POST /messages` through Vite without a token should return a `401` JSON envelope from `message-api`; a plain `404 page not found` response means the harness will fail before reaching the message regression.

When default backend ports are occupied by another worktree, start the local backend on alternate ports with `scripts/dev-up.sh --services-only` and start Vite with the same `USER_API_PORT`, `AUTH_API_PORT`, `FRIENDS_API_PORT`, `MESSAGE_API_PORT`, `GATEWAY_WS_PORT`, and `GROUPS_API_PORT` environment variables. The local message chain runs through Redpanda (started by `docker compose up -d redpanda` / `dev-up.sh`): msg-rpc publishes to Kafka and msgtransfer consumes, persists, and dispatches to `msggateway`.

## WebSocket live-push regression

`ws_live_push_regression.mjs` is a reusable browser E2E harness for the WebSocket live-push regression:

```text
B WebSocket reaches 101, A sends B a unique message with 200 OK, B can pull the message from history, but B receives no matching message_received frame and the no-refresh UI does not update.
```

The script creates fresh QA accounts, establishes friendship, loads the real frontend with the real session storage key (`agents_im.auth.v1`), captures B-side browser/CDP WebSocket evidence, sends a unique A->B text message through `/messages`, pulls B history using `single:<lowerUserID>:<higherUserID>`, and writes redacted artifacts.

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/ws_live_push_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/ws_live_push_regression.mjs
```

Evidence mode allows known live-push regression classifications to exit zero while setup failures still fail:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
AGENTS_IM_E2E_ALLOW_REPRO_FAILURE=1 \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/ws_live_push_regression.mjs
```

Artifacts default to `/tmp/agents-im-ws-live-push-e2e/<timestamp>/` and can be overridden with `AGENTS_IM_E2E_OUTPUT_DIR`. The artifact set includes `report.txt`, `observations.redacted.json`, `ws-events.redacted.json`, `console.redacted.json`, and screenshots when available.

## Bidirectional no-refresh send regression

`ws_bidirectional_send_regression.mjs` covers the follow-up regression where B receives A's live message in an existing single conversation, stays on that same chat page, and then B's reply POSTs `/messages` with the wrong target and receives `400 Bad Request`.

The harness creates fresh QA accounts, establishes friendship through real APIs, seeds an existing A/B conversation, opens both A and B browser sessions on that conversation, sends a unique A->B message, verifies B sees it without refresh, then sends B->A from B's unchanged chat window.

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/ws_bidirectional_send_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/ws_bidirectional_send_regression.mjs
```

Classifications:

- `bidirectional-send-success`
- `reverse-send-bad-request`
- `reverse-send-ui-disabled-or-missing-target`
- `setup-or-harness-failed`

Artifacts default to `/tmp/agents-im-ws-bidirectional-send-e2e/<timestamp>/`.

## Image message preview/download regression

`image_message_regression.mjs` covers the full image-message loop. The harness creates fresh QA accounts, establishes friendship, seeds a conversation, opens A and B browser sessions, verifies unsupported and oversized image validation before upload, sends a real image through the UI upload flow, checks A's sent bubble, checks B's no-refresh live bubble, reloads B to verify history replay, opens/closes preview, and verifies the receiver can fetch the authorized media download URL and the presigned object bytes.

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/image_message_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
NODE_PATH=/tmp/ws-e2e-run/node_modules \
node tests/e2e/image_message_regression.mjs
```

Classifications:

- `image-message-success`
- `image-upload-validation-failed`
- `image-preview-download-failed`
- `setup-or-harness-failed`

Artifacts default to `/tmp/agents-im-image-message-e2e/<timestamp>/`. The harness redacts bearer tokens, JWT-like values, cookies, passwords, and presigned URL query strings from console output and artifacts.

## Group chat V1 regression

`group_chat_regression.mjs` covers the group chat V1 loop through real APIs and WebSocket paths: create a group with selected members, send a group message over WebSocket, verify an online member receives live push, verify an offline/missed-push member recovers through history, verify non-member send is denied, and verify over-200-member creation is rejected.

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
node tests/e2e/group_chat_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
node tests/e2e/group_chat_regression.mjs
```

Classifications:

- `group-chat-success`
- `group-chat-history-success`
- `group-chat-permission-denied`
- `group-chat-max-members-rejected`
- `setup-or-harness-failed`

Artifacts default to `/tmp/agents-im-group-chat-e2e/<timestamp>/`.

## Auth register-login regression

`auth_register_login_regression.mjs` is a historical API-only harness for the removed password
register/login path. Since #729 human password login/registration is gone; the harness is no longer
applicable and needs to be replaced with an email-code login harness (see the mock-SES harness below).

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
node tests/e2e/auth_register_login_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
node tests/e2e/auth_register_login_regression.mjs
```

Evidence mode allows the known `login-invalid-after-register` classification to exit zero while setup/register failures still fail:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
AGENTS_IM_E2E_ALLOW_REPRO_FAILURE=1 \
node tests/e2e/auth_register_login_regression.mjs
```

Classifications:

- `register-login-success`
- `login-invalid-after-register`
- `register-failed`
- `setup-or-harness-failed`

The script also accepts `AGENTS_IM_E2E_API_BASE_URL`, `AGENTS_IM_E2E_OUTPUT_DIR`, and `AGENTS_IM_E2E_REQUEST_TIMEOUT_MS`. Artifacts default to `/tmp/agents-im-auth-register-login-e2e/<timestamp>/`.

Do not commit generated evidence, screenshots, secrets, real passwords, JWTs, cookies, or account credentials.

## Avatar upload and visibility regression

`avatar_upload_visibility_regression.mjs` is an API-level harness for Issue #4. It creates two fresh users, verifies invalid GIF avatar intent is rejected, establishes friendship, uploads a 1x1 PNG through the real media intent -> presigned PUT -> complete-upload -> `/me/avatar` flow, sends a direct message, and verifies the accepted contact receives avatar display data from `/friends`.

Production:

```bash
AGENTS_IM_E2E_TARGET=production \
AGENTS_IM_E2E_BASE_URL=https://agtim.io \
node tests/e2e/avatar_upload_visibility_regression.mjs
```

Local:

```bash
AGENTS_IM_E2E_TARGET=local \
AGENTS_IM_E2E_BASE_URL=http://127.0.0.1:5173 \
node tests/e2e/avatar_upload_visibility_regression.mjs
```

Classifications:

- `avatar-validation-failed`
- `avatar-upload-success`
- `avatar-visibility-success`
- `setup-or-harness-failed`

The script redacts tokens, presigned URLs, signatures, download URLs, avatar URLs, object keys, generated account IDs, and media/message IDs from artifacts. Artifacts default to `/tmp/agents-im-avatar-upload-e2e/<timestamp>/`.

## 邮件注册回归（本地 mock SES）

`email_register_login_regression.mjs` 覆盖真实注册与登录链路：`/auth/register/email-code`
→ auth-rpc 生成验证码 → resource-rpc 邮件通道 → SES 客户端 HTTP 调用（被本地 mock 捕获）
→ 用捕获到的验证码 `/auth/register`（无密码）→ `/auth/login/email-code` 再捕获登录验证码
→ `/auth/login/with-email-code`。只有最后一步 HTTPS 发送是 mock，
验证码生成、落库、校验、会话签发都是真实代码。

```bash
# 1) 带 mock SES 启动本地后端（另起 9100 端口，捕获写入 .dev/mock-ses/requests.jsonl）
MOCK_SES=1 scripts/dev-up.sh --services-only

# 2) 跑回归
node tests/e2e/email_register_login_regression.mjs
# => classification=email-register-login-success
```

产物默认在 `/tmp/agents-im-email-register-e2e/<timestamp>/report.json`。
需要接真实腾讯云 SES 时，去掉 `MOCK_SES` 并注入 `TENCENT_SES_*` 环境变量即可，
本 harness 的断言对真实发送同样成立（验证码改由收件邮箱读取，属于外部步骤）。
