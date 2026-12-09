import { describe, expect, it } from 'vitest';
import type { CreditLedgerEntry } from '../api/credit';
import {
  CREDIT_POINTS_PER_USD,
  creditPointsValue,
  creditPointsWithSign,
  formatCreditPoints,
  formatCreditPointsWithUnit,
  formatCreditPrice,
  formatPointsCount,
} from './creditFormat';

const formatNumber = (value: number, options?: Intl.NumberFormatOptions) =>
  new Intl.NumberFormat('zh-CN', options).format(value);

function entry(overrides: Partial<CreditLedgerEntry>): CreditLedgerEntry {
  return {
    tx_id: 'ctx_1',
    biz_type: 'grant',
    biz_id: 'grant_1',
    direction: 1,
    amount: '50.0000',
    balance_after: '50.0000',
    available_after: '50.0000',
    created_at: '2026-12-05T10:00:00Z',
    ...overrides,
  };
}

describe('credit points formatting', () => {
  it('converts USD to points at 1 USD = 200 points', () => {
    expect(CREDIT_POINTS_PER_USD).toBe(200);
    expect(creditPointsValue('20.0000')).toBe(4000);
    expect(formatCreditPoints('20.0000', formatNumber)).toBe('4000');
    expect(formatCreditPointsWithUnit('20.0000', formatNumber, '积分')).toBe('4000 积分');
  });

  it('keeps sub-point precision without floating-point noise', () => {
    expect(formatCreditPoints('0.2900', formatNumber)).toBe('58');
    expect(formatCreditPoints('0.0001', formatNumber)).toBe('0.02');
    expect(formatCreditPoints(null, formatNumber)).toBe('0');
  });

  it('formats plan points and prices for the picker', () => {
    expect(formatPointsCount(4000, formatNumber)).toBe('4000');
    expect(formatCreditPrice(19.9, formatNumber)).toBe('$19.90');
    expect(formatCreditPrice(59.9, formatNumber)).toBe('$59.90');
    expect(formatCreditPrice(1, formatNumber, 0)).toBe('$1');
  });

  it('adds the income/expense sign to points amounts', () => {
    expect(creditPointsWithSign(entry({ direction: 1, amount: '50.0000' }), formatNumber, '积分')).toBe(
      '+10000 积分',
    );
    expect(creditPointsWithSign(entry({ direction: -1, amount: '20.0000' }), formatNumber, '积分')).toBe(
      '-4000 积分',
    );
  });
});
