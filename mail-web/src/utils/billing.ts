import { formatUsdCents, parseUsdToCents } from './format';
import type { MailPlans } from '../api/mail';

export const DEFAULT_MIN_QUANTITY = 20;

export type QuantityValidation =
  | { ok: true; quantity: number }
  | { ok: false; message: string };

export function validatePurchaseQuantity(raw: string, minQuantity: number): QuantityValidation {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ok: false, message: '请输入购买数量。' };
  }
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, message: '购买数量必须是整数。' };
  }
  const quantity = Number(trimmed);
  if (!Number.isSafeInteger(quantity)) {
    return { ok: false, message: '购买数量过大，请填写有效的整数。' };
  }
  if (quantity < minQuantity) {
    return { ok: false, message: `最少购买 ${minQuantity} 个。` };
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
