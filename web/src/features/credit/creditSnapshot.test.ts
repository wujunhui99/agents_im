import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CreditAccount, CreditApi } from '../../api/credit';
import {
  CREDIT_REQUEST_TIMEOUT_MS,
  CREDIT_SNAPSHOT_TTL_MS,
  CreditRequestTimeoutError,
  clearCreditSnapshots,
  loadCreditBalance,
  loadCreditLedger,
  prefetchCredit,
  readBalanceSnapshot,
  readLedgerSnapshot,
  writeBalanceSnapshot,
  writeLedgerSnapshot,
} from './creditSnapshot';

const account: CreditAccount = {
  account_id: 'crd_1',
  owner_type: 'user',
  owner_id: '1001',
  currency: 'USD',
  total_amount: '20.0000',
  available_amount: '20.0000',
  permanent_available: '10.0000',
  expiring_available: '10.0000',
  frozen_amount: '0.0000',
  used_amount: '0.0000',
  version: 1,
  updated_at: '2026-12-06T01:00:00Z',
  next_expiry_at: null,
};

function createApi(overrides: Partial<CreditApi> = {}): CreditApi {
  return {
    getBalance: vi.fn(async () => account),
    getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    ...overrides,
  };
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('credit snapshots', () => {
  it('round-trips a balance snapshot only while it is fresh', () => {
    const now = 1_000_000;
    writeBalanceSnapshot('1001', account, { now });

    expect(readBalanceSnapshot('1001', 'USD', { now: now + 1000 })).toMatchObject({ available_amount: '20.0000' });
    expect(readBalanceSnapshot('1001', 'USD', { now: now + CREDIT_SNAPSHOT_TTL_MS + 1 })).toBeNull();
    // A timestamp from the future (clock moved back) is not trusted.
    expect(readBalanceSnapshot('1001', 'USD', { now: now - 120_000 })).toBeNull();
  });

  it('round-trips the first ledger page and its cursor', () => {
    writeLedgerSnapshot(
      '1001',
      {
        items: [
          {
            tx_id: 'ctx_1',
            biz_type: 'grant',
            biz_id: 'g1',
            direction: 1,
            amount: '10.0000',
            balance_after: '10.0000',
            available_after: '10.0000',
            created_at: '2026-12-06T01:00:00Z',
          },
        ],
        nextCursor: 'cursor-1',
      },
      'USD',
      { now: 1_000_000 },
    );

    const snapshot = readLedgerSnapshot('1001', 'USD', { now: 1_000_000 });
    expect(snapshot?.items).toHaveLength(1);
    expect(snapshot?.nextCursor).toBe('cursor-1');
  });

  it('drops corrupt or malformed entries instead of surfacing them', () => {
    localStorage.setItem('agents-im.credit.balance.v1:1001:USD', '{not json');
    expect(readBalanceSnapshot('1001')).toBeNull();
    expect(localStorage.getItem('agents-im.credit.balance.v1:1001:USD')).toBeNull();

    localStorage.setItem('agents-im.credit.balance.v1:1001:USD', JSON.stringify({ value: { nope: true }, cachedAt: Date.now() }));
    expect(readBalanceSnapshot('1001')).toBeNull();

    localStorage.setItem('agents-im.credit.ledger.v1:1001:USD', JSON.stringify({ value: { items: 'nope' }, cachedAt: Date.now() }));
    expect(readLedgerSnapshot('1001')).toBeNull();
  });

  it('keys snapshots by user so one account cannot paint another account balance', () => {
    writeBalanceSnapshot('1001', account, { now: 1_000_000 });
    expect(readBalanceSnapshot('2002', 'USD', { now: 1_000_000 })).toBeNull();
  });

  it('clears every currency for one user only', () => {
    writeBalanceSnapshot('1001', account, { now: 1_000_000 });
    writeBalanceSnapshot('1001', { ...account, currency: 'EUR' }, { now: 1_000_000 });
    writeBalanceSnapshot('2002', { ...account, owner_id: '2002' }, { now: 1_000_000 });

    clearCreditSnapshots('1001');

    expect(readBalanceSnapshot('1001', 'USD', { now: 1_000_000 })).toBeNull();
    expect(readBalanceSnapshot('1001', 'EUR', { now: 1_000_000 })).toBeNull();
    expect(readBalanceSnapshot('2002', 'USD', { now: 1_000_000 })).not.toBeNull();
  });
});

describe('credit loaders', () => {
  it('shares one in-flight balance request between concurrent callers and caches it', async () => {
    const api = createApi();
    const [first, second] = await Promise.all([loadCreditBalance('3003', api), loadCreditBalance('3003', api)]);

    expect(api.getBalance).toHaveBeenCalledTimes(1);
    expect(first).toBe(second);
    expect(readBalanceSnapshot('3003')).toMatchObject({ available_amount: '20.0000' });
  });

  it('retries after a failed request instead of keeping the failed promise', async () => {
    const getBalance = vi
      .fn<CreditApi['getBalance']>()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(account);
    const api = createApi({ getBalance });

    await expect(loadCreditBalance('4004', api)).rejects.toThrow('offline');
    await expect(loadCreditBalance('4004', api)).resolves.toMatchObject({ available_amount: '20.0000' });
    expect(getBalance).toHaveBeenCalledTimes(2);
  });

  it('caches the first ledger page through the shared loader', async () => {
    const getLedger = vi.fn<CreditApi['getLedger']>(async () => ({ items: [], next_cursor: 'next' }));
    const api = createApi({ getLedger });

    await loadCreditLedger('5005', api);
    expect(readLedgerSnapshot('5005')?.nextCursor).toBe('next');
    expect(getLedger).toHaveBeenCalledWith(
      '5005',
      { limit: 20, currency: 'USD' },
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
  });

  it('throttles prefetch so a hover storm cannot fan out', () => {
    const api = createApi();
    prefetchCredit('6006', api);
    prefetchCredit('6006', api);
    prefetchCredit('6006', api);

    expect(api.getBalance).toHaveBeenCalledTimes(1);
    expect(api.getLedger).toHaveBeenCalledTimes(1);
  });

  it('times out a pending balance request, aborts it, and allows a retry', async () => {
    vi.useFakeTimers();
    const getBalance = vi
      .fn<CreditApi['getBalance']>()
      .mockImplementationOnce(() => new Promise<CreditAccount>(() => undefined))
      .mockResolvedValueOnce(account);
    const api = createApi({ getBalance });

    const pending = loadCreditBalance('7007', api);
    const rejected = expect(pending).rejects.toBeInstanceOf(CreditRequestTimeoutError);
    await vi.advanceTimersByTimeAsync(CREDIT_REQUEST_TIMEOUT_MS);
    await rejected;

    // The timeout aborts the underlying fetch instead of leaving it pending.
    expect(getBalance.mock.calls[0]?.[2]?.signal?.aborted).toBe(true);

    // The timed-out key is removed from the in-flight map, so the retry starts
    // a real new request instead of reusing the stuck promise.
    await expect(loadCreditBalance('7007', api)).resolves.toMatchObject({ available_amount: '20.0000' });
    expect(getBalance).toHaveBeenCalledTimes(2);
  });

  it('times out a pending ledger request and allows a retry', async () => {
    vi.useFakeTimers();
    const getLedger = vi
      .fn<CreditApi['getLedger']>()
      .mockImplementationOnce(() => new Promise(() => undefined))
      .mockResolvedValueOnce({ items: [], next_cursor: '' });
    const api = createApi({ getLedger });

    const pending = loadCreditLedger('8008', api);
    const rejected = expect(pending).rejects.toBeInstanceOf(CreditRequestTimeoutError);
    await vi.advanceTimersByTimeAsync(CREDIT_REQUEST_TIMEOUT_MS);
    await rejected;

    await expect(loadCreditLedger('8008', api)).resolves.toMatchObject({ items: [] });
    expect(getLedger).toHaveBeenCalledTimes(2);
  });

});
