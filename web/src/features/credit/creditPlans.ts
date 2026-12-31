/**
 * Purchase options shown by the Credit top-up panel.
 *
 * The credit service stores USD; `points` is the user-facing unit
 * (1 USD = 100 points). A direct top-up is any user-entered USD amount in the
 * `[1, 500]` range and grants that many points valid for 36 months.
 *
 * Legacy credit subscriptions are retired; the entitlement subscription lives
 * on the dedicated subscription page and API.
 */
export type CreditTopUpSelection = { plan: 'topup'; amountUsd: string };

export function isTopUpSelection(
  selection: CreditTopUpSelection,
): selection is { plan: 'topup'; amountUsd: string } {
  return selection.plan === 'topup';
}

export function sameSelection(
  a: CreditTopUpSelection | null,
  b: CreditTopUpSelection | null,
): boolean {
  if (!a || !b) {
    return false;
  }
  return a.plan === b.plan && a.amountUsd === b.amountUsd;
}
