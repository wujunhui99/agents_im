import { afterEach, describe, expect, it, vi } from 'vitest';
import { createCreditCheckout, getTopup } from './payments';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('payments API', () => {
  it('creates a custom direct top-up through same-origin POST /c/payment/topups with the login bearer token', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        topup_id: 'topup_1',
        checkout_url: 'https://waffo.test/checkout/1',
        amount_usd: '19.90',
        credit_amount: '1990',
      }),
    );

    await expect(
      createCreditCheckout(
        {
          buyer_identity: '1001',
          buyer_email: 'alice@example.test',
          amount_usd: '19.90',
          environment: 'uat',
        },
        { token: 'login-token', fetchImpl: fetchMock },
      ),
    ).resolves.toEqual({
      topup_id: 'topup_1',
      checkout_url: 'https://waffo.test/checkout/1',
      amount_usd: '19.90',
      credit_amount: '1990',
    });

    expect(fetchMock).toHaveBeenCalledWith(
      '/c/payment/topups',
      expect.objectContaining({
        method: 'POST',
        credentials: 'same-origin',
        headers: expect.objectContaining({
          'Content-Type': 'application/json',
          Authorization: 'Bearer login-token',
        }),
        body: JSON.stringify({
          buyer_identity: '1001',
          buyer_email: 'alice@example.test',
          amount_usd: '19.90',
          environment: 'uat',
        }),
      }),
    );
  });

  it('never calls the retired credit subscription checkout endpoint', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ topup_id: 'topup_1', checkout_url: 'https://waffo.test/checkout/1' }),
    );
    await createCreditCheckout({ buyer_identity: '1001', amount_usd: '5.00' }, { token: 'login-token', fetchImpl: fetchMock });
    for (const [url] of fetchMock.mock.calls) {
      expect(String(url)).not.toContain('/payments/subscription');
      expect(String(url)).not.toContain('/payment-api');
      expect(String(url)).not.toContain('payment-api');
    }
  });

  it('requires a login bearer token before calling the top-up endpoint', async () => {
    const fetchMock = vi.fn<typeof fetch>();
    await expect(
      createCreditCheckout({ buyer_identity: '1001', amount_usd: '5.00' }, { fetchImpl: fetchMock }),
    ).rejects.toThrow('authentication required');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('reads one top-up through GET /c/payment/topups/:id with the login bearer token', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        id: 'topup_1',
        amountUsd: '19.90',
        creditAmount: '1990',
        status: 'pending',
        checkoutUrl: 'https://waffo.test/checkout/1',
      }),
    );

    await expect(
      getTopup('topup_1', { token: 'login-token', fetchImpl: fetchMock }),
    ).resolves.toMatchObject({ id: 'topup_1', status: 'pending' });

    expect(fetchMock).toHaveBeenCalledWith(
      '/c/payment/topups/topup_1',
      expect.objectContaining({
        method: 'GET',
        credentials: 'same-origin',
        headers: expect.objectContaining({ Authorization: 'Bearer login-token' }),
      }),
    );
  });

  it('surfaces a failed checkout response as a retryable error', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ error: 'checkout_failed' }, 502));
    await expect(
      createCreditCheckout({ buyer_identity: '1001', amount_usd: '5.00' }, { token: 'login-token', fetchImpl: fetchMock }),
    ).rejects.toThrow('checkout failed: 502');
  });
});
