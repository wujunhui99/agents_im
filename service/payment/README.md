# payment — merged payment service

One Go process (default HTTP `:8788`, optional payment.v1 gRPC `:9095`)
that consolidates three payment modules while keeping their schemas, state
machines, tables and internal tokens isolated:

| Module | Package | Owns | Schema / tables |
| --- | --- | --- | --- |
| Mailbox seat orders | `internal/mailpay` | one-time extra mailbox seat purchases (Waffo/Creem), mailbox grant fulfillment | `mailpay` (migration `046_mailpay.sql`, unchanged) |
| Entitlement subscriptions | `internal/subscription` | Agent/Mailbox seat subscriptions starter/plus/pro/max (Creem), identity/mailbox entitlement sync, reaper | `subscription` (migrations `054`-`056`, unchanged) |
| Credit top-ups | `internal/topup` | one-time credit top-ups (Creem/Waffo/Alipay), CreditService.Grant gRPC | `payment_topups`, `payment_events` (new migration `058_payment_consolidation.sql`) |

Shared infrastructure: `internal/config` (namespaced env loading),
`internal/server` (route composition + readiness aggregation),
`pkg/health`, and the same PostgreSQL DSN. The
`service/mailpay`, `service/subscription`, `service/auth`, Node
`payment/` and other old directories are intentionally left in place for the
main agent to remove/migrate; this service never imports them.

## Retired feature: legacy credit subscriptions

The old Node/Go `payment/` starter/pro **credit subscription** is retired. The
entitlement subscription service (`internal/subscription`) is the only
subscription product.

- `POST /api/payments/subscription` returns `410` `{"error":"credit_subscription_retired"}`; no provider checkout is created.
- The `payment.v1.Payment.CreateSubscription` RPC and its request message were removed from the proto/generated server.
- Creem `subscription.paid` and Waffo `subscription.activated`/`subscription.payment_succeeded` webhooks are verified, acknowledged `200` (ignored) and never grant credits. Unknown/unrelated events are also ignored after signature verification.
- Legacy `payment_topups` rows with `kind='subscription'` are never granted on completion events and `GET /api/payments/topups/{id}` returns `404` for them.
- `PAYMENT_IMPORT_LEGACY_DIR` import skips legacy subscription rows (counted as skipped) and still imports top-ups/events idempotently.
- Top-up config no longer reads `CREEM_SUBSCRIPTION_*` / `WAFFO_SUBSCRIPTION_*`; those product ids are not used by the top-up module.

## Directory layout

```
service/payment/
  main.go                        one process: HTTP + optional gRPC + subscription reaper + Alipay reconciler + graceful shutdown
  internal/config/               merged env loader + key namespacing
  internal/server/               composed HTTP mux, CORS/prefix stripping, /healthz, /readyz, /readyz/{module}
  internal/http/subscriptionbff/ human subscription BFF moved from api-gateway (plans/status/checkout/upgrade/cancel/resume/portal)
  internal/mailpay/              config, provider, payment, store, httpapi
  internal/subscription/         config, plans, provider, subscription, store, httpapi
  internal/topup/                config, money, provider, payment, store, creditclient, grpcserver, legacyimport, httpapi
  proto/payment/v1/payment.proto payment.v1 gRPC contract (CreateCheckout, GetTopup, GetPaymentConfig)
  pb/paymentv1/                  generated payment.v1 stubs
  Dockerfile                     build context = repository root
  .env.example                   key names and placeholders only
```

## HTTP routes

All routes are served by the one listener. `/payment-api` prefix is tolerated
for the top-up browser paths (same as before; ingress strips it).

### Health / readiness (no auth)

- `GET /healthz` — combined liveness with per-module summaries (`modules.mailpay`, `modules.subscription`, `modules.topup` including the top-up provider/strategy/pricing view; no secrets).
- `GET /readyz` — aggregated readiness: every module's required checks prefixed with the module name (`mailpay_postgres`, `mailpay_providers`, `subscription_postgres`, `subscription_products`, `topup_postgres`, `topup_provider`). `503` if any module is not ready.
- `GET /readyz/mailpay` — mailpay DB ping + at least one configured provider.
- `GET /readyz/subscription` — subscription DB ping + all four plan products.
- `GET /readyz/topup` — top-up DB ping + active router config valid and selected provider available.

### Mailpay internal API (Bearer `MAILPAY_INTERNAL_TOKEN`, unknown JSON fields rejected, 1 MiB limit)

| New path | Replaces old path |
| --- | --- |
| `GET /internal/mailpay/catalog` | `GET /internal/catalog` |
| `POST /internal/mailpay/orders` | `POST /internal/orders` |
| `GET /internal/mailpay/orders/{id}` | `GET /internal/orders/{id}` |

Payloads and response shapes are unchanged from `service/mailpay/README.md`
(order state machine, integer-cent amount validation, idempotent grant key).
Webhooks (no Bearer; provider signature):
`POST /mailpay/webhook/waffo|creem` and `POST /api/mailpay/webhook/waffo|creem`.

### Subscription internal API (Bearer `SUBSCRIPTION_INTERNAL_TOKEN`, unknown JSON fields rejected, 1 MiB limit)

| New path | Replaces old path |
| --- | --- |
| `GET /internal/subscription/catalog` | `GET /internal/catalog` |
| `POST /internal/subscription/checkout` | `POST /internal/checkout` |
| `GET /internal/subscription/subscription?owner_account_id=hum_...` | `GET /internal/subscription` |
| `POST /internal/subscription/upgrade` | `POST /internal/upgrade` |
| `POST /internal/subscription/cancel` | `POST /internal/cancel` |
| `POST /internal/subscription/resume` | `POST /internal/resume` |
| `POST /internal/subscription/portal` | `POST /internal/portal` |

Payloads/response shapes and the reaper/sync state machine are unchanged from
`service/subscription/README.md`. Webhook (Creem signature):
`POST /webhook/creem`, `POST /subscription/webhook/creem`,
`POST /api/subscription/webhook/creem` (all aliases kept; no redirects) and
the new gateway path `POST /c/payment/webhook/subscription/creem`.

### Subscription BFF (human-authenticated; gateway injects `X-Agents-*` claims)

Moved from `service/api-gateway/internal/http/subscription` into
`internal/http/subscriptionbff`. `internal/server` wraps the composed handler in
`domainhttp.TrustedIdentity` so the moved handlers read the gateway's
authenticated claims without re-validating JWTs. Route auth/roles/rate limits
remain enforced by api-gateway according to `deploy/k8s/routes.yaml`.

- `GET /c/payment/subscription/plans` (public catalog)
- `GET /c/payment/subscription` (subscription projection + agent/mailbox usage)
- `POST /c/payment/subscription/checkout`
- `POST /c/payment/subscription/upgrade`
- `POST /c/payment/subscription/cancel`
- `POST /c/payment/subscription/resume`
- `POST /c/payment/subscription/portal`

Before activation, `POST /c/payment/subscription/cancel` abandons the pending
checkout locally: it marks the row `canceled` and clears `checkout_url` without
calling Creem or syncing entitlements (Creem has no cancel-checkout endpoint),
and `GET /c/payment/subscription` returns `subscription: null` because canceled/
expired checkout rows that never linked to a provider subscription are hidden.
The row is retained so a late `subscription.active`/`subscription.paid` webhook
for a checkout completed in the hosted page still activates the subscription.
Canceling an active subscription keeps the period-end scheduled-cancel behavior.

The BFF calls this process's subscription internal API over
`SUBSCRIPTION_URL`; when unset it self-calls
`http://127.0.0.1:${PAYMENT_HTTP_PORT:-8788}` (per request, after the HTTP
listener starts). Identity lookups use `IDENTITY_RPC_ENDPOINT` (falling back to
`AUTH_RPC_ENDPOINT`, default `127.0.0.1:9090`). Mailbox quota reads use
`MAILBOX_URL` and `MAILBOX_INTERNAL_TOKEN`. Missing tokens/endpoints surface as
explicit `503 SERVICE_UNAVAILABLE` (or startup failure for a malformed RPC
endpoint), never a fake success.

### Credit top-up browser API (unchanged paths; no internal Bearer)

- `POST /api/payments/checkout`
- `POST /api/payments/subscription` — **retired**, returns `410 credit_subscription_retired`
- `GET /api/payments/topups/{id}`
- `POST /api/payments/topups/{id}/sync`
- `POST /api/payments/webhook` (Waffo), `POST /api/payments/webhook/waffo`, `POST /api/payments/webhook/creem`, `POST /api/payments/webhook/alipay`
- `GET /api/payments/alipay/pay/{id}`, `GET /payment/success`
- Also accepted with the `/payment-api` prefix.

`GET /api/payments/alipay/pay/{id}`, `GET /c/payment/alipay/pay/{topup_id}` and
`GET /payment/success` are browser-facing navigation pages: failures render a
minimal HTML error page with the correct HTTP status (404 not found, 503
provider/service unavailable) instead of bare `text/plain`. JSON top-up APIs
keep their JSON error bodies, and the Alipay webhook keeps its plain-text
`success`/`fail` HTTP 200 response contract.

### New gateway payment paths (`proxy.payment` in `deploy/k8s/routes.yaml`)

These are aliases over the same module handlers (legacy paths above stay
available for compatibility):

- `POST /c/payment/topups` (same body/response as `POST /api/payments/checkout`)
- `GET /c/payment/topups/{topup_id}`
- `POST /c/payment/topups/{topup_id}/sync`
- `GET /c/payment/alipay/pay/{topup_id}`
- `POST /c/payment/webhook/topup/waffo|creem|alipay`
- `POST /c/payment/webhook/mailpay/waffo|creem`
- `POST /c/payment/webhook/subscription/creem`

### gRPC

- `payment.v1.Payment` on `:9095` when `PAYMENT_GRPC_PORT`/`GRPC_PORT` is non-zero (default `9095`; `0` disables): `CreateCheckout`, `GetTopup`, `GetPaymentConfig`. Health service registered. `CreateSubscription` is removed.
- `credit.v1.Credit.Grant` in `service/credit`: optional listener enabled when `GRPC_PORT` is set on the credit service; requires `x-internal-token` equal to `CREDIT_INTERNAL_TOKEN` (fails closed when unset). Payment connects with `PAYMENT_CREDIT_GRPC_TARGET` + `CREDIT_INTERNAL_TOKEN`.

## Configuration and key namespacing

Startup fails visibly if a required key is missing or invalid; errors name the
environment variable and never include values. Provider availability is
checked at startup: mailpay requires at least one usable provider (Waffo or
Creem), subscription requires complete Creem + four product ids, top-up
requires at least one usable provider. Readiness reports missing/unavailable
providers and invalid router config without falsely reporting ready.

### Key collision fix

`CREEM_API_KEY` / `CREEM_WEBHOOK_SECRET` (and `WAFFO_*`) existed in both the
mailpay and subscription Secrets with different values; Kubernetes `envFrom`
would overwrite one with the other. In this service:

| Store | Creem keys | Waffo keys |
| --- | --- | --- |
| mailpay | `MAILPAY_CREEM_API_KEY`, `MAILPAY_CREEM_WEBHOOK_SECRET`, `MAILPAY_CREEM_MAIL_PRODUCT_ID`, `MAILPAY_CREEM_API_BASE_URL`, `MAILPAY_CREEM_ENV` | `MAILPAY_WAFFO_MERCHANT_ID`, `MAILPAY_WAFFO_PRIVATE_KEY`, `MAILPAY_WAFFO_STORE_ID`, `MAILPAY_WAFFO_MAIL_PRODUCT_ID`, `MAILPAY_WAFFO_WEBHOOK_ENV`, `MAILPAY_WAFFO_WEBHOOK_PUBLIC_KEY`, `MAILPAY_WAFFO_API_BASE_URL` |
| subscription | `SUBSCRIPTION_CREEM_API_KEY`, `SUBSCRIPTION_CREEM_WEBHOOK_SECRET`, `SUBSCRIPTION_CREEM_API_BASE_URL`, `SUBSCRIPTION_CREEM_ENV` | — (Creem only) |
| top-up | bare `CREEM_API_KEY`, `CREEM_WEBHOOK_SECRET`, `CREEM_PRODUCT_ID`, `CREEM_API_BASE_URL` | bare `WAFFO_MERCHANT_ID`, `WAFFO_PRIVATE_KEY`, `WAFFO_STORE_ID`, `WAFFO_PRODUCT_ID`, `WAFFO_WEBHOOK_ENV`, `WAFFO_WEBHOOK_PUBLIC_KEY`, `WAFFO_API_BASE_URL` |

Mailpay/subscription **do not fall back** to bare `CREEM_*`/`WAFFO_*`; a
missing namespaced key makes that provider unavailable and fails startup when
no provider remains. Top-up keeps the bare names because that store owns them.

### Deployment key mapping (for the main agent's deploy changes)

Do not `envFrom` both `mailpay-prod` and `subscription-prod` directly. Map
via `secretKeyRef` (or create one combined Secret with renamed keys):

| New env | Source (existing Secret / ConfigMap) |
| --- | --- |
| `MAILPAY_CREEM_API_KEY` | `mailpay-prod` key `CREEM_API_KEY` |
| `MAILPAY_CREEM_WEBHOOK_SECRET` | `mailpay-prod` key `CREEM_WEBHOOK_SECRET` |
| `MAILPAY_CREEM_MAIL_PRODUCT_ID` | `mailpay-prod` key `CREEM_MAIL_PRODUCT_ID` |
| `MAILPAY_CREEM_ENV` | `mailpay-prod` key `CREEM_ENV` (or ConfigMap) |
| `MAILPAY_WAFFO_*` | `mailpay-prod` key `WAFFO_*` (same suffix; `WAFFO_MAIL_PRODUCT_ID` -> `MAILPAY_WAFFO_MAIL_PRODUCT_ID`) |
| `SUBSCRIPTION_CREEM_API_KEY` | `subscription-prod` key `CREEM_API_KEY` |
| `SUBSCRIPTION_CREEM_WEBHOOK_SECRET` | `subscription-prod` key `CREEM_WEBHOOK_SECRET` |
| `SUBSCRIPTION_CREEM_API_BASE_URL`, `SUBSCRIPTION_CREEM_ENV` | ConfigMap `CREEM_API_BASE_URL`, `CREEM_ENV` (or defaults) |
| `CREEM_*`, `WAFFO_*`, `ALIPAY_*` (bare) | existing top-up/payment ConfigMap/Secret |
| `MAILPAY_INTERNAL_TOKEN`, `SUBSCRIPTION_INTERNAL_TOKEN`, `IDENTITY_INTERNAL_TOKEN`, `MAILBOX_GRANT_TOKEN`, `CREDIT_INTERNAL_TOKEN`, `DATABASE_URL` | `agents-im-secrets` |
| `MAILBOX_INTERNAL_TOKEN` | mailbox internal read token for the subscription BFF (keep distinct from `MAILBOX_GRANT_TOKEN`) |
| `IDENTITY_RPC_ENDPOINT` (or `AUTH_RPC_ENDPOINT`) | identity/auth RPC Service address, e.g. `auth:9090`; default `127.0.0.1:9090` |
| `SUBSCRIPTION_URL` | optional; leave empty to self-call `http://127.0.0.1:${PAYMENT_HTTP_PORT:-8788}` (do not keep the retired `http://subscription:8792`) |
| `MAILBOX_URL`, `IDENTITY_INTERNAL_URL`, `SUBSCRIPTION_PUBLIC_BASE_URL`, `SUBSCRIPTION_PRODUCT_*`, `SUBSCRIPTION_RECONCILE_INTERVAL`, `MAILPAY_*` pricing/public URLs | ConfigMap / existing mailpay env |
| `PAYMENT_HTTP_PORT` | `8788` (falls back to `PORT`, default 8788) |
| `PAYMENT_GRPC_PORT` | `9095` (falls back to `GRPC_PORT`, default 9095; 0 disables) |

Other runtime keys: `MAILPAY_PUBLIC_BASE_URL`, `MAILPAY_SUCCESS_URL_TEMPLATE`,
`MAILPAY_UNIT_PRICE_CENTS`, `MAILPAY_MIN_QUANTITY`, `MAILPAY_MAX_QUANTITY`,
`MAILPAY_TERM_MONTHS`, `MAILPAY_CURRENCY` (USD),
`MAILPAY_WAFFO_WEBHOOK_ENV`/`MAILPAY_CREEM_ENV`,
`MAILPAY_WAFFO_WEBHOOK_PUBLIC_KEY`, `MAILPAY_WAFFO_API_BASE_URL`,
`MAILPAY_CREEM_API_BASE_URL`, `CORS_ORIGIN`, `SUCCESS_URL_UAT`,
`SUCCESS_URL_PROD`, `PAYMENT_PUBLIC_BASE_PATH` (default `/payment-api`),
`PAYMENT_ROUTER_CONFIG_DIR`/`PAYMENT_CONFIG_DIR` (default
`/config/payment-router`), top-up ConfigMap files (`provider`, `strategy`,
`usd_to_cny`, `points_per_usd`, `max_topup_usd`,
`checkout_expires_seconds`, `creem_product_id`, `waffo_product_id`,
`waffo_webhook_env`, Alipay fields).

Key behavior changes to document/deploy:
- Top-up `waffo_webhook_env`/`WAFFO_WEBHOOK_ENV` must be explicit `prod` or `test`; it no longer silently defaults to `test`.
- Top-up Waffo/Creem product ids have no hardcoded UAT default; missing ids fail at provider creation/checkout explicitly.
- Top-up `PAYMENT_DATABASE_URL` is accepted as an alias for `DATABASE_URL`, but if both are set they must be identical (startup error otherwise).

### Gateway/service caller updates (main agent)

- Mailpay clients (`service/api-gateway/internal/http/mail/mailpay_client.go`,
  `service/mcp-gateway/internal/backend/billing.go`): change
  `/internal/catalog` -> `/internal/mailpay/catalog`,
  `/internal/orders` -> `/internal/mailpay/orders`,
  `/internal/orders/{id}` -> `/internal/mailpay/orders/{id}`.
- Subscription client (`service/api-gateway/internal/http/subscription/subscription_client.go`):
  change all internal paths to the `/internal/subscription/...` group listed above.
- Point `MAILPAY_URL` and `SUBSCRIPTION_URL` at the one merged Service (e.g. `http://payment:8788`) and keep their separate tokens.
- Keep external webhook URLs as-is: mailpay `/api/mailpay/webhook/waffo|creem`, subscription `/api/subscription/webhook/creem` (or `/webhook/creem`), top-up `/api/payments/webhook*`; no redirects were introduced.
- The merged Deployment needs HTTP port 8788 and optionally gRPC 9095; probes can use `/healthz` and `/readyz` (or per-module `/readyz/{module}`). Credit Deployment needs `GRPC_PORT` (e.g. `9095`) and a gRPC Service port for `CreditService.Grant`; point `PAYMENT_CREDIT_GRPC_TARGET` at it.

## Database migrations

- Existing `046_mailpay.sql`, `054_subscription.sql`,
  `055_agent_plan_entitlements.sql`, `056_mailbox_owner_plan.sql` are untouched;
  schemas `mailpay` and `subscription` stay independent.
- New `db/migrations/058_payment_consolidation.sql` creates the top-up ledger
  `payment_topups` and dedupe table `payment_events` (renumbered from the
  payment-go branch's conflicting `044_payment_go.sql`; all DDL idempotent,
  unqualified table names so the existing `search_path` selects `uat`/`public`,
  grants to `agents_im_uat`/`agents_im` when present). `kind` retains the
  historic `subscription` value for old rows, but the service only creates and
  serves `topup` rows.
- Credit changes: added `service/credit/proto/credit/v1/credit.proto`,
  `service/credit/pb/creditv1/`, `service/credit/internal/grpcserver/`, and an
  optional `GRPC_PORT` gRPC listener in `service/credit/main.go` exposing
  `CreditService.Grant` (same validated GrantInput/transaction as REST; REST is
  unchanged; gRPC requires `x-internal-token` = `CREDIT_INTERNAL_TOKEN`).

## Verification

```bash
gofmt -l service/payment service/credit
go build ./service/payment ./service/credit
go test ./service/payment/... -count=1
go test ./service/credit/... -count=1
```

Tests are offline (no DB/network; provider tests use local `httptest` /
fake transports; sync/grant tests use local stubs). Optional Postgres
integration tests for module stores remain skipped without `*_TEST_DATABASE_URL`.

## Known limitations / risks

- Top-up Creem provider remains restricted to the Creem **test** API
  (`https://test-api.creem.io`) and Alipay remains restricted to its sandbox
  gateway, inherited from `origin/feat/payment-go`; production top-up payments
  need an explicit decision/change before enabling those providers live.
- The payment.v1 gRPC listener is cluster-internal with no auth (inherited from
  the payment-go branch); restrict it with Kubernetes network policy/Service
  exposure. Credit gRPC requires the internal token.
- No real provider/live payment E2E was run; no Postgres migration was applied
  (migration was not executed here; verify with the repo migration runner).
- `deploy/**`, `.woodpecker/**`, `scripts/services.json`, gateway code,
  frontend and top-level docs were intentionally not changed in this subagent
  task; the main agent owns integration.
- The old service directories (`service/mailpay`, `service/subscription`,
  `payment/`) remain and are not referenced by `service/payment`.
