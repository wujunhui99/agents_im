/**
 * Purchase options shown by the Credit top-up panel.
 *
 * The credit service stores USD; `points` is the user-facing unit
 * (1 USD = 100 points). Direct top-ups are priced by Waffo at $1 and grant
 * 100 points valid for 36 months. Subscriptions grant points every billing
 * period and those points expire at the end of that period.
 */
export type CreditPlanId = 'topup' | 'starter' | 'pro';

export type SubscriptionPlanId = 'starter' | 'pro';

type BasePlan = {
  /** Points granted per purchase or per subscription period. */
  points: number;
  /** Display price only; the payment provider owns the real charge. */
  priceUsd: number;
  /** Price fraction digits used by the picker (`$1` vs `$19.90`). */
  priceFractionDigits: number;
};

export type DirectTopUpPlan = BasePlan & {
  id: 'topup';
  kind: 'topup';
  validityMonths: number;
};

export type SubscriptionPlan = BasePlan & {
  id: SubscriptionPlanId;
  kind: 'subscription';
};

export type CreditPlan = DirectTopUpPlan | SubscriptionPlan;

export const CREDIT_PLANS: readonly CreditPlan[] = [
  {
    id: 'topup',
    kind: 'topup',
    points: 100,
    priceUsd: 1,
    priceFractionDigits: 0,
    validityMonths: 36,
  },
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

export function creditPlanById(id: CreditPlanId): CreditPlan {
  const plan = CREDIT_PLANS.find((candidate) => candidate.id === id);
  if (!plan) {
    throw new Error(`unknown credit plan: ${id}`);
  }
  return plan;
}
