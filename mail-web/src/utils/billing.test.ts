import { beforeEach, describe, expect, it } from 'vitest';
import { setLocale } from '../i18n';
import {
  calculateTotalCents,
  formatUsdCents,
  resolveMinQuantity,
  validatePurchaseQuantity,
} from './billing';

beforeEach(() => {
  setLocale('zh-CN');
});

describe('billing calculations', () => {
  it('computes 20 -> $4.00 and 21 -> $4.20 from the catalog unit price', () => {
    expect(calculateTotalCents('0.20', 20)).toBe(400);
    expect(calculateTotalCents('0.20', 21)).toBe(420);
    expect(formatUsdCents(400)).toBe('$4.00');
    expect(formatUsdCents(420)).toBe('$4.20');
    expect(formatUsdCents(calculateTotalCents('0.20', 21)!)).toBe('$4.20');
  });

  it('avoids floating point drift for prices such as 0.10', () => {
    expect(calculateTotalCents('0.10', 3)).toBe(30);
    expect(formatUsdCents(calculateTotalCents('0.10', 3)!)).toBe('$0.30');
    expect(formatUsdCents(calculateTotalCents('1.15', 21)!)).toBe('$24.15');
  });

  it('returns null for invalid prices, quantities or unsafe totals', () => {
    expect(calculateTotalCents('abc', 20)).toBeNull();
    expect(calculateTotalCents('-1', 20)).toBeNull();
    expect(calculateTotalCents('0.20', 0)).toBeNull();
    expect(calculateTotalCents('0.20', 2.5)).toBeNull();
    expect(calculateTotalCents('0.20', Number.MAX_SAFE_INTEGER)).toBeNull();
  });

  it('validates integer quantity at or above the minimum', () => {
    expect(validatePurchaseQuantity('20', 20)).toEqual({ ok: true, quantity: 20 });
    expect(validatePurchaseQuantity('21', 20)).toEqual({ ok: true, quantity: 21 });
    expect(validatePurchaseQuantity(' 100 ', 20)).toEqual({ ok: true, quantity: 100 });
    expect(validatePurchaseQuantity('', 20)).toEqual({ ok: false, message: '请输入购买数量。' });
    expect(validatePurchaseQuantity('19', 20)).toEqual({ ok: false, message: '最少购买 20 个。' });
    expect(validatePurchaseQuantity('20.5', 20)).toEqual({ ok: false, message: '购买数量必须是整数。' });
    expect(validatePurchaseQuantity('-20', 20)).toEqual({ ok: false, message: '购买数量必须是整数。' });
    expect(validatePurchaseQuantity('abc', 20)).toEqual({ ok: false, message: '购买数量必须是整数。' });
  });

  it('uses the backend min_quantity when present, else defaults to 20', () => {
    expect(resolveMinQuantity({ min_quantity: 25 })).toBe(25);
    expect(resolveMinQuantity({ min_quantity: 0 })).toBe(20);
    expect(resolveMinQuantity({ min_quantity: Number.NaN })).toBe(20);
    expect(resolveMinQuantity(null)).toBe(20);
  });
});
