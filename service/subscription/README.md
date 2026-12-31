# subscription service

Independent monthly subscription service for agtim.io (default port `:8792`).
It sells four fixed plans through Creem, verifies Creem webhooks, stores the
subscription lifecycle in schema `subscription` (migration
`db/migrations/054_subscription.sql`), and pushes agent/mailbox entitlement
state to the identity and mailbox services through their internal HTTP APIs.

This service is the entitlement source. It does not own Agent quotas, mailbox
quota/read-only state, human login, invoices/refunds or credits; those stay in
identity, mailbox, api-gateway/web and the existing credit services.

## Plan catalog (fixed, server-side)

| code | name | monthly price | agent seats | mailbox seats |
| --- | --- | --- | --- | --- |
| `starter` | Starter | $4.99 (499 cents) | 12 | 12 |
| `plus` | Plus | $9.99 (999 cents) | 27 | 27 |
| `pro` | Pro | $19.99 (1999 cents) | 60 | 60 |
| `max` | Max | $59.99 (5999 cents) | 200 | 200 |

Currency USD, interval monthly, rank ascending in the order above. Clients can
only send a plan code; amounts, seats and product ids are resolved server-side
and subscription checkouts never send `custom_price`.

## Configuration

All configuration comes from environment variables. Missing required values
(DB, tokens, Creem credentials, all four product ids) fail startup visibly;
errors name the variable and never include its value. See `.env.example`.

| variable | default | notes |
| --- | --- | --- |
| `DATABASE_URL` | required | PostgreSQL DSN |
| `SUBSCRIPTION_INTERNAL_TOKEN` | required | Bearer token for `/internal/*` |
| `CREEM_API_KEY` | required | Creem API key |
| `CREEM_WEBHOOK_SECRET` | required | Creem webhook signing secret |
| `CREEM_API_BASE_URL` | `https://api.creem.io` | must be https |
| `CREEM_ENV` | `production` | `production` or `test` (never skips signature checks) |
| `SUBSCRIPTION_PRODUCT_STARTER` | required | Creem product id for starter |
| `SUBSCRIPTION_PRODUCT_PLUS` | required | Creem product id for plus |
| `SUBSCRIPTION_PRODUCT_PRO` | required | Creem product id for pro |
| `SUBSCRIPTION_PRODUCT_MAX` | required | Creem product id for max |
| `SUBSCRIPTION_PUBLIC_BASE_URL` | `https://agtim.io` | success URL is `{base}/me/subscription?checkout=success` |
| `IDENTITY_INTERNAL_URL` | `http://oauth:8089` | identity internal API base |
| `IDENTITY_INTERNAL_TOKEN` | required | Bearer token for identity entitlement API |
| `MAILBOX_URL` | `http://mailbox:8091` | mailbox internal API base |
| `MAILBOX_GRANT_TOKEN` | required | Bearer token for mailbox owner-plan API |
| `SUBSCRIPTION_RECONCILE_INTERVAL` | `60s` | reaper interval (Go duration or integer seconds) |
| `SUBSCRIPTION_ADDR` | `:8792` | optional listen address (local development) |

## HTTP API

Health (no auth): `GET /healthz`, `GET /readyz` (Postgres ping + all four plans
configured).

Internal (Bearer `SUBSCRIPTION_INTERNAL_TOKEN`; unknown JSON fields rejected):

- `GET /internal/catalog` -> `{"currency":"USD","plans":[{"code":"starter","name":"Starter","price_usd":"4.99","price_cents":499,"agents":12,"mailboxes":12,"available":true}, ...]}`
- `POST /internal/checkout` `{owner_account_id,owner_email,plan}` -> `201 {"subscription":<projection>,"checkout_url":"https://..."}`. Rejected with 409 `already_subscribed` when the owner already has an active/scheduled_cancel/past_due/unpaid/paused subscription. Pending checkout rows do not occupy the live slot; a new checkout expires older pending rows.
- `GET /internal/subscription?owner_account_id=hum_...` -> `{"subscription":<projection>|null}`
- `POST /internal/upgrade` `{owner_account_id,plan}` -> `200 {"subscription":<projection>}`
- `POST /internal/cancel` `{owner_account_id}` -> `200 {"subscription":<projection>}`
- `POST /internal/resume` `{owner_account_id}` -> `200 {"subscription":<projection>}`
- `POST /internal/portal` `{owner_account_id}` -> `200 {"url":"https://..."}`

Webhook (no Bearer; only Creem HMAC verification): `POST /webhook/creem`
(aliases `/subscription/webhook/creem` and `/api/subscription/webhook/creem`).
Signature header `Creem-Signature` (hex or `sha256=<hex>`, HMAC-SHA256 over the
raw body, constant-time compare). Unknown event types are verified, then
acknowledged 200 and ignored.

Error envelope: `{"error":{"code":"...","message":"..."}}` with 400/401/402/
404/409/502/503/500.

### Subscription projection (browser-safe)

```json
{
  "id": "ssub_<hex>",
  "owner_account_id": "hum_...",
  "plan": "starter|plus|pro|max",
  "plan_name": "Starter|Plus|Pro|Max",
  "status": "pending|active|scheduled_cancel|canceled|expired|past_due|unpaid|paused",
  "pending_plan": "plus|...|null",
  "cancel_at_period_end": false,
  "current_period_start": "RFC3339|null",
  "current_period_end": "RFC3339|null",
  "entitlements": {"agents": 12, "mailboxes": 12},
  "checkout_url": "https://...|null",
  "created_at": "RFC3339",
  "updated_at": "RFC3339"
}
```

`entitlements` reports the served plan's seats (0 for canceled/expired; the
requested plan's seats while pending, where the status itself means no
entitlement is granted). `checkout_url` is non-null only while pending.
Provider ids, owner email and internal sync state are never exposed.

## Behaviour

- **Checkout**: creates a pending row (`ssub_<32 hex>`), calls Creem
  `POST /v1/checkouts` with `request_id` = internal subscription id,
  `product_id`, `units: 1`, `success_url` and metadata
  `{owner_account_id, subscription_id, plan}`; no `custom_price`. Provider
  failure deletes the pending row and returns 502. Pending does not grant.
- **Upgrade (higher tier)**: calls Creem `POST /v1/subscriptions/{id}/upgrade`
  with `update_behavior: "proration-charge-immediately"`, applies the returned
  state immediately and pushes entitlements. A 402 declines the charge and
  leaves stored state/entitlements unchanged, returning 402 `payment_declined`.
- **Downgrade (lower tier)**: stores `pending_plan`; provider and served
  entitlement are untouched. In the last hour before `current_period_end` the
  reaper calls Creem upgrade with `proration-none` once and records
  `pending_downgrade_applied`. A provider `subscription.update` with the lower
  product for the same period keeps the served entitlement until renewal;
  `subscription.paid` for the new period applies the lower product.
- **Same plan**: clears `pending_plan` if one exists (reverting a provider
  downgrade already applied with `proration-none`); otherwise returns 409
  `same_plan`. If an earlier upgrade left a pending entitlement push, that
  push is retried and the current subscription returned.
- **Cancel**: calls Creem cancel `{mode:"scheduled",onExecute:"cancel"}`, sets
  `scheduled_cancel`/`cancel_at_period_end` and keeps the entitlement until
  `current_period_end`. Idempotent when already scheduled.
- **Resume**: calls Creem resume and clears the scheduled cancellation.
- **Portal**: calls `POST /v1/customers/billing` with the stored customer id
  and returns `customer_portal_link`.
- **Webhooks** (event ordering by `created_at`; strictly older events are
  acknowledged and ignored; event id idempotent through `subscription.events`):
  - `checkout.completed`: correlates by `request_id` (internal subscription
    id) and attaches provider subscription/customer ids only; no grant.
  - `subscription.active`/`subscription.paid`: grants/renews using the plan
    mapped from `object.product.id` (never `metadata.plan`), expiry =
    `current_period_end_date`. Paid for a new period applies the new product
    even if lower after a scheduled downgrade.
  - `subscription.update`: higher product rank applies immediately; lower
    product for the same period keeps served entitlement (marking a pending
    downgrade applied when it matches `pending_plan`); a new period applies the
    new product.
  - `subscription.scheduled_cancel`: keeps access until period end.
  - `subscription.canceled`/`subscription.expired`: seats 0 immediately
    (revoked sync, `revoked_at` = event `created_at`).
  - `subscription.past_due`/`unpaid`/`paused`: status changes, paid-through
    period kept and never extended.
  - Owner metadata `object.metadata.owner_account_id` must match the stored
    owner (400 `owner_mismatch`); unknown subscriptions return 404
    `subscription_not_found`; unknown product ids are rejected 400.
- **Entitlement sync**: for every served state, deterministic idempotency keys
  (`subsync_<sha256>`) per subscription+target+state are stored in
  `subscription.grant_sync` for both `identity` and `mailbox`:
  - `POST {IDENTITY_INTERNAL_URL}/internal/entitlements/agents` with
    `{owner_account_id,subscription_id,agent_seats,status,starts_at,expires_at,idempotency_key}`
    and `Authorization: Bearer IDENTITY_INTERNAL_TOKEN`.
  - `POST {MAILBOX_URL}/internal/owner-plan` with
    `{owner_account_id,subscription_id,mailbox_seats,status,starts_at,expires_at,idempotency_key}`
    and `Authorization: Bearer MAILBOX_GRANT_TOKEN`.
  A 2xx is accepted only when it is JSON containing a non-null `entitlement`.
  Failed pushes leave the row pending (bounded error stored, no secrets/emails/
  payloads logged) and make the webhook return 503 so Creem retries; the reaper
  retries pending pushes every `SUBSCRIPTION_RECONCILE_INTERVAL`.
- **Reaper** (every `SUBSCRIPTION_RECONCILE_INTERVAL`): applies pending
  downgrades in the final hour via Creem `proration-none`; expires live
  subscriptions whose `current_period_end` has passed and pushes revoked
  (seats 0) entitlements; expires stale pending checkout rows after 24h; retries
  pending entitlement pushes.

Schema isolation: all objects live in schema `subscription`
(`subscriptions`, `events`, `grant_sync`), all DDL is
`if not exists`, and no cross-schema foreign keys exist. At most one live
subscription per owner is enforced by a partial unique index.

## Verification

Unit tests are offline (no DB/network; provider tests use a fake HTTP transport
and sync tests use local `httptest` servers):

```bash
gofmt -l service/subscription
go test ./service/subscription/... -count=1
go build ./service/subscription
go vet ./service/subscription/...
```

Optional PostgreSQL integration test (skipped without env; apply
`db/migrations/054_subscription.sql` first):

```bash
SUBSCRIPTION_TEST_DATABASE_URL='postgres://...' \
  go test -tags integration ./service/subscription/internal/store \
  -run TestPostgresStoreSubscriptionLifecycle -count=1 -v
```

## Known limitations

- No refunds/invoices/coupons/trials/annual billing; those are non-goals.
- No mock or simulated payment success path; real payment verification needs
  real Creem credentials and a real checkout/webhook.
- The service does not create Agents/mailboxes; it only pushes entitlement
  state to identity/mailbox.
- Reaper expiry uses `current_period_end`; a late renewal webhook reactivates
  an expired subscription on `subscription.paid`.
