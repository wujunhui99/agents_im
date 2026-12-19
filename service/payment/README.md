# payment-go — Go payment BFF (UAT)

This service is the Go rewrite of the existing Node/TypeScript `payment/` BFF.
It supports three merchants of record behind one static router:

- **Creem** — test API only (`https://test-api.creem.io`), one-time top-ups
  (`custom_price`) and Starter/Pro subscriptions.
- **Waffo Pancake** — direct HTTP protocol port (RSA-SHA256 request signing,
  anonymous top-up checkout, authenticated subscription checkout + session
  token, webhook RSA signature verification). No Node sidecar.
- **Alipay** — `alipay.trade.page.pay` sandbox webpay (CNY), **one-time top-ups
  only**. Selecting Alipay for a subscription returns
  `400 alipay_subscription_unsupported`; it never silently falls back.

The old Node `payment/` directory, its UAT Deployment and its JSON PVC are kept
for comparison and rollback. The active UAT frontend is `payment-go-uat`
(`deploy/k8s/payment-go-uat.yaml`); production `deploy/k8s/payment.yaml` was not
changed.

## Layout

| Path | Purpose |
| --- | --- |
| `main.go` | env wiring, provider construction, Postgres + HTTP + gRPC servers, graceful shutdown |
| `internal/config` | env/ConfigMap loading, pricing and product ids |
| `internal/money` | integer-cent USD parsing, legacy points conversion, exact USD→CNY rounding, 36-month expiry |
| `internal/provider` | `Provider` interface, `Creem`, `Waffo`, `Alipay`, static `Router` |
| `internal/store` | PostgreSQL repository (`payment_topups`, `payment_events`) |
| `internal/payment` | checkout/webhook orchestration + credit grant boundary |
| `internal/httpapi` | browser/webhook HTTP edge (preserves the existing paths) |
| `internal/grpcserver` | `payment.v1.Payment` gRPC server |
| `internal/creditclient` | `CreditService.Grant` gRPC client |
| `internal/legacyimport` | optional idempotent read-only import of old `topups.json`/`events.json` |
| `proto/payment/v1/payment.proto` | private payment gRPC contract |
| `pb/paymentv1` | generated protobuf/gRPC code |

The credit-side contract lives in `service/credit/proto/credit/v1/credit.proto`
with generated code in `service/credit/pb/creditv1`; the `CreditService.Grant`
implementation is `service/credit/internal/grpcserver`.

Generate stubs from the repo root:

```sh
protoc -I service/payment/proto --go_out=. --go_opt=module=github.com/wujunhui99/agents_im \
  --go-grpc_out=. --go-grpc_opt=module=github.com/wujunhui99/agents_im payment/v1/payment.proto
protoc -I service/credit/proto --go_out=. --go_opt=module=github.com/wujunhui99/agents_im \
  --go-grpc_out=. --go-grpc_opt=module=github.com/wujunhui99/agents_im credit/v1/credit.proto
```

## HTTP edge (browser + MoR webhooks)

Ingress strips `/payment-api`; the router also accepts the prefixed paths
directly. Existing paths are kept:

| Method + path | Behaviour |
| --- | --- |
| `POST /api/payments/checkout` | `{buyer_identity, buyer_email?, amount_usd?, credit_amount?, environment?, origin?}` → `{topup_id, checkout_url, expires_at, amount_usd, amount_cny, credit_amount, currency, provider}` |
| `POST /api/payments/subscription` | `{buyer_identity, buyer_email?, plan: starter\|pro, environment?, origin?}` → checkout response; Alipay → 400 explicit error |
| `GET /api/payments/topups/:id` | legacy camelCase top-up record (plus `currency` and `amountCny`) |
| `POST /api/payments/topups/:id/sync` | Alipay active `alipay.trade.query` reconciliation |
| `POST /api/payments/webhook` | Waffo (`X-Waffo-Signature`) |
| `POST /api/payments/webhook/waffo` | Waffo alias |
| `POST /api/payments/webhook/creem` | Creem HMAC (`creem-signature`) |
| `POST /api/payments/webhook/alipay` | Alipay form notification (RSA2); always HTTP 200 plain text `success`/`fail` |
| `GET /api/payments/alipay/pay/:id` | Alipay auto-submitting **POST** form page (the returned `checkout_url`) |
| `GET /payment/success` | legacy success page |
| `GET /healthz` (externally `/payment-api/healthz`) | non-secret provider/strategy/currency/pricing view |

`/healthz` includes `provider`, `strategy`, `config_source`,
`provider_available`, `usd_to_cny`, `points_per_usd`, `currency`,
`provider_currency` (`creem:USD`, `waffo:USD`, `alipay:CNY`), `providers` and
`available_providers`. It never returns credentials.

Legacy compatibility:

- `amount_usd` takes precedence; `credit_amount` (points at the old
  100 points/USD) is still accepted and re-priced at the configured ratio.
- Success URL selection keeps the Node behaviour: `Origin: https://uat.agtim.xyz`
  → `SUCCESS_URL_UAT`; `Origin: https://agtim.xyz` → `SUCCESS_URL_PROD`; else by
  request `environment`. The UAT Deployment sets both to the UAT URL.
- Waffo dedupe keys stay `eventType:eventId`; Creem stays `creem:<eventId>`;
  credit idempotency keys stay `waffo:<eventId>` / `creem:<eventId>`.
- Provider mismatch webhooks are rejected (`provider_mismatch`); duplicate
  events are acknowledged without granting again; in-flight duplicates get 503.

### Pricing

- `1 USD = 200 points` (`points_per_usd` from ConfigMap).
- `USD→CNY = 6.70` (`usd_to_cny` from ConfigMap), applied with exact integer
  arithmetic and round-half-up to 2 decimal CNY. Example: $1.05 → ¥7.04.
- Alipay charges `amount_cny`; points remain `USD cents * points_per_usd / 100`.
- Creem/Waffo charge USD; Alipay charges CNY. Values are snapshotted on each
  top-up row (`amount_usd`, `amount_cny`, `currency`, `points_per_usd`,
  `usd_to_cny`).

### Static router / admin switch

The router is static: only `strategy: single` is accepted (no country/amount/AB
routing). `provider` and `strategy` files are read from
`PAYMENT_ROUTER_CONFIG_DIR` on every checkout, so an admin switch takes effect
on the very next request without a restart. Missing credentials for the selected
provider fail loudly (`503 payment_provider_unavailable`), never fall back.

Admin Console still calls `GET`/`PUT /admin/payment/router` on api-gateway,
which patches `ConfigMap/agents-im-payment-router-uat`. The gateway validation
and web UI now accept `creem`, `waffo` and `alipay`; availableProviders
includes all three. Webhooks continue to be handled by their own provider after
a switch, so checkouts started before a switch still complete.

## Providers

### Creem (port of the Node REST semantics)

- `POST {base}/v1/checkouts` with `x-api-key`; test base only
  (`https://test-api.creem.io`, non-HTTPS/non-test refused).
- Top-up body: `{request_id, product_id, units:1, custom_price:<integer cents>, success_url, metadata, customer?}`.
- Subscription body: plan product id, no `custom_price`.
- Webhook: HMAC-SHA256 over the raw body from `creem-signature`
  (`sha256=` prefix accepted, timing-safe compare). Handles
  `checkout.completed` (topup ID from `metadata.topup_id` / `object.request_id`)
  and `subscription.paid` (owner/points metadata, period end from
  `current_period_end_date` or `last_transaction.period_end`). Other events are
  acknowledged and deduped only.

### Waffo (direct Go HTTP implementation)

- Uses `POST /v1/actions/checkout/create-session` for top-ups (anonymous) and
  authenticated subscriptions via `/v1/actions/auth/issue-session-token` +
  `create-session`; the subscription URL gets `#token=<token>`.
- Request headers: `X-Merchant-Id`, `X-Timestamp` (seconds),
  `X-Signature` = RSA-SHA256 PKCS#1 v1.5 over
  `POST\n<path>\n<timestamp>\n<base64(sha256(body))>`, and
  `X-Idempotency-Key` = hex sha256 of
  `merchantId:path:body:<floor(timestamp/60)>`.
- Webhook: `X-Waffo-Signature: t=<ms>,v1=<base64 rsa sig>` over `<t>.<rawbody>`
  with a 5-minute tolerance; verifies the built-in Waffo test/prod public key
  (overridable via `WAFFO_WEBHOOK_PUBLIC_KEY`), then checks store id and
  `mode`. Handles `order.completed`, `subscription.activated`,
  `subscription.payment_succeeded`; date-only `currentPeriodEnd` maps to
  `23:59:59.999Z` (legacy behaviour).
- Implemented from `payment/node_modules/@waffo/pancake-ts@0.6.0` dist/docs;
  request/response field names are camelCase exactly as the SDK sends them.

### Alipay (sandbox webpay, one-time CNY top-ups)

- Contract from `~/.agents/skills/alipay-aipay` (`alipay.trade.page.pay`,
  `alipay.trade.query`, `notifications.md`): RSA2 signatures, `biz_content`
  with `out_trade_no`, `total_amount` (CNY, 2dp), `subject`,
  `product_code=FAST_INSTANT_TRADE_PAY`, `notify_url`, `return_url`.
- Because page-pay must be submitted as a **POST form**, checkout_url points to
  our `/payment-api/api/payments/alipay/pay/:id` page which renders an
  auto-submitting POST form to the sandbox gateway (`openapi-sandbox.dl.alipaydev.com`;
  any other gateway is refused for this UAT rollout).
- Notification: parses form-urlencoded POST, RSA2-verifies every field, checks
  runtime `app_id` and `seller_id`/`seller_email`, requires
  `TRADE_SUCCESS`/`TRADE_FINISHED`, rejects refund/close markers
  (`out_biz_no`, `gmt_refund`, `refund_fee`), validates `total_amount`
  precision, returns `success`/`fail` as text. The service owner compares the
  notified CNY amount with the stored `amount_cny` before granting.
- Active query: `alipay.trade.query` with response-node signature verification
  and amount/order checks; the reconciler polls pending Alipay top-ups every
  `alipay_query_interval_seconds`, and `POST .../topups/:id/sync` triggers it.
- **Do not deliver Starter/Pro via Alipay.** Recurring selection returns
  `alipay_subscription_unsupported`.
- Sandbox state: the repo has no `.alipay-sandbox.json`; no sandbox account
  credentials were available during this implementation. RSA2 signing,
  notification verification, query response verification and the form flow are
  covered by unit tests with generated keys, but a live sandbox payment was
  **not** executed. The UAT manifest optionally reads a secret `alipay-uat`
  (`ALIPAY_APP_ID`, `ALIPAY_SELLER_ID`, `ALIPAY_APP_PRIVATE_KEY`,
  `ALIPAY_PUBLIC_KEY`). Until it exists, switching to Alipay yields an explicit
  `503 payment_provider_unavailable` instead of a fake success.

## Configuration (UAT)

Non-secret values live in `ConfigMap/agents-im-payment-router-uat`
(`deploy/k8s/payment-uat.yaml`) and are mounted as files at
`/config/payment-router`; `internal/config` reads a file first, then an env var
fallback. The Go Deployment mounts the **whole** ConfigMap so every key below is
available as a file.

| ConfigMap key | Value / meaning |
| --- | --- |
| `provider` | `creem` (UAT default), `waffo`, `alipay` — hot-read per checkout |
| `strategy` | `single` only |
| `usd_to_cny` | `6.70` (configurable; not hardcoded in logic) |
| `points_per_usd` | `200` |
| `max_topup_usd` | `500` |
| `checkout_expires_seconds` | `7200` |
| `creem_api_base_url` | `https://test-api.creem.io` |
| `creem_product_id`, `creem_subscription_starter_id`, `creem_subscription_pro_id` | Creem test product ids |
| `waffo_product_id`, `waffo_subscription_starter_id`, `waffo_subscription_pro_id`, `waffo_webhook_env` | Waffo ids / `test` |
| `alipay_gateway_url`, `alipay_notify_url`, `alipay_return_url`, `alipay_subject`, `alipay_query_interval_seconds` | Alipay sandbox endpoints + active query interval |
| `alipay_app_id`, `alipay_seller_id`, `alipay_seller_email` | optional non-secret identifiers (may come from `alipay-uat` Secret until provisioned) |

Secrets stay in existing Kubernetes Secrets (never in git): `CREEM_API_KEY`,
`CREEM_WEBHOOK_SECRET`, `WAFFO_MERCHANT_ID`, `WAFFO_PRIVATE_KEY`,
`WAFFO_STORE_ID`, `ALIPAY_APP_PRIVATE_KEY`, `ALIPAY_PUBLIC_KEY`,
`CREDIT_INTERNAL_TOKEN`, and `PAYMENT_DATABASE_URL` (from
`agents-im-secrets-uat` key `CREDIT_DATABASE_URL`).

Other runtime env: `PORT` (8788), `GRPC_PORT` (9095),
`PAYMENT_CREDIT_GRPC_TARGET` (`credit-uat.agents-im.svc.cluster.local:9095`),
`PAYMENT_PUBLIC_BASE_PATH` (`/payment-api`), `CORS_ORIGIN`, `SUCCESS_URL_UAT`,
`SUCCESS_URL_PROD`, `PAYMENT_ROUTER_CONFIG_DIR`.

## PostgreSQL persistence

Migration: `db/migrations/044_payment_go.sql` (next after 043). Tables are
**unqualified** so the existing `search_path` decides the schema (UAT role
`agents_im_uat` → `uat`; production role → `public`).

- `payment_topups`: `id`, `kind`, `plan`, buyer, `amount_usd`, `amount_cny`,
  `currency`, `points_per_usd`, `usd_to_cny`, `credit_amount`, `environment`,
  `status`, `checkout_url`, `expires_at`, `order_id`, `payment_id`,
  `provider`, `provider_session_id`, `provider_metadata` jsonb, timestamps.
- `payment_events`: `dedupe_key` PK (Waffo `eventType:eventId`, Creem
  `creem:<eventId>`, Alipay `alipay:notify:<notify_id>`), provider, event
  type/id, top-up id, `status processing|processed`, attempts, claimed/processed
  timestamps.

Idempotency: `ClaimEvent` inserts with `ON CONFLICT DO NOTHING` and locks the
existing row; processed → ack, processing inside 2 min → 503 webhook_in_progress,
stale claim → takeover. Credit grants use the stable provider+event id as the
gRPC idempotency key. `FinishEvent` marks the top-up completed and the event
processed in one transaction; a crash between the grant and finish is retried
with the same credit idempotency key. No JSON ledger, no emptyDir/PVC is used by
the Go service. Source: `internal/store/postgres.go`.

### Migration up / down / rollback

Reported before any UAT apply (do not run until reviewed):

```sql
-- up: run as the UAT role whose search_path=uat (single transaction)
\i db/migrations/044_payment_go.sql
-- equivalent: psql "$UAT_DATABASE_URL" -v ON_ERROR_STOP=1 -1 -f db/migrations/044_payment_go.sql

-- down (only after stopping the Go payment service and confirming no writes):
drop table if exists payment_events;
drop table if exists payment_topups;
```

`044` only creates new tables/indexes/grants; it does not modify existing
tables or the Node JSON PVC. **Rollback order**: point the UAT Ingress backend
back to `payment-bff-uat:8788` → scale `payment-go-uat` to 0 → (optional)
revert the credit-uat GRPC_PORT hunks. The 044 tables can stay (Node ignores
them); only run the two `drop table` statements after Go is stopped and the
Node rollback is confirmed. Re-applying `044` twice is idempotent.

### Legacy JSON compatibility import

The Go Deployment mounts the old `payment-bff-uat-data` PVC read-only at
`/app/legacy` and sets `PAYMENT_IMPORT_LEGACY_DIR=/app/legacy`. On startup the
service reads (never writes) the old `topups.json` / `events.json` and inserts
rows with `ON CONFLICT DO NOTHING`. Missing `provider` defaults to Waffo (legacy
records predate the field); old dedupe keys are preserved as processed. If the
PVC is absent the import is skipped. This keeps old top-up lookups and replayed
webhooks idempotent while both BFFs remain deployable.

## gRPC

- `payment.v1.Payment` (`service/payment/proto/payment/v1/payment.proto`):
  `CreateCheckout`, `CreateSubscription`, `GetTopup`, `GetPaymentConfig` on
  `payment-go-uat:9095` (cluster-only Service; no Ingress).
- `credit.v1.Credit` (`service/credit/proto/credit/v1/credit.proto`):
  `Grant`, wrapping the same validated `GrantInput`/Postgres transaction as the
  existing REST `POST /admin/credit/grant`. `X-Internal-Token` equivalent
  metadata `x-internal-token` is required (fails closed when unset).
- Credit gRPC is additive: production `deploy/k8s/uat.yaml` is UAT-only changed
  with `GRPC_PORT=9095` and a grpc Service port; production credit Deployment
  has no `GRPC_PORT`, so it keeps listening on the exact previous REST surface.
  Rollback = remove the UAT env/Service port (old REST admin API is unchanged).
- Payment→credit no longer uses the credit admin HTTP endpoint; old Node
  payment still uses HTTP (`CREDIT_ADMIN_URL*`) and is untouched.

## Tests

Targeted only (per AGENTS.md), packages changed + direct dependencies:

```sh
go test ./service/payment/... ./service/credit/internal/grpcserver ./service/api-gateway/internal/http/admin/... -count=1
go test -tags integration ./service/payment/internal/store -count=1   # needs DATABASE_URL + migration 044
```

Coverage: money rounding (6.70, half-up, configurable rate, legacy amount),
router hot switch/unavailable/invalid strategy, Creem checkout/HMAC/subscription,
Waffo RSA request signing + idempotency key + auth checkout + webhook
verification/parse, Alipay RSA2 page form/notify/query, service routing switch,
provider mismatch, webhook idempotency + credit failure retry, Alipay amount
check, active query sync, gRPC credit grant (bufconn) and admin switch helper.
The Postgres store integration test (webhook claim/replay/stale takeover) needs a
database and is skipped without `DATABASE_URL`.

## UAT deployment / rollback

Only UAT is changed: `deploy/k8s/payment-go-uat.yaml` (new Go Deployment +
Service), `deploy/k8s/payment-uat.yaml` (ConfigMap keys + UAT Ingress backend),
`deploy/k8s/uat.yaml` (credit-uat `GRPC_PORT` + grpc port). Production
`deploy/k8s/payment.yaml` and production credit are not touched. CI
`.woodpecker/payment-go.yaml` builds/pushes `payment-go` from the UAT integration
branch and only runs `kubectl set image deploy/payment-go-uat`.

One-time UAT order:

1. **Report migration up/down/rollback, then apply 044** to the UAT schema
   (`agents_im_secrets` role with `search_path=uat`, not production).
2. Apply the updated `deploy/k8s/payment-uat.yaml` and
   `deploy/k8s/uat.yaml` credit-uat hunks, then
   `kubectl apply -f deploy/k8s/payment-go-uat.yaml`.
3. Let CI set the image (or `kubectl -n agents-im set image
   deploy/payment-go-uat payment-go=...:$SHA`) and wait for rollout. Check
   `kubectl -n agents-im get pods -l app=payment-go-uat` (1/1) and
   `GET https://uat.agtim.xyz/payment-api/healthz` for provider/strategy and
   currency/rate config.
4. Verify Creem (test mode), Waffo (test store) checkout URLs; switch provider
   via Admin Console and confirm the next checkout changes; replay an old
   top-up/webhook (legacy import + credit idempotency).
5. Alipay sandbox credentials are not present in the repo; until `alipay-uat`
   is provisioned, only switch-to-Alipay availability/health + explicit error
   semantics can be verified. No live/sandbox money was moved by these tests.

Useful UAT smoke commands (safe: health + a Creem test checkout; never a live
payment):

```sh
curl -fsS https://uat.agtim.xyz/payment-api/healthz | jq '{provider,strategy,usd_to_cny,points_per_usd,currency,provider_currency,provider_available}'
curl -fsS -X POST https://uat.agtim.xyz/payment-api/api/payments/checkout \
  -H 'Content-Type: application/json' -H 'Origin: https://uat.agtim.xyz' \
  -d '{"buyer_identity":"hum_uat_smoke","amount_usd":"1.05","environment":"uat"}' | jq '{topup_id,provider,currency,amount_usd,amount_cny,credit_amount,checkout_url}'
curl -fsS https://uat.agtim.xyz/payment-api/api/payments/topups/<topup_id> | jq '{status,provider,creditAmount,amountCny}'
# Admin switch (authenticated admin token is held by the operator/browser):
#   PUT /admin/payment/router {"provider":"waffo"} then repeat checkout → provider must change.
```

Rollback: point `Ingress/agents-im-uat-payment` backend to
`payment-bff-uat:8788` (Node) and `kubectl scale deploy/payment-go-uat --replicas=0`;
the old PVC and Node Deployment were left intact. Optional: remove credit-uat
`GRPC_PORT`/grpc port. Never push main/release.
