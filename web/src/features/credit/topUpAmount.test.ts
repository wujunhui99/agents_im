import { describe, expect, it } from 'vitest';
import { TOPUP_MAX_USD, TOPUP_MIN_USD, parseTopUpAmount } from './topUpAmount';

describe('parseTopUpAmount', () => {
  it('turns whole-dollar input into a canonical amount and points', () => {
    expect(parseTopUpAmount('5')).toEqual({
      ok: true,
      value: { cents: 500, amountUsd: '5.00', points: 1000 },
    });
    expect(parseTopUpAmount('100')).toEqual({
      ok: true,
      value: { cents: 10_000, amountUsd: '100.00', points: 20_000 },
    });
  });

  it('keeps cents exact for one and two decimal input', () => {
    expect(parseTopUpAmount('19.9')).toEqual({
      ok: true,
      value: { cents: 1990, amountUsd: '19.90', points: 3980 },
    });
    expect(parseTopUpAmount('19.99')).toEqual({
      ok: true,
      value: { cents: 1999, amountUsd: '19.99', points: 3998 },
    });
  });

  it('accepts the documented bounds', () => {
    expect(parseTopUpAmount(String(TOPUP_MIN_USD)).ok).toBe(true);
    expect(parseTopUpAmount(String(TOPUP_MAX_USD)).ok).toBe(true);
  });

  it('rejects amounts outside the range', () => {
    expect(parseTopUpAmount('0')).toEqual({ ok: false, error: 'min' });
    expect(parseTopUpAmount('0.99')).toEqual({ ok: false, error: 'min' });
    expect(parseTopUpAmount('500.01')).toEqual({ ok: false, error: 'max' });
    expect(parseTopUpAmount('999999')).toEqual({ ok: false, error: 'max' });
  });

  it('treats a trailing decimal point as a whole-dollar amount', () => {
    expect(parseTopUpAmount('1.')).toEqual({
      ok: true,
      value: { cents: 100, amountUsd: '1.00', points: 200 },
    });
  });

  it('rejects more than two decimals', () => {
    expect(parseTopUpAmount('1.234')).toEqual({ ok: false, error: 'precision' });
  });

  it('rejects empty, signed and exponent input', () => {
    expect(parseTopUpAmount('')).toEqual({ ok: false, error: 'required' });
    expect(parseTopUpAmount('   ')).toEqual({ ok: false, error: 'required' });
    expect(parseTopUpAmount('abc')).toEqual({ ok: false, error: 'format' });
    expect(parseTopUpAmount('-5')).toEqual({ ok: false, error: 'format' });
    expect(parseTopUpAmount('1e3')).toEqual({ ok: false, error: 'format' });
    expect(parseTopUpAmount('1,000')).toEqual({ ok: false, error: 'format' });
  });

  it('honours caller-provided limits', () => {
    expect(parseTopUpAmount('101', { maxUsd: 100 })).toEqual({ ok: false, error: 'max' });
    expect(parseTopUpAmount('100', { maxUsd: 100 })).toEqual({
      ok: true,
      value: { cents: 10_000, amountUsd: '100.00', points: 20_000 },
    });
  });
});
