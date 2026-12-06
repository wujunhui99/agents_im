import { afterEach, describe, expect, it, vi } from 'vitest';
import { createCreditCheckout, createSubscriptionCheckout } from './payments';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function stubFetch(response: () => Response) {
  const fetchMock = vi.fn<typeof fetch>(async () => response());
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('payments API', () => {
  it('creates a direct top-up through /api/payments/checkout with 100 points', async () => {
    const fetchMock = stubFetch(() =>
      jsonResponse({ topup_id: 'topup_1', checkout_url: 'https://waffo.test/checkout/1' }),
    );

    await expect(
      createCreditCheckout({
        buyer_identity: '1001',
        buyer_email: 'alice@example.test',
        credit_amount: '100',
        environment: 'uat',
      }),
    ).resolves.toEqual({ topup_id: 'topup_1', checkout_url: 'https://waffo.test/checkout/1' });

    expect(fetchMock).toHaveBeenCalledWith(
      'http://localhost:8788/api/payments/checkout',
      expect.objectContaining({
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          buyer_identity: '1001',
          buyer_email: 'alice@example.test',
          credit_amount: '100',
          environment: 'uat',
        }),
      }),
    );
  });

  it('creates a subscription through /api/payments/subscription with the plan id', async () => {
    const fetchMock = stubFetch(() =>
      jsonResponse({ topup_id: 'sub_1', checkout_url: 'https://waffo.test/sub/1' }),
    );

    await expect(
      createSubscriptionCheckout({
        buyer_identity: '1001',
        buyer_email: 'alice@example.test',
        plan: 'starter',
        environment: 'prod',
      }),
    ).resolves.toEqual({ topup_id: 'sub_1', checkout_url: 'https://waffo.test/sub/1' });

    expect(fetchMock).toHaveBeenCalledWith(
      'http://localhost:8788/api/payments/subscription',
      expect.objectContaining({
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          buyer_identity: '1001',
          buyer_email: 'alice@example.test',
          plan: 'starter',
          environment: 'prod',
        }),
      }),
    );
  });

  it('surfaces a failed checkout response as a retryable error', async () => {
    stubFetch(() => jsonResponse({ error: 'checkout_failed' }, 502));

    await expect(
      createSubscriptionCheckout({ buyer_identity: '1001', plan: 'pro' }),
    ).rejects.toThrow('checkout failed: 502');
  });
});
