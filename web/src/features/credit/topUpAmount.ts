import { CREDIT_POINTS_PER_USD } from '../../utils/creditFormat';

/**
 * Amount rules for a custom direct top-up.
 *
 * Keep these bounds in sync with `payment/src/amount.ts`; the server is the
 * authority and re-validates every request, this copy exists so the input can
 * show an immediate error instead of waiting for a 400.
 */
export const TOPUP_MIN_USD = 1;
export const TOPUP_MAX_USD = 500;
export const TOPUP_VALIDITY_MONTHS = 36;

export type TopUpAmountError = 'required' | 'format' | 'precision' | 'min' | 'max';

export type TopUpAmount = {
  /** Amount in integer cents; one cent is exactly one point. */
  cents: number;
  /** Canonical two-decimal USD string, e.g. `"19.90"`. */
  amountUsd: string;
  points: number;
};

export type TopUpAmountParse =
  | { ok: true; value: TopUpAmount }
  | { ok: false; error: TopUpAmountError };

/**
 * Parses a user-typed USD amount. Rejects signs, exponents and separators, and
 * keeps all money arithmetic in integer cents (`0.29 * 100` is not exact).
 */
export function parseTopUpAmount(
  raw: string,
  options: { minUsd?: number; maxUsd?: number } = {},
): TopUpAmountParse {
  const minUsd = options.minUsd ?? TOPUP_MIN_USD;
  const maxUsd = options.maxUsd ?? TOPUP_MAX_USD;
  const text = raw.trim();
  if (!text) {
    return { ok: false, error: 'required' };
  }
  if (!/^\d{1,12}(?:\.\d*)?$/.test(text)) {
    return { ok: false, error: 'format' };
  }
  const [whole, fraction = ''] = text.split('.');
  if (fraction.length > 2) {
    return { ok: false, error: 'precision' };
  }
  const cents = Number(whole) * 100 + Number(fraction.padEnd(2, '0'));
  if (cents < minUsd * 100) {
    return { ok: false, error: 'min' };
  }
  if (cents > maxUsd * 100) {
    return { ok: false, error: 'max' };
  }
  return {
    ok: true,
    value: {
      cents,
      amountUsd: (cents / 100).toFixed(2),
      points: Math.round((cents / 100) * CREDIT_POINTS_PER_USD),
    },
  };
}
