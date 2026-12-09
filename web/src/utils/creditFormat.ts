import type { CreditLedgerEntry } from '../api/credit';

/**
 * Product rule: the credit service keeps balances in USD (numeric(20,4)), but
 * users see points. 1 USD = 200 points, so `20.0000` renders as `4000`.
 */
export const CREDIT_POINTS_PER_USD = 200;

/** The ledger returns numeric(20,4) as text; Number() normalizes it for Intl. */
export function creditAmountValue(value: string | number | null | undefined): number {
  const numeric = typeof value === 'number' ? value : Number.parseFloat(value ?? '');
  return Number.isFinite(numeric) ? numeric : 0;
}

/**
 * Converts a USD amount to points and clamps floating-point noise (for example
 * `0.29 * 100 === 28.999999999999996`) to the two decimals the API stores.
 */
export function creditPointsValue(value: string | number | null | undefined): number {
  const points = creditAmountValue(value) * CREDIT_POINTS_PER_USD;
  return Math.round(points * 100) / 100;
}

/** Formats a USD amount as its integer-ish points value, e.g. `2000`. */
export function formatCreditPoints(
  value: string | number | null | undefined,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
): string {
  return formatNumber(creditPointsValue(value), {
    minimumFractionDigits: 0,
    maximumFractionDigits: 2,
    // The product copy quotes `2000 积分`, not `2,000 积分`; keep the digits
    // together so a balance reads as one value at a glance.
    useGrouping: false,
  });
}

/** Formats a USD amount as points with the locale's unit, e.g. `2000 积分`. */
export function formatCreditPointsWithUnit(
  value: string | number | null | undefined,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
  unit: string,
): string {
  const points = formatCreditPoints(value, formatNumber);
  return unit ? `${points} ${unit}` : points;
}

/** A plain points count (already in points, not USD), e.g. plan sizes. */
export function formatPointsCount(
  points: number,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
): string {
  return formatNumber(points, { maximumFractionDigits: 0, useGrouping: false });
}

/** Formats a USD price as `$19.90` (used in the plan picker). */
export function formatCreditPrice(
  priceUsd: number,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
  fractionDigits = 2,
): string {
  const price = formatNumber(priceUsd, {
    minimumFractionDigits: fractionDigits,
    maximumFractionDigits: fractionDigits,
  });
  return `$${price}`;
}

/** direction === 1 is a credit increase, -1 a decrease. */
export function isCreditIncome(entry: Pick<CreditLedgerEntry, 'direction'>): boolean {
  return entry.direction >= 0;
}

export function creditPointsWithSign(
  entry: Pick<CreditLedgerEntry, 'direction' | 'amount'>,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
  unit: string,
): string {
  const formatted = formatCreditPointsWithUnit(entry.amount, formatNumber, unit);
  return isCreditIncome(entry) ? `+${formatted}` : `-${formatted}`;
}
