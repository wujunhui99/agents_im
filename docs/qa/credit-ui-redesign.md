# Credit UI redesign (Me card + `/me/credit` ledger)

Issue: #704 · Branch: `refactor/claude/issue-704-credit-ui`

## Scope

- Replaced the old floating `CreditTopUpCard` with a `ListCard` row whose outer
  width, border, radius, and row padding match the Feedback / Favorites /
  Settings rows (`md-card` + `.list-card` + `.md-list-item`).
- Removed the placeholder **服务 (Services)** card from `MePage`; the Credit row
  now occupies that slot.
- Collapsed row: `CreditCard` icon + **Credit** + available balance +
  tonal **充值** button. Clicking anywhere on the card except that button
  (including keyboard Enter on the row button) opens `/me/credit`.
- New `/me/credit` page: back to Me, available-balance card (permanent/expiring
  split + next expiry), ledger list (direction, signed amount, time, reason,
  balance-after), loading / empty / error / retry, and cursor-based **加载更多**.
- The payment surface is injected: `CreditTopUpCard` only calls `onTopUp`.
  `useCreditTopUp` currently keeps the existing **Waffo Pancake hosted checkout
  + same-tab redirect**; a future embedded provider can replace the launch
  function without touching the card. No iframe / embedded checkout was added.
- Retry: every top-up click creates a fresh checkout session (no cached
  single-use URL). A failed creation shows an error and the next click retries;
  a bfcache restore / return from the Waffo tab clears busy/error state.

## Layout evidence (Playwright, local mock backend)

`docs/qa/assets/credit-ui/layout.json`:

| Element | x | width | height |
| --- | ---: | ---: | ---: |
| `.me-credit-card` | 92 | 1096 | 74 (one 72px row + 2px border) |
| Feedback `.list-card` | 92 | 1096 | 220 (three 72px rows + 2px border) |
| Credit row (`.md-list-item`) | 93 | 1008 | 72 |
| Feedback row (`.md-list-item`) | 93 | 1094 | 72 |

The card and the reference list share the same x/width and the rows share the
same 72px min-height / 12px×16px padding. The Credit row is narrower only
because the right side is occupied by the top-up button.

## Screenshots

Generated with Playwright (Chromium via system Chrome) against the built
`web/dist` and a local mock backend; not against UAT (no deployment in this
task). Static paths under `docs/qa/assets/credit-ui/`:

- `01-me-credit.png` — Me page: Credit row in the old Services slot, aligned
  with Feedback / Favorites / Settings.
- `02-credit-ledger.png` — `/me/credit`: balance card + income/expense ledger.
- `03-credit-ledger-empty.png` — empty state.
- `04-credit-ledger-error.png` — load error + retry.

## API / ingress

Browser calls (JWT via the existing API client):

```text
GET /credit/balance?owner_type=user&owner_id=<public_id>&currency=USD
GET /credit/ledger?owner_type=user&owner_id=<public_id>&currency=USD&limit=20[&cursor=...]
Authorization: Bearer <JWT>
```

- `deploy/k8s/ingress-uat.yaml`: added `/credit` → `credit-uat:8092`
  (`pathType: Prefix`). Traefik forwards `Authorization` unchanged; no
  middleware strips it.
- `scripts/verify/verify-uat-oauth.sh`: pins the new `/credit` route next to the
  existing UAT routes.
- `deploy/k8s/uat/README.md` and `docs/design-docs/credit-service.md`: document
  the UAT route. Production already had `/credit` → `credit:8092`.

## Verification

```bash
npm --prefix web run test:run      # 44 files / 350 tests passed
npm --prefix web run lint          # eslint --max-warnings=0 passed
npm --prefix web run build         # tsc -b + vite build passed (existing >500kB warning)
go test ./service/credit/... ./service/api-gateway/...
bash scripts/verify-static.sh      # static verification passed
kubectl kustomize deploy/k8s       # exit 0
```

Incidental fix required to make the gateway suite green on the current HEAD:
`deploy/k8s/routes.yaml` already had a `features` handler route, but the
deployment copy `deploy/k8s/etc/routes.yaml` and the test fixture in
`service/api-gateway/gateway_routes_test.go` had not caught up. The copies are
now identical and the fixture registers `features` / expects `GET /features`.
The card depends on that endpoint for `payments_enabled`.

## Remaining risks

- Waffo Pancake checkout stays a hosted, same-tab redirect. If the browser
  blocks the top-up popup/navigation, the error state and retry are available.
- Feature flag (`payments_enabled`) hides the whole block when off; the
  `/me/credit` route itself remains reachable by URL and is read-only.
- The screenshots use a mock backend, not live UAT data. UAT still needs the
  ingress manifest applied and the web image rebuilt/deployed for end-to-end
  verification.
- Ledger pagination is keyset/cursor based (limit 20); very long histories rely
  on repeated **加载更多** rather than infinite scroll.
