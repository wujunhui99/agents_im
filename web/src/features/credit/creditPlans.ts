/**
 * Purchase options shown by the Credit top-up panel.
 *
 * The credit service stores USD; `points` is the user-facing unit
 * (1 USD = 100 points). A direct top-up is any user-entered USD amount in the
 * `[1, 500]` range and grants that many points valid for 36 months.
 * Subscriptions keep their fixed monthly prices and grant points every billing
 * period; those points expire at the end of that period.
 */
export type SubscriptionPlanId = 'starter' | 'pro';

type SubscriptionPlan = {
  id: SubscriptionPlanId;
  kind: 'subscription';
  /** Points granted per subscription period. */
  points: number;
  /** Display price only; the payment provider owns the real charge. */
  priceUsd: number;
  /** Price fraction digits used by the picker (`$19.90`). */
  priceFractionDigits: number;
};

export const SUBSCRIPTION_PLANS: readonly SubscriptionPlan[] = [
  {
    id: 'starter',
    kind: 'subscription',
    points: 4000,
    priceUsd: 19.9,
    priceFractionDigits: 2,
  },
  {
    id: 'pro',
    kind: 'subscription',
    points: 12000,
    priceUsd: 59.9,
    priceFractionDigits: 2,
  },
] as const;

/** A direct top-up carries the amount the user typed; a subscription does not. */
export type CreditTopUpSelection =
  | { plan: 'topup'; amountUsd: string }
  | { plan: SubscriptionPlanId };

export function isTopUpSelection(
  selection: CreditTopUpSelection,
): selection is { plan: 'topup'; amountUsd: string } {
  return selection.plan === 'topup';
}

export function subscriptionPlanById(id: SubscriptionPlanId): SubscriptionPlan {
  const plan = SUBSCRIPTION_PLANS.find((candidate) => candidate.id === id);
  if (!plan) {
    throw new Error(`unknown subscription plan: ${id}`);
  }
  return plan;
}

export function sameSelection(
  a: CreditTopUpSelection | null,
  b: CreditTopUpSelection | null,
): boolean {
  if (!a || !b) {
    return false;
  }
  if (a.plan === 'topup' || b.plan === 'topup') {
    return a.plan === 'topup' && b.plan === 'topup' && a.amountUsd === b.amountUsd;
  }
  return a.plan === b.plan;
}
