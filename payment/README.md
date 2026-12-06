# agents-im payment BFF

Waffo Pancake test-mode integration for agents-im credit top-ups.

The browser calls this Node service; the service signs Waffo API calls with the
private key, creates checkout sessions, verifies webhook signatures and grants
credits through the internal credit service.

## Required environment

Only these two values are required by the Waffo SDK:

```bash
WAFFO_MERCHANT_ID=MER_...
WAFFO_PRIVATE_KEY="-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"
```

Runtime values (created by `npm run setup` / Dashboard):

```bash
WAFFO_STORE_ID=STO_...
WAFFO_PRODUCT_ID=PROD_...        # template product; the amount is overridden per session
MAX_TOPUP_USD=500                # optional, single custom top-up cap (default 500)
```

Credit integration (local/test only):

```bash
CREDIT_ADMIN_URL=http://127.0.0.1:18092
CREDIT_ADMIN_TOKEN=...
```

Never commit `.env` or the private key.

## Run

```bash
npm install
npm run setup   # lists stores; with WAFFO_STORE_ID creates the credit product
npm run dev     # http://localhost:8788
```

The web app uses `VITE_PAYMENT_API_URL` (default `http://localhost:8788`).

## Endpoints

- `POST /api/payments/checkout`
  - body: `{ "buyer_identity": "hum_...", "buyer_email": "...", "amount_usd": "19.90" }`
  - `amount_usd` accepts 1–500 USD with at most two decimals (cap configurable
    with `MAX_TOPUP_USD`); the legacy `credit_amount` points field is still
    accepted for browser tabs holding the previous bundle
  - returns `{ topup_id, checkout_url, expires_at, amount_usd, credit_amount }`
  - creates the hosted session with `currency: "USD"` and
    `priceSnapshot: { amount, taxCategory: "digital_goods" }`, so one template
    product can charge any amount
  - metadata: `credit_amount` (points), `amount_usd`, `buyer_identity`, `environment`
  - 1 USD = 100 points; the top-up record stores both the USD amount and points
- `POST /api/payments/webhook`
  - raw-body Waffo webhook; verifies `X-Waffo-Signature`
  - on `order.completed`, grants the points stored on the top-up record to
    `buyer_identity`, with `expires_at = now + 36 calendar months`
- `GET /api/payments/topups/:id`
- `GET /healthz`

## Test webhook locally

```bash
ngrok http 8788
npm run setup:webhook -- https://<ngrok-host>/api/payments/webhook
```

`setup:webhook` is not defined yet; use:

```bash
npx tsx src/register-webhook.ts https://<ngrok-host>/api/payments/webhook
```

The endpoint is registered for `order.completed`, `testMode: true`.

## Custom amount support

The Waffo Pancake TS SDK documents `priceSnapshot` as a per-session price
override for `checkout.createSession` (and for the authenticated/anonymous
helpers):

- `payment/node_modules/@waffo/pancake-ts/dist/index.d.ts`:
  `priceSnapshot?: PriceInfo` — "Optional price snapshot override (reads from
  DB if omitted)"; `PriceInfo = { amount: string; taxCategory: TaxCategory }`.
- `payment/node_modules/@waffo/pancake-ts/README.md`: "`priceSnapshot` —
  override the product's stored price with a custom amount (e.g., coupon,
  volume discount)", with the authenticated example
  `priceSnapshot: { amount: "19.99", taxCategory: "digital_goods" }`.
- `payment/node_modules/@waffo/pancake-ts/docs/api-reference.md`: the same field
  on `CreateCheckoutSessionParams` / `AuthenticatedCheckoutParams` /
  `AnonymousCheckoutParams`.

Therefore no per-amount product is required and the fixed-price product is used
only as a template. Evidence is from the SDK shipped in this repository; a live
UAT run is still required to confirm production behaviour for arbitrary
amounts (see `docs/qa/credit-points-ui.md`).

## Test evidence (historical, fixed $1 product)

- Store: `Agents IM Test` (`STO_0uZLuqm6UkkLH5W4yqECsv`)
- Product: `Agents IM Credit 10` (`PROD_25HcDbzbecEpeF9vAC8aaU`)
- Test card: `4576 7500 0000 0110`
- Old flow: order completed, webhook delivered HTTP 200, credit +10 USD. The
  amount is now supplied by `priceSnapshot`; the product ID remains the
  template.

## Security

- Private key stays in the BFF environment.
- Webhook uses raw body + `verifyWebhook` with the test environment key.
- Store/mode checked after signature verification.
- Events deduplicated by `eventType:eventId`.
- Credit grant uses `waffo:<eventId>` as idempotency key.

## Kubernetes test deployment

- `deploy/k8s/payment.yaml`: Deployment/Service/Ingress for `payment-bff`.
- Public base URL: `https://agtim.xyz/payment-api` (Traefik strips `/payment-api`).
- Webhook: `https://agtim.xyz/payment-api/api/payments/webhook`.
- Secret: `waffo-pancake` in namespace `agents-im`.
- Image: `ghcr.io/wujunhui99/agents_im/payment-bff:test1`.
