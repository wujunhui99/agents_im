/**
 * Top-up amount rules shared by the checkout endpoint and its tests.
 *
 * Product rule: 1 USD = 200 points by default; one cent is two points. All
 * arithmetic below stays in integer cents; never parse a float for money.
 * CREDIT_POINTS_PER_USD is read from the ConfigMap by server.ts; the exported
 * constant is the default used by tests and callers that do not override it.
 */

export const CREDIT_POINTS_PER_USD = 200;
export const LEGACY_CREDIT_POINTS_PER_USD = 100;
export const TOPUP_MIN_USD = 1;
export const TOPUP_MAX_USD = 500;
/** Direct top-ups are valid for 36 months from the completed payment. */
export const TOPUP_VALIDITY_MONTHS = 36;

export type TopUpAmount = {
  /** Amount in integer cents. */
  cents: number;
  /** Canonical two-decimal USD string, e.g. `"19.90"`. */
  amountUsd: string;
  /** Points to grant at the configured points-per-USD ratio. */
  points: number;
};

export type TopUpAmountError = 'required' | 'format' | 'precision' | 'min' | 'max';

export type TopUpAmountResolution =
  | { ok: true; value: TopUpAmount }
  | { ok: false; reason: TopUpAmountError };

/**
 * Parses a user-supplied USD amount. Accepts numbers and strings, a maximum of
 * two decimals, and the half-open range `[minUsd, maxUsd]`.
 */
export function parseTopUpAmountUsd(
  raw: unknown,
  options: { minUsd?: number; maxUsd?: number; creditPointsPerUsd?: number } = {},
): TopUpAmountResolution {
  const minUsd = options.minUsd ?? TOPUP_MIN_USD;
  const maxUsd = options.maxUsd ?? TOPUP_MAX_USD;
  const pointsPerUsd = options.creditPointsPerUsd ?? CREDIT_POINTS_PER_USD;
  if (typeof raw !== 'string' && typeof raw !== 'number') {
    return { ok: false, reason: 'required' };
  }
  const text = String(raw).trim();
  if (!text) {
    return { ok: false, reason: 'required' };
  }
  // Reject exponents, signs, commas and more than 12 integer digits before
  // Number() can round anything; 12 digits still fit safely in cents.
  if (!/^\d{1,12}(?:\.\d*)?$/.test(text)) {
    return { ok: false, reason: 'format' };
  }
  const [whole, fraction = ''] = text.split('.');
  if (fraction.length > 2) {
    return { ok: false, reason: 'precision' };
  }
  const cents = Number(whole) * 100 + Number(fraction.padEnd(2, '0'));
  if (cents < minUsd * 100) {
    return { ok: false, reason: 'min' };
  }
  if (cents > maxUsd * 100) {
    return { ok: false, reason: 'max' };
  }
  return {
    ok: true,
    value: {
      cents,
      amountUsd: (cents / 100).toFixed(2),
      points: Math.round((cents / 100) * pointsPerUsd),
    },
  };
}

/**
 * Resolves the checkout request body. `amount_usd` is the current field; the
 * legacy `credit_amount` (points, 100 points = $1) is still accepted so a
 * browser tab holding the previous web bundle can finish its purchase.
 */
export function resolveTopUpAmount(
  body: { amount_usd?: unknown; credit_amount?: unknown },
  options: { minUsd?: number; maxUsd?: number; creditPointsPerUsd?: number } = {},
): TopUpAmountResolution {
  const amountUsd = body?.amount_usd;
  if (amountUsd === undefined || amountUsd === null || amountUsd === '') {
    const legacy = body?.credit_amount;
    if (legacy === undefined || legacy === null || legacy === '') {
      return { ok: false, reason: 'required' };
    }
    const legacyText = String(legacy).trim();
    if (!/^\d{1,12}$/.test(legacyText)) {
      return { ok: false, reason: 'format' };
    }
    const legacyPoints = Number(legacyText);
    // Old bundles sent points at the legacy 100/USD ratio. Convert that amount
    // to USD, then re-price it at the current (default 200/USD) ratio.
    if (legacyPoints % LEGACY_CREDIT_POINTS_PER_USD !== 0) {
      return { ok: false, reason: 'precision' };
    }
    return parseTopUpAmountUsd(legacyPoints / LEGACY_CREDIT_POINTS_PER_USD, options);
  }
  return parseTopUpAmountUsd(amountUsd, options);
}

/**
 * Adds whole calendar months in UTC, clamping the day for short months so
 * 36 months from Jan 31 lands on Apr 30 rather than rolling into May.
 */
export function addMonthsUtc(from: Date, months: number): Date {
  const result = new Date(from.getTime());
  const day = result.getUTCDate();
  result.setUTCDate(1);
  result.setUTCMonth(result.getUTCMonth() + months);
  const lastDay = new Date(Date.UTC(result.getUTCFullYear(), result.getUTCMonth() + 1, 0)).getUTCDate();
  result.setUTCDate(Math.min(day, lastDay));
  return result;
}

/** Expiry handed to the credit service for a completed direct top-up. */
export function topUpExpiresAt(now: Date = new Date()): string {
  return addMonthsUtc(now, TOPUP_VALIDITY_MONTHS).toISOString();
}

/** Reads the configurable maximum from the environment, defaulting to 500. */
export function maxTopUpUsdFromEnv(value: string | undefined): number {
  if (!value || !value.trim()) {
    return TOPUP_MAX_USD;
  }
  const parsed = Number(value.trim());
  if (!Number.isFinite(parsed) || parsed <= 0 || parsed > 1_000_000) {
    return TOPUP_MAX_USD;
  }
  return parsed;
}

/** Reads CREDIT_POINTS_PER_USD from the environment, defaulting to 200. */
export function creditPointsPerUsdFromEnv(value: string | undefined): number {
  if (!value || !value.trim()) {
    return CREDIT_POINTS_PER_USD;
  }
  const parsed = Number(value.trim());
  if (!Number.isInteger(parsed) || parsed <= 0 || parsed > 1_000_000) {
    return CREDIT_POINTS_PER_USD;
  }
  return parsed;
}
