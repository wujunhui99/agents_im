# agents-im payment BFF

Node/TypeScript BFF for credit top-ups and subscriptions. It supports two
merchants of record behind one **static** `PaymentRouter`:

- **Waffo Pancake** — the existing checkout/subscription flow.
- **Creem** — UAT test mode only, using `https://test-api.creem.io` (the
  provider refuses any non-test API base URL).

The router selects exactly one active provider from configuration. No country,
amount or A/B routing strategy is implemented; `strategy: single` is the seam a
future strategy would extend.

## Source layout

| File | Purpose |
| --- | --- |
| `src/server.ts` | Env wiring, provider construction, process listen |
| `src/app.ts` | Express HTTP surface, JSON ledger, webhook dispatch, credit-admin grant |
| `src/providers/types.ts` | Provider port + normalized webhook events + shared contracts |
| `src/providers/waffo.ts` | Waffo checkout + `X-Waffo-Signature` webhook parsing |
| `src/providers/creem.ts` | Creem test checkout + `creem-signature` HMAC webhook parsing |
| `src/providers/router.ts` | `PaymentRouter`: ConfigMap file → env → default, unknown value fails loud |
| `src/client.ts` | Lazy Waffo SDK client (does not crash the BFF when only Creem is configured) |

## Payment router configuration

The BFF reads the router files **on every checkout** (no restart required after
the ConfigMap changes):

- `PAYMENT_ROUTER_CONFIG_DIR` (default `/config/payment-router`) containing
  - `provider` — `creem` or `waffo`
  - `strategy` — optional, only `single` is accepted
- if `provider` is missing, fall back to `PAYMENT_PROVIDER`
- otherwise the code default is `waffo` (safe for the unchanged production
  deployment); the **UAT ConfigMap explicitly sets `creem`**

The UAT ConfigMap is `agents-im-payment-router-uat` in namespace `agents-im`
(see `deploy/k8s/payment-uat.yaml`). Admin Console reads/writes it through
`GET`/`PUT /admin/payment/router`; the API gateway merges only `provider` and
`strategy`, preserves other keys, and audits the change. The only Role that can
write this ConfigMap is bound to `agents-im-payment-router-uat`; production's
default ConfigMap name (`agents-im-payment-router`) is intentionally not
writable by the shared `agents-im-admin` ServiceAccount.

An unknown provider or non-`single` strategy makes checkout fail with HTTP 503
`payment_router_config_error` (and `/healthz` reports `router_error`); it never
silently falls back. A selected provider without credentials fails with
`payment_provider_unavailable`.

## Endpoints

- `POST /api/payments/checkout` — body `{ buyer_identity, buyer_email?, amount_usd?, credit_amount?, environment? }`.
  `amount_usd` is 1–500 USD with at most two decimals (cap via `MAX_TOPUP_USD`);
  the legacy `credit_amount` points field is still accepted for old browser
  bundles. Returns `{ topup_id, checkout_url, expires_at, amount_usd,
  credit_amount, provider }`. The server owns the amount; 1 USD = 200 points by
  default (`CREDIT_POINTS_PER_USD`).
- `POST /api/payments/subscription` — body `{ buyer_identity, buyer_email?,
  plan: "starter" | "pro", environment? }`; returns `{ topup_id, checkout_url,
  expires_at, provider }`.
- `GET /api/payments/topups/:id` — includes `provider`, `providerSessionId` and
  non-secret `providerMetadata`.
- `POST /api/payments/webhook` — Waffo (existing path), `X-Waffo-Signature`.
- `POST /api/payments/webhook/creem` — Creem, `creem-signature` HMAC-SHA256
  over the raw body.
- `GET /healthz` — includes `provider`, `strategy`, `config_source` and
  `provider_available` (never credentials).
- `GET /payment/success` — plain success page.

Both checkout endpoints keep the existing URLs and `success_url`/CORS/origin
allowlist behavior. `environment` chooses the success URL/credit ledger (`uat`
vs `prod`); the request `Origin` still wins.

## Waffo environment

Only these two values are required by the Waffo SDK; if absent the Waffo
provider is simply not constructed:

```bash
WAFFO_MERCHANT_ID=MER_...
WAFFO_PRIVATE_KEY="-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"
WAFFO_STORE_ID=STO_...
WAFFO_PRODUCT_ID=PROD_...                 # fixed-price template, overridden per session
WAFFO_SUBSCRIPTION_STARTER_ID=PROD_...
WAFFO_SUBSCRIPTION_PRO_ID=PROD_...
WAFFO_WEBHOOK_ENV=test                    # store/mode check for webhooks
```

The Waffo flow is unchanged: `client.checkout.createSession` with
`priceSnapshot: { amount, taxCategory: "digital_goods" }` for top-ups,
`checkout.authenticated.create` for subscriptions, `order.completed` grants the
stored top-up points once with 36-month expiry, and subscription
`activated`/`payment_succeeded` grant the metadata credits until the period
end. Dedupe keeps the historic `eventType:eventId` key and the credit-admin
idempotency key stays `waffo:<eventId>`.

## Creem environment

```bash
CREEM_API_KEY=creem_test_...             # required; never logged or returned
CREEM_WEBHOOK_SECRET=whsec_...           # only if webhooks are used
CREEM_PRODUCT_ID=prod_...                # one-time top-up template product
CREEM_SUBSCRIPTION_STARTER_ID=prod_...
CREEM_SUBSCRIPTION_PRO_ID=prod_...
CREEM_API_BASE_URL=https://test-api.creem.io   # default; any non-test URL is refused
```

Checkout body sent to `POST {base}/v1/checkouts`:

- top-up: `{ request_id, product_id, units: 1, custom_price: <integer cents>,
  customer: { email }, success_url, metadata }`
- subscription: `{ request_id, product_id: <plan product>, units: 1,
  customer, success_url, metadata }` (no `custom_price`)
- `metadata` includes `referenceId`, `topup_id` / `subscription_id`,
  `buyer_identity`, `credit_amount`, `credits`, `amount_usd`, `environment`
- the returned `id` is stored as `providerSessionId`, the hosted
  `checkout_url` is returned to the browser

Creem webhook payloads are verified with HMAC-SHA256 over the raw body
(`creem-signature`, hex). The parsed shape is the documented event envelope:
`{ id, eventType, object }`. `checkout.completed` uses `object.metadata.topup_id`
(fallback `object.request_id`) and `object.order.id` / `order.transaction`.
`subscription.paid` reads `object.metadata` and
`object.current_period_end_date` (fallback `last_transaction.period_end`).
Dedupe/idempotency use the same `creem:<event id>` key in `events.json` and as
the credit-admin `idempotency_key`. `checkout.completed` for a subscription
checkout is acknowledged without granting; `subscription.paid` grants the first
payment and each renewal exactly once per event.

Creem live mode is intentionally not enabled by this UAT work. The provider
constructor rejects `api.creem.io` and any non-HTTPS URL.

## Persistence and idempotency

`DATA_DIR` (default `./data`) holds `topups.json` and `events.json`; writes are
atomic (temp + rename). New records carry `provider`, `providerSessionId` and
`providerMetadata`; legacy records without `provider` are treated as `waffo`.
Production still uses the existing emptyDir. UAT mounts the 1 Gi
`payment-bff-uat-data` PVC so top-up state and webhook dedupe survive restarts.
Deployment strategy is `Recreate` for that single-writer RWO volume.

Webhook processor rules:

1. each endpoint verifies with **its own** provider (not the active provider);
2. a top-up created by one provider rejects another provider's webhook with
   `provider_mismatch`;
3. duplicate event keys are acknowledged without granting again
   (`events.json`, also persisted across UAT restarts);
4. an in-flight key answers 503 so provider retries do not race;
5. the credit grant calls `POST {CREDIT_ADMIN_URL}/admin/credit/grant` with
   `X-Admin-Token`, `owner_type: "user"`, `grant_kind: "expiring"`, USD
   `amount = points / CREDIT_POINTS_PER_USD`, and the provider-prefixed
   idempotency key; `environment: "uat"` uses `CREDIT_ADMIN_URL_UAT`.

## Local run / tests

```bash
npm ci
npm run typecheck
npm test
npm run dev        # listens on PORT (code default 8787; .env.example sets 8788)
```

The web client appends `/api/payments/...` to `VITE_PAYMENT_API_URL`. Production
builds keep the absolute `https://agtim.xyz/payment-api` default (the existing
`agtim.xyz` payment ingress); UAT CI overrides the build arg with the
same-origin `/payment-api` so UAT calls `payment-bff-uat`. Local development
defaults to `http://localhost:8788` (set `PORT=8788` when running locally). The test
suite covers router hot reload, unknown-provider failure, both providers'
checkout payloads, Creem HMAC/subscription payloads, Waffo payload
compatibility, cross-provider webhook handling, provider switch without
restart, idempotent replay, and Waffo's legacy webhook endpoint.

## UAT deployment

`deploy/k8s/payment-uat.yaml` contains the UAT-only ConfigMap (`provider:
creem`, `strategy: single`), PVC, `payment-bff-uat` Deployment/Service, the
`/payment-api` strip middleware and the `uat.agtim.xyz` payment Ingress.
`deploy/k8s/ingress-uat.yaml` routes `/admin/payment/router` to
`api-gateway-uat` and the `/admin/payment` SPA path to `web-uat`.

Server-side secret (not in git): `creem-uat` with `CREEM_API_KEY` and
`CREEM_WEBHOOK_SECRET`; the manifest also mounts `waffo-pancake` and
`agents-im-secrets-uat`. `CREDIT_ADMIN_URL*` point at `credit-uat:8092`.

Creem sandbox objects created for UAT test mode (not secrets):

- store `sto_40KwtHXozQ5yA7FobAeuM9`
- top-up template `prod_7kIqNNihtiCS4WetADziqC`
- starter `prod_6bYg81epK4CM5iUlDx6iaS`
- pro `prod_6nhQUeXbyzcQS5oeSmeqii`
- webhook `wh_test_5g2InW71uGm7h46QRFeCNr`, events `checkout.completed` +
  `subscription.paid`, endpoint
  `https://uat.agtim.xyz/payment-api/api/payments/webhook/creem`

The UAT web CI build passes `VITE_PAYMENT_API_URL=/payment-api` and the client
appends `/api/payments/...`; the production build default remains
`https://agtim.xyz/payment-api` (and its client path is fixed to
`/api/payments/...` so it hits the correct BFF route). The production
`deploy/k8s/payment.yaml` and its Waffo provider were not changed.

CI: `.woodpecker/payment-bff.yaml` builds on the UAT integration branch only
and, after merge, runs `kubectl set image deploy/payment-bff-uat` + rollout
status. Production `payment-bff` remains build-only and is never deployed by
this workflow.

Rollback: in Admin Console switch back to `waffo` (or
`kubectl -n agents-im patch configmap agents-im-payment-router-uat --type merge
-p '{"data":{"provider":"waffo"}}'`), then the next checkout uses Waffo without
a restart. Re-applying `payment-uat.yaml` resets the ConfigMap default to
`creem`; redeploying the previous image via `kubectl set image` is the code
rollback.
