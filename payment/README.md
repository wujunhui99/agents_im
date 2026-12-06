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
WAFFO_PRODUCT_ID=PROD_...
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
  - body: `{ "buyer_identity": "hum_...", "buyer_email": "...", "credit_amount": "10" }`
  - returns `{ topup_id, checkout_url }`
- `POST /api/payments/webhook`
  - raw-body Waffo webhook; verifies `X-Waffo-Signature`
  - on `order.completed`, grants the top-up amount to `buyer_identity`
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

## Test evidence

- Store: `Agents IM Test` (`STO_0uZLuqm6UkkLH5W4yqECsv`)
- Product: `Agents IM Credit 10` (`PROD_25HcDbzbecEpeF9vAC8aaU`)
- Test card: `4576 7500 0000 0110`
- Order completed, webhook delivered HTTP 200, credit +10 USD expiring 28 days.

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
