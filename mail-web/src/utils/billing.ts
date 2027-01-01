import { formatUsdCents, parseUsdToCents } from './format';
import type { MailPlans } from '../api/mail';
import { getLocale, translate, type Locale } from '../i18n';

export const DEFAULT_MIN_QUANTITY = 20;

export type QuantityValidation =
  | { ok: true; quantity: number }
  | { ok: false; message: string };

export function validatePurchaseQuantity(
  raw: string,
  minQuantity: number,
  locale: Locale = getLocale(),
): QuantityValidation {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ok: false, message: translate(locale, 'billing.validation.empty') };
  }
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, message: translate(locale, 'billing.validation.integer') };
  }
  const quantity = Number(trimmed);
  if (!Number.isSafeInteger(quantity)) {
    return { ok: false, message: translate(locale, 'billing.validation.tooLarge') };
  }
  if (quantity < minQuantity) {
    return {
      ok: false,
      message: translate(locale, 'billing.validation.min', { min: minQuantity }),
    };
  }
  return { ok: true, quantity };
}

export function resolveMinQuantity(plans: Pick<MailPlans, 'min_quantity'> | null | undefined): number {
  const value = Number(plans?.min_quantity);
  if (!Number.isFinite(value) || value <= 0) {
    return DEFAULT_MIN_QUANTITY;
  }
  return Math.ceil(value);
}

export function calculateTotalCents(unitPriceUsd: string | number, quantity: number): number | null {
  const unitCents = parseUsdToCents(unitPriceUsd);
  if (unitCents === null || !Number.isSafeInteger(quantity) || quantity <= 0) {
    return null;
  }
  const total = unitCents * quantity;
  return Number.isSafeInteger(total) ? total : null;
}

export { formatUsdCents };
