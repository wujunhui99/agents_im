# Credit points + subscription plan picker

Issue: #704 · Branch: `refactor/claude/issue-704-credit-points` · Frontend only

## Product rules implemented

- The credit service keeps storing USD (`numeric(20,4)`); the browser converts
  it for display at **1 USD = 100 points**.
  - `available_amount="20.0000"` → **2000 积分**
  - ledger `amount="50.0000"` → **+5000 积分**
  - permanent / expiring split, balance-after, and the Me card all use points.
- Direct top-up: **100 积分 / $1**, valid for 36 months.
- Subscription Starter: **4000 积分 / 月 / $19.90**.
- Subscription Pro: **12000 积分 / 月 / $59.90**.
- Subscription points expire at the end of the current billing period; there
  is no extra +7 days. The ledger page states this explicitly.
- Checkout stays a **hosted same-tab redirect**; no iframe / embedded checkout
  was added.

## UI changes

- `utils/creditFormat.ts` adds `creditPointsValue` /
  `formatCreditPoints` / `formatCreditPointsWithUnit` / `creditPointsWithSign`
  / `formatCreditPrice` / `formatPointsCount`. USD formatting was removed from
  the credit UI.
- `features/credit/creditPlans.ts` defines the three purchase options once and
  is the single source for points, price and validity.
- `CreditTopUpCard`:
  - balance shows points;
  - the **充值** button toggles an inline plan picker (`aria-expanded` /
    `aria-controls`) instead of starting checkout immediately;
  - the picker lists direct top-up, Starter and Pro with points/price/validity;
  - choosing a plan calls the injected `onTopUp(plan)`; the plan stays
    highlighted while checkout is created;
  - a failed attempt keeps the picker open, shows the error and offers
    **重试**, which selects the same plan again with a fresh session.
- `CreditLedgerPage` shows the balance, permanent/expiring split, signed ledger
  amounts and balance-after in points; only the point count is translated, the
  timestamp and reason columns are unchanged. A note under the heading says
  direct top-ups are valid for 36 months and subscription points expire at the
  end of the billing period.
- i18n: zh-CN and en-US keys added (`me.credit.pointsUnit`,
  `me.credit.plan.*`, `me.credit.ledgerExpiryNote`).

## Payment calls

| Selection | Endpoint | Body |
| --- | --- | --- |
| Direct top-up | `POST /api/payments/checkout` | `{ buyer_identity, buyer_email, credit_amount: "100", environment }` |
| Starter | `POST /api/payments/subscription` | `{ buyer_identity, buyer_email, plan: "starter", environment }` |
| Pro | `POST /api/payments/subscription` | `{ buyer_identity, buyer_email, plan: "pro", environment }` |

All three return `{ topup_id, checkout_url, expires_at }`, and the returned
`checkout_url` is opened with the existing same-tab redirect
(`window.location.assign`). Subscriptions are never replayed from the warm
direct-top-up cache; every attempt creates a new session.

## Layout evidence

Measured with Playwright against the built `web/dist` and a local mock
backend (not UAT). Raw numbers: `docs/qa/assets/credit-points/layout.json`.

| Viewport | Element | x | width | height |
| --- | --- | ---: | ---: | ---: |
| 1280×900 | `.me-credit-card` | 92 | 1096 | 243.39 |
| 1280×900 | `.me-credit-plans` | 93 | 1094 | 169.39 |
| 1280×900 | each plan option (3 columns) | 109 / 465.66 / 822.33 | 348.66 | 83 |
| 390×844 | `.me-credit-card` | 12 | 366 | 425.39 |
| 390×844 | `.me-credit-plans` | 13 | 364 | 351.39 |
| 390×844 | each plan option (stacked) | 29 | 332 | 83 |

No horizontal overflow at either width (`scrollWidth === innerWidth`).

## Screenshots

Generated with Playwright (Chromium) against local `web/dist` + mock backend:

- `docs/qa/assets/credit-points/01-me-plan-picker.png` — Me page, points
  balance, plan picker open (desktop).
- `docs/qa/assets/credit-points/02-credit-ledger-points.png` — `/me/credit`
  with points balance/split/ledger and the expiry note.
- `docs/qa/assets/credit-points/03-subscription-error-retry.png` — subscription
  request failed (502), selected plan stays highlighted, error + **重试**.
- `docs/qa/assets/credit-points/04-me-plan-picker-mobile.png` — 390px mobile
  plan picker.
- `docs/qa/assets/credit-points/05-credit-ledger-points-mobile.png` — 390px
  mobile ledger.

## Verification

```bash
npm --prefix web run test:run   # 48 files / 384 tests passed
npm --prefix web run lint       # eslint --max-warnings=0 passed
npm --prefix web run build      # tsc -b + vite build passed (existing >500 kB chunk warning)
```

Coverage added for the acceptance criteria:

- 20 USD renders as **2000 积分** (`creditFormat.test.ts`, card and ledger
  tests, App route test);
- the picker renders 100/$1, 4000/$19.90 and 12000/$59.90
  (`CreditTopUpCard.test.tsx`);
- selecting a subscription posts to `/api/payments/subscription`
  (`payments.test.ts`, `useCreditTopUp.test.tsx`);
- selecting direct top-up posts `credit_amount: "100"` to
  `/api/payments/checkout` (`payments.test.ts`, `useCreditTopUp.test.tsx`);
- failure keeps the picker open and retry creates a new session
  (`useCreditTopUp.test.tsx`, card retry test);
- the ledger expiry note is asserted in `CreditLedgerPage.test.tsx`.

The mock server also verified the browser-level flow: a deliberately failed
first subscription request showed the error, the retry sent the same plan again
and navigated to the hosted mock checkout. Both direct and subscription bodies
matched the table above (`layout.json` → `retry` / `direct`).

## Remaining risks

- Screenshots use a local mock backend and mock checkout page, not live UAT;
  real Waffo redirect behavior still needs UAT verification after deployment.
- The 36-month copy is frontend copy only; the actual expiry is set by the
  payment webhook (`DIRECT_CREDIT_EXPIRES_DAYS`) and credit service.
- Subscription renewal periods are rendered from the account/API; if the
  payment provider changes plan pricing or credits, `creditPlans.ts` must be
  updated together with the backend `SUBSCRIPTION_PRODUCTS`.
- The direct-top-up panel shows one fixed $1/100-point option. Adding arbitrary
  amounts would need a new backend product and UI input.
- Hosted checkout still depends on the browser allowing a same-tab navigation;
  if it is blocked, the picker stays open with the retry affordance.
