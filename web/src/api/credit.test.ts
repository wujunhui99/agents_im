import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createCreditApi, emptyCreditAccount } from './credit';

const account = {
  account_id: 'acc_1',
  owner_type: 'user',
  owner_id: '1001',
  currency: 'USD',
  total_amount: '30.0000',
  available_amount: '20.0000',
  permanent_available: '10.0000',
  expiring_available: '10.0000',
  frozen_amount: '0.0000',
  used_amount: '10.0000',
  version: 3,
  updated_at: '2026-12-06T01:00:00Z',
  next_expiry_at: '2027-01-01T00:00:00Z',
};

const entry = {
  tx_id: 'ctx_1',
  biz_type: 'grant',
  biz_id: 'grant_1',
  direction: 1,
  amount: '10.0000',
  balance_after: '30.0000',
  available_after: '20.0000',
  reason: 'welcome',
  created_at: '2026-12-06T01:00:00Z',
};

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify({ code: 'OK', message: 'ok', data: body }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('credit API adapter', () => {
  it('reads the balance and ledger with the browser JWT', async () => {
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.includes('/c/credit/balance')) {
        return jsonResponse({ account });
      }
      return jsonResponse({ items: [entry], next_cursor: 'cursor_2' });
    });
    const api = createCreditApi(
      createApiClient({ baseUrl: 'http://api.test', getToken: () => 'jwt-token', fetchImpl: fetcher }),
    );

    await expect(api.getBalance('1001')).resolves.toEqual(account);
    expect(fetcher).toHaveBeenLastCalledWith(
      'http://api.test/c/credit/balance?owner_type=user&owner_id=1001&currency=USD',
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: 'Bearer jwt-token' }),
      }),
    );

    await expect(api.getLedger('1001', { limit: 20, cursor: 'cursor_1' })).resolves.toEqual({
      items: [entry],
      next_cursor: 'cursor_2',
    });
    expect(fetcher).toHaveBeenLastCalledWith(
      'http://api.test/c/credit/ledger?owner_type=user&owner_id=1001&currency=USD&limit=20&cursor=cursor_1',
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: 'Bearer jwt-token' }),
      }),
    );
  });

  it('falls back to an empty account and an empty page when the service omits data', async () => {
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      return jsonResponse(url.includes('/c/credit/balance') ? {} : {});
    });
    const api = createCreditApi(createApiClient({ baseUrl: 'http://api.test', fetchImpl: fetcher }));

    await expect(api.getBalance('1001')).resolves.toEqual(emptyCreditAccount('1001'));
    await expect(api.getLedger('1001')).resolves.toEqual({ items: [], next_cursor: '' });
  });
});
