# Internal AI Agent Runtime (Eino) — P0

Status: Accepted for UAT MVP

## 1. Scope

Make a platform-internal AI Agent a first-class IM peer: users can find it, add
it as a friend, chat with it one-to-one, and each reply consumes prepaid credit.
External MCP Agents (`agent_kind=external`) keep their existing
`agent_credentials` / OAuth flow. Nothing in this design is wired into
production; the deployment artifact is `deploy/k8s/agent-runtime-uat.yaml`.

## 2. Identity model

`accounts.account_type=2` remains the only "agent" encoding. `agent_profiles`
gains:

| column | meaning |
| --- | --- |
| `agent_kind` | `external` (existing MCP Agents) or `internal` (platform AI) |
| `owner_account_id` | admin/owner account for internal Agents |
| `status` | `active` / `disabled` / `archived` |
| `model_provider` / `model_name` | runtime route |
| `system_prompt` | runtime instruction |

An internal Agent:

- is a normal `accounts` row with an `agt_…` public id;
- has **no** `auth_credentials`, `agent_credentials` or `oauth_clients` row, so it
  cannot log in from the public internet;
- gets an internal service token: HS256 JWT from the shared `JWT_ACCESS_SECRET`
  with `sub=<internal account id>`, `uid=<agt_ public id>`,
  `typ=service_agent`, `aud=agents-im-internal`, `scope=agent.runtime`.
  `token.Claims.Kind()` maps `service_agent` to `agent` for ownership/ACL code.
  The runtime mints it at startup; `cmd/agent-seed -print-token` can mint one for
  operators. The token is never written to the database.

`cmd/agent-seed` is the idempotent admin path (seed key = synthetic email
`<slug>@internal.local`). It upserts `accounts` + `profiles` +
`agent_profiles` in one transaction.

## 3. Data model (migration 041)

`agent_runs` is the runtime state table. The repository already had a legacy
`agent_runs` append-only audit table (bigint id, `agent_id`, mutation trigger,
zero Go references). Migration 041 renames it to `agent_runs_audit` (data and the
`agent_tool_calls`/`agent_file_reads`/`agent_python_execs` FKs are preserved by
OID) and renames its pkey/indexes, then creates the new runtime table. The rename
is guarded by `information_schema` checks, so re-running 041 is a no-op.

| table | purpose |
| --- | --- |
| `agent_runs` | one reply attempt per trigger: `idempotency_key` unique, status `pending/running/succeeded/failed/refunded`, model, token usage, `credit_reserved`, `credit_charged`, reply id, error, timestamps |
| `agent_conversation_state` | `(agent_account_id, conversation_id)` PK, `last_seen_seq` inbox cursor, future `summary` |

`agent_profiles` changes are additive; existing rows default to
`agent_kind='external'`. UAT additionally grants the new tables to
`agents_im_uat` (guarded by role existence, so production is unaffected).

## 4. Service layout

```text
service/agent/runtime/
  main.go                     env config, wiring, graceful shutdown
  internal/config             env-only configuration
  internal/llm                provider-neutral LLM boundary
    openai/                   OpenAI-compatible Chat + SSE Stream
    mock/                     deterministic offline provider
  internal/engine             engine.Engine business boundary
    eino/                     adk.ChatModelAgent + adk.Runner adapter
  internal/agent              context builder, processor, poller, billing ports
  internal/billing            4-decimal credit arithmetic
  internal/credit             HTTP client for credit service
  internal/msgclient          message-rpc SendMessage (reply write-back)
  internal/socialclient       friends-rpc auto-accept of incoming requests
  internal/store              pgx adapter (inbox, runs, cursor)
  internal/metrics            Prometheus registry
  internal/httpapi            /healthz /readyz /metrics /info
```

### Eino usage point

`internal/engine/eino` is the only package importing CloudWeGo Eino. It pins the
stable `github.com/cloudwego/eino v0.8.13` ADK (`adk.ChatModelAgent` +
`adk.Runner`), no alpha module. A `chatModel` adapter implements
`model.BaseChatModel` over `internal/llm.Router`; usage (including cached tokens)
is carried through `schema.ResponseMeta.Usage`. A custom `GenModelInput`
prepends the system message verbatim so operator prompts containing JSON braces
are not interpreted as FString templates. Streaming is disabled (`EnableStreaming:
false`, `MaxIterations: 1`), so the P0 path is one non-streaming completion.

### LLM adapter

Business code depends only on `llm.Router`:

```go
Chat(ctx, llm.Route, llm.Request) (llm.Response, error)
Stream(ctx, llm.Route, llm.Request) (llm.Stream, error)
```

`Route{Provider, Model}` supports provider/model routing; the router applies a
per-attempt timeout, exponential-backoff retries, and an ordered fallback list
for retryable failures. The first provider is OpenAI-compatible: base URL defaults
to `https://api.deepseek.com`, model defaults to `deepseek-chat`, API key comes
from `LLM_API_KEY` (Secret) and is never logged or committed. Pointing
`LLM_BASE_URL` at LiteLLM/Bifrost requires no business change. The mock provider
is selected only by explicit `LLM_PROVIDER=mock` (unit tests, or a UAT chain
drill).

### Inbox choice: PostgreSQL polling

The poller runs every 2s and selects conversations where
`messages.receiver_account_id=<agent>` has a human, non-AI message newer than
`agent_conversation_state.last_seen_seq`. Why polling for P0:

- no new Kafka/consumer-group or internal RPC surface is required;
- `messages(conversation_id, seq)` already exists, so the query is cheap;
- `agent_runs.idempotency_key` makes at-least-once polling safe;
- one replica per Agent can serialize conversations with a process-local lock.

Trade-off: 0–2s latency and one query per interval. P1 should subscribe to the
existing message event stream; the processor/idempotency contract does not
change.

### Idempotency and serialization

`idempotency_key = agent_run:<agent_id>:<conversation_id>:<trigger_message_id>`.
`INSERT … ON CONFLICT DO NOTHING` decides ownership. A duplicate in a terminal
state advances the cursor without re-charging; a duplicate still
`pending/running` is left alone for stale recovery. A process-local keyed mutex
serializes one conversation; stale `pending/running` rows are recovered after
`AGENT_RUNTIME_STALE_RUN_AFTER` — if a reply already exists they are marked
succeeded, otherwise the reservation is refunded.

## 5. Credit flow (P0)

Payer is the human sender (`owner_type=user`, `owner_id=hum_…`). Before the model
call:

1. `POST /credit/spend` with `biz_type=agent_run`,
   `biz_id=<run_id>:reserve`, amount `AGENT_RUNTIME_RESERVE_CREDITS` (default
   5.0000).
2. After a successful reply, actual cost = ceil(prompt/1000 × prompt price +
   completion/1000 × completion price), 4-decimal units.
3. Unused reservation is returned with `POST /admin/credit/grant`
   (`idempotency_key=<run_id>:refund`, permanent grant). Overage is a second
   spend (`<run_id>:extra`).
4. Any failure before the reply is persisted refunds the full reservation with
   the same `<run_id>:refund` key; the run is marked `failed` and the cursor
   advances so one poison message cannot spin forever.

The credit API does not yet expose a `refund` source type; P0 records refunds as
`admin_grant` rows, visible in the ledger. This is a documented trade-off (the
net balance is correct, but `used_amount` keeps the reservation and total grows
by the refund). P1 adds `/credit/refund` with `source_type=refund`, or true
freeze/settle.

## 6. Friend / chat semantics

- All Agents can be friends. `social-rpc` now resolves `agt_…` public ids in
  addition to `hum_…`.
- The runtime auto-accepts **incoming** friend requests addressed to the internal
  Agent (it has no UI).
- **Agent-initiated requests**: `POST /internal/friend-requests` on the runtime,
  guarded by a `typ=service_agent` Bearer token for this exact Agent, body
  `{"target_user_id":"hum_…"}`. The Agent becomes the requester; the human sees a
  normal `pending` request in `/friends/requests` and can accept or reject it.
  There is deliberately no search/list-users method: the caller must name one
  explicit human target.
- Two independent limits protect the user directory:
  - runtime: `AGENT_RUNTIME_AGENT_FRIEND_REQUESTS_PER_HOUR` (default 5), in-process
    rolling window, first line of defense against a runaway Agent loop;
  - social domain: `FriendRequestLimitPerHour` (default 20) DB-backed per-sender
    count of new/updated relationship rows in the last rolling hour. This is the
    restart-safe, authoritative limit and also covers human senders.
- After accept, the normal single-chat ACL allows messages/replies. Reject leaves
  both directions at `rejected` and no chat is possible.
- Single-chat send still requires an accepted friendship. Replies reuse the
  existing `messages` table and message-rpc pipeline with
  `message_origin=ai`, `agent_account_id`, `trigger_server_msg_id`,
  `agent_run_id`; Web already renders the `AI Agent` badge in the bubble and the
  conversation preview.

## 7. Configuration (env only)

| variable | default | notes |
| --- | --- | --- |
| `DATABASE_URL` | required | UAT role/search_path comes from the UAT Secret |
| `AGENT_RUNTIME_AGENT_ACCOUNT_ID` | required | from `cmd/agent-seed` |
| `AGENT_RUNTIME_AGENT_PUBLIC_ID` / `_EMAIL` | empty | token/info metadata |
| `AGENT_RUNTIME_JWT_SECRET` | `JWT_ACCESS_SECRET` | mints `typ=service_agent` |
| `AGENT_RUNTIME_MSG_RPC_ADDR` | `msg-rpc…:9098` | reply write-back |
| `AGENT_RUNTIME_SOCIAL_RPC_ADDR` | `social-rpc…:9092` | friend auto-accept |
| `AGENT_RUNTIME_CREDIT_URL` | `http://credit…:8092` | |
| `CREDIT_INTERNAL_TOKEN` / `CREDIT_ADMIN_TOKEN` | from Secret | spend / refund grant |
| `AGENT_RUNTIME_CREDIT_ENABLED` | `true` | |
| `AGENT_RUNTIME_RESERVE_CREDITS` | `5.0000` | |
| `AGENT_RUNTIME_PRICE_PER_1K_PROMPT` / `_COMPLETION` | `0.5000` / `1.5000` | USD credits |
| `LLM_PROVIDER` | `deepseek` | `mock` only when explicit |
| `LLM_BASE_URL` / `LLM_MODEL` / `LLM_API_KEY` | `https://api.deepseek.com` / `deepseek-chat` / required for real routes | Secret |
| `LLM_FALLBACK_PROVIDERS` | empty | comma-separated ids |
| `LLM_TIMEOUT` / `LLM_MAX_RETRIES` / `LLM_RETRY_BACKOFF` | `45s` / `2` / `300ms` | |
| `MOCK_LLM_FAIL` | `false` | UAT refund drill only |
| `AGENT_RUNTIME_POLL_INTERVAL` / `BATCH_SIZE` | `2s` / `8` | |
| `AGENT_RUNTIME_MAX_RECENT_MESSAGES` / `MAX_CONTEXT_CHARS` | `24` / `12000` | |
| `AGENT_RUNTIME_REPLY_TIMEOUT` / `MAX_REPLY_RUNES` | `45s` / `4000` | |
| `AGENT_RUNTIME_STALE_RUN_AFTER` | `5m` | |
| `AGENT_RUNTIME_AUTO_ACCEPT_FRIENDS` | `true` | |
| `AGENT_RUNTIME_AGENT_FRIEND_REQUESTS_PER_HOUR` | `5` | Agent-initiated endpoint budget |
| `AGENT_RUNTIME_ENABLED` | `true` | poller switch |

## 8. UAT deployment

- Migration 041 applied to the `uat` schema only.
- `cmd/agent-seed -slug=helper -display-name=Echo` created `helper@internal.local` / `agt_38OJVllDgu5zU3i9QOmjYO` with the contact profile display name `Echo`.
- Images built with BuildKit and pushed to the in-cluster Zot registry:
  `127.0.0.1:30500/agents-im/agent-runtime:uat-runtime6`（042 起记录 provider/cached_tokens） and
  `127.0.0.1:30500/agents-im/social-rpc:uat-ratelimit1` (the social image carries
  the `agt_` resolution and per-sender request limit; the live UAT
  `social-rpc-uat` Deployment was rolled to it).
- `deploy/k8s/agent-runtime-uat.yaml` defines ConfigMap + Deployment + Service
  in `agents-im`; it uses `agents-im-config`, `agent-runtime-uat` and
  `agents-im-secrets-uat`.
- `LLM_PROVIDER=mock` for the UAT chain check. This is **not real AI**; set
  `LLM_PROVIDER=deepseek`, `LLM_MODEL=deepseek-chat`, `LLM_BASE_URL`, and inject
  `LLM_API_KEY` through a Secret for a real E2E.

### 8.1 Web entry (UAT only)

The Web My page exposes a single shared helper entry; it never creates a
per-user Agent and never opens a chat by itself.

- `GET /features` (served with `Cache-Control: no-store`) adds
  `ai_helper_enabled`, `ai_helper_public_id`, and `ai_helper_name`.
  `ai_helper_enabled` requires `AI_HELPER_ENABLED=true` **and** a non-empty
  `AI_HELPER_PUBLIC_ID`; production sets neither, so the card is hidden.
- UAT injects `AI_HELPER_ENABLED=true`,
  `AI_HELPER_PUBLIC_ID=agt_38OJVllDgu5zU3i9QOmjYO`, and
  `AI_HELPER_NAME=Echo` into `api-gateway-uat` only.
- Web revalidates `/features` on mount (the 12h local cache is only a paint
  hint for Credit) and reads friend state through `GET /friends` and
  `GET /friends/requests`.
- Add uses the normal `POST /friends` flow with the helper public id. An
  accepted add opens `/contacts` immediately; a pending add polls the accepted
  friend list every 2s for up to 30s and then opens `/contacts` exactly once.
  An existing friend shows “Open Contacts” and is never re-added. Unfriending in
  Contacts makes the next Me-page revalidation return the card to “not added”.

## 9. Verification evidence

- `go build ./...` passes.
- `go test ./service/agent/... ./db/... ./pkg/auth/... ./service/social/rpc/internal/friends/... ./service/credit/...` passes. Tests cover context/prompt budget, billing/refund math, router retry/fallback, OpenAI usage/SSE, Eino ADK execution, run success/failure/idempotency, friend-request rate limit and migration guards.
- UAT: `/healthz` ok, `/readyz` ready (postgres + message-rpc + agent profile),
  `/info` shows agent `agt_38OJVllDgu5zU3i9QOmjYO`, `/metrics` exposes
  `agents_im_agent_runtime_runs_total` / `run_duration_seconds`.
- UAT E2E (mock): user added the Agent → runtime auto-accepted; user message
  seq 1 → Agent reply seq 2 with `message_origin=2`, `agent_account_id` and
  `agent_run_id`; run succeeded with 39/6 tokens, reserved 5.0000, charged
  0.0285; credit ledger shows `-5.0000` reserve and `+4.9715` refund.
- Refund drill (`MOCK_LLM_FAIL=true`): run failed, no AI reply, ledger shows
  `-5.0000` reserve and `+5.0000` refund.
- Agent-initiated friend requests: runtime endpoint returned `pending` for two
  explicit human targets; user A saw the incoming request and **accepted**
  (both directions `accepted`, then sent a message and received an AI reply);
  user B **rejected** (both directions `rejected`).
- Rate limits: with UAT `FriendRequestLimitPerHour=2`, the social domain returned
  `ResourceExhausted` and the runtime mapped it to HTTP `429`; after restoring
  the default, a request succeeded again. The runtime's own 5/hour limiter
  returned `429` on the 6th call in the process.

## 10. Risks / not done

- **Mock provider in UAT** — chain only; replies are placeholders. Real LLM E2E
  needs a DeepSeek key.
- **Refund as admin grant** — net-correct but ledger semantics are imperfect;
  P1 should add a refund/freeze endpoint.
- **DB polling** — 0–2s latency, one query per interval, single-replica lock.
  P1: message event stream + PostgreSQL advisory lock for multi-replica.
- **Crash window** — if the process dies after sending the reply but before
  `MarkRunSucceeded`, stale recovery detects the reply and marks succeeded; if it
  dies before the reply, the reservation is refunded. A very small window between
  provider success and send may under-charge/refund a delivered reply; P1 should
  persist a `send_started` state.
- **Production** — not deployed, no production migration/manifest changes.
- **Agent-initiated trigger is explicit** — the endpoint is operator/tool driven;
  there is no autonomous target discovery, by design. P1 can expose it as an
  Eino tool once a product flow defines which users an Agent may approach.
- **Runtime limiter is in-process** — restart resets it; social's DB-backed
  20/hour limit remains authoritative.
- **`agent_runs` rename** — legacy audit data is preserved as
  `agent_runs_audit`, but any out-of-repo tooling reading `agent_runs` would need
  updating. No in-repo Go code read it.
- **UI** — no new UI was needed: AI bubbles/preview already show `AI Agent`, and
  public profile search displays the Agent account type. A richer `[AI]` badge on
  contact rows is a P1 polish item.

## 11. Rollback

1. `kubectl -n agents-im delete deploy/agent-runtime-uat svc/agent-runtime-uat cm/agent-runtime-uat`
2. (Optional) stop the Agent and remove test data in UAT only. Do not touch the
   production schema.
3. To revert the UAT schema (only if the runtime is stopped):

```sql
drop table if exists uat.agent_conversation_state;
drop table if exists uat.agent_runs;
alter index if exists uat.agent_runs_audit_pkey rename to agent_runs_pkey;
alter index if exists uat.agent_runs_audit_agent_created_idx rename to agent_runs_agent_created_idx;
alter index if exists uat.agent_runs_audit_conversation_created_idx rename to agent_runs_conversation_created_idx;
alter table if exists uat.agent_runs_audit rename to agent_runs;
alter table uat.agent_profiles
  drop column if exists system_prompt,
  drop column if exists model_name,
  drop column if exists model_provider,
  drop column if exists status,
  drop column if exists owner_account_id,
  drop column if exists agent_kind;
```

4. Revert `social-rpc-uat` to its previous image if required (rollback of the
   rate-limit/`agt_` change); the live pre-change image was
   `docker.io/agents-im/social-rpc:moments2`:
   `kubectl -n agents-im set image deploy/social-rpc-uat social-rpc=docker.io/agents-im/social-rpc:moments2`.
   The `social-rpc` changes are additive and backward compatible.
5. Delete `/internal/friend-requests` callers; the endpoint only exists on the
   runtime image. It is not exposed through the public Ingress. The `pkg/auth/token`
   `service_agent` addition is additive.
