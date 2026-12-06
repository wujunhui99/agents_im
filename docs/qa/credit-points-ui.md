# Credit points + custom top-up + subscription plan picker

Issue: #704 · Branch: `refactor/claude/issue-704-credit-custom-amount`

## Product rules implemented

- The credit service keeps storing USD (`numeric(20,4)`); the browser converts
  it for display at **1 USD = 100 points**.
  - `available_amount="20.0000"` → **2000 积分**
  - ledger `amount="50.0000"` → **+5000 积分**
  - permanent / expiring split, balance-after, and the Me card all use points.
- Direct top-up: the user enters **any USD amount from 1 to 500** (at most two
  decimals); 1 USD = 100 points, so `$19.90` grants **1990 积分**, valid for
  36 months.
- The backend rejects amounts outside `[1, 500]`, amounts with more than two
  decimals and non-numeric input; the picker mirrors those rules inline.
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
- `features/credit/topUpAmount.ts` parses and validates the entered USD amount
  in integer cents (the same rules as `payment/src/amount.ts`).
- `features/credit/creditPlans.ts` defines the two fixed subscription plans and
  the `CreditTopUpSelection` handed to the payment entry point.
- `CreditTopUpCard`:
  - balance shows points;
  - the **充值** button toggles an inline plan picker (`aria-expanded` /
    `aria-controls`) instead of starting checkout immediately;
  - the picker shows a direct top-up amount field with a `$` prefix, a live
    `= N 积分` line and the `支付 $X，获得 Y 积分` preview, followed by the fixed
    Starter and Pro cards;
  - the pay button is disabled until the amount is valid; errors name the
    violated rule (minimum, maximum, two decimals);
  - choosing a subscription or pressing pay calls the injected
    `onTopUp(selection)`; the selection stays highlighted while checkout is
    created;
  - a failed attempt keeps the picker open, shows the error and offers
    **重试**, which repeats the exact selection (including the custom amount)
    with a fresh session.
  - direct top-ups are no longer prefetched: a warm session for a guessed
    amount would charge the wrong value.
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
| Direct top-up | `POST /api/payments/checkout` | `{ buyer_identity, buyer_email, amount_usd: "19.90", environment }` |
| Starter | `POST /api/payments/subscription` | `{ buyer_identity, buyer_email, plan: "starter", environment }` |
| Pro | `POST /api/payments/subscription` | `{ buyer_identity, buyer_email, plan: "pro", environment }` |

All three return `{ topup_id, checkout_url, expires_at }` (direct top-ups also
echo `amount_usd` and `credit_amount`), and the returned `checkout_url` is
opened with the existing same-tab redirect (`window.location.assign`). No
session is replayed: every attempt creates a new one.

## Layout evidence

Measured with Playwright (Chromium) against the built `web/dist` and a local
mock backend (not UAT), with `$19.90` entered. Raw numbers:
`docs/qa/assets/credit-custom-topup/layout.json`.

| Viewport | Element | x | width | height |
| --- | --- | ---: | ---: | ---: |
| 1280×900 | `.me-credit-card` | 92 | 1096 | 406.53 |
| 1280×900 | `.me-credit-plans` | 93 | 1094 | 332.53 |
| 1280×900 | `.me-credit-topup-custom` | 109 | 1062 | 153.14 |
| 1280×900 | each subscription option (2 columns) | 109 / 644 | 527 | 83 |
| 390×844 | `.me-credit-card` | 12 | 366 | 497.53 |
| 390×844 | `.me-credit-plans` | 13 | 364 | 423.53 |
| 390×844 | `.me-credit-topup-custom` | 29 | 332 | 153.14 |
| 390×844 | each subscription option (stacked) | 29 | 332 | 83 |

No horizontal overflow at either width (`scrollWidth === innerWidth`: 1280 /
390). At 1280×900 the invalid-amount state grows the card to 429.67px because
the inline error adds a line; no reflow outside the card.

## Screenshots

Generated with Playwright (Chromium, device scale 2) against local `web/dist`
plus a mock backend, after the button transition settled:

- `docs/qa/assets/credit-custom-topup/01-me-custom-amount-desktop.png` — Me
  page, custom amount `19.9` → `= 1990 积分` and
  `支付 $19.90，获得 1990 积分`, subscriptions below.
- `docs/qa/assets/credit-custom-topup/01-me-custom-amount-mobile.png` — the
  same state at 390px.
- `docs/qa/assets/credit-custom-topup/02-me-custom-amount-invalid.png` — `0.5`
  shows `最低充值 1 美元`, pay disabled.
- `docs/qa/assets/credit-custom-topup/03-me-custom-amount-en.png` — en-US copy
  (`= 500 points`, `Pay $5.00 for 500 points`).

## Verification

```bash
npm --prefix payment test        # 16 node:test cases passed
cd payment && npx tsc --noEmit    # passed
npm --prefix web run test:run     # 49 files / 398 tests passed
npm --prefix web run lint         # eslint --max-warnings=0 passed
npm --prefix web run build        # tsc -b + vite build passed (existing >500 kB chunk warning)
bash scripts/verify-static.sh     # static verification passed
```

Coverage added for the acceptance criteria:

- 20 USD renders as **2000 积分** (`creditFormat.test.ts`, card and ledger
  tests, App route test);
- the picker renders a custom amount input plus 4000/$19.90 and 12000/$59.90
  (`CreditTopUpCard.test.tsx`);
- typing `5` shows `= 500 积分` / `支付 $5.00，获得 500 积分` and posts
  `amount_usd: "5.00"` (`CreditTopUpCard.test.tsx`,
  `useCreditTopUp.test.tsx`, `payments.test.ts`);
- `0.5`, `501` and `1.234` are rejected inline and never create a checkout
  (`topUpAmount.test.ts`, `CreditTopUpCard.test.tsx`);
- the backend parses the same bounds in integer cents, accepts the legacy
  `credit_amount` points field, and computes the 36-month expiry
  (`payment/src/amount.test.ts`);
- selecting a subscription posts to `/api/payments/subscription`
  (`payments.test.ts`, `useCreditTopUp.test.tsx`);
- failure keeps the picker open and retry repeats the same selection with a
  new session (`useCreditTopUp.test.tsx`, card retry tests);
- the ledger expiry note is asserted in `CreditLedgerPage.test.tsx`.

The mock-backend browser run also verified the rendered state: entering `19.9`
shows `= 1990 积分` / `支付 $19.90，获得 1990 积分` and keeps the pay button
enabled; entering `0.5` shows the minimum error and disables it. The actual
POST bodies are asserted in the unit tests above; no live checkout was created
in this task.

## Remaining risks

- Screenshots use a local mock backend, not live UAT; the real Waffo hosted
  checkout redirect and the `priceSnapshot` charge still need UAT verification
  after deployment.
- The 36-month expiry is now set by the payment webhook as an explicit
  `expires_at` (`addMonthsUtc(now, 36)`), not a day count; the credit service
  still validates that the timestamp is within 10 years.
- Subscription renewal periods are rendered from the account/API; if the
  payment provider changes plan pricing or credits, `creditPlans.ts` must be
  updated together with the backend `SUBSCRIPTION_PRODUCTS`.
- The UI maximum is the literal `TOPUP_MAX_USD = 500`; the backend allows
  overriding it with `MAX_TOPUP_USD`, so a non-default deployment must update
  the frontend constant too (or expose it through config).
- No CNY estimate is shown: the repository has no exchange-rate configuration,
  and hard-coding a rate would go stale.
- Hosted checkout still depends on the browser allowing a same-tab navigation;
  if it is blocked, the picker stays open with the retry affordance.
