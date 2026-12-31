import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, createApiClient } from './client';
import { createSubscriptionApi, planRank, type SubscriptionCatalog, type SubscriptionOverview } from './subscription';

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function envelope(data: unknown, status = 200) {
  return jsonResponse({ code: 'OK', message: 'ok', data }, status);
}

const catalog: SubscriptionCatalog = {
  currency: 'USD',
  plans: [
    { code: 'starter', name: 'Starter', price_usd: '4.99', price_cents: 499, agents: 12, mailboxes: 12, available: true },
    { code: 'plus', name: 'Plus', price_usd: '9.99', price_cents: 999, agents: 27, mailboxes: 27, available: true },
    { code: 'pro', name: 'Pro', price_usd: '19.99', price_cents: 1999, agents: 60, mailboxes: 60, available: true },
    { code: 'max', name: 'Max', price_usd: '59.99', price_cents: 5999, agents: 200, mailboxes: 200, available: true },
  ],
};

const subscription = {
  id: 'ssub_abc',
  owner_account_id: 'hum_human',
  plan: 'plus',
  plan_name: 'Plus',
  status: 'active',
  pending_plan: null,
  cancel_at_period_end: false,
  current_period_start: '2026-12-01T00:00:00Z',
  current_period_end: '2027-01-01T00:00:00Z',
  entitlements: { agents: 27, mailboxes: 27 },
  checkout_url: null,
};

const overview: SubscriptionOverview = {
  subscription,
  usage: {
    agents: { used: 2, limit: 30 },
    mailboxes: {
      used: 4,
      service_capacity: 30,
      plan_seats: 27,
      base_quantity: 3,
      purchased_quantity: 0,
      available_quantity: 26,
      over_quota: 0,
    },
  },
};

function stubFetch(respond: (path: string, init?: RequestInit) => Response) {
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const path = typeof input === 'string' ? input : input instanceof URL ? input.pathname : input.url;
    return respond(path, init);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function testApi() {
  return createSubscriptionApi(createApiClient({ getToken: () => 'test-token' }));
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('subscription API', () => {
  it('defaults to the same-origin /c/payment/subscription base path', async () => {
    const fetchMock = stubFetch(() => envelope(catalog));
    await expect(createSubscriptionApi().getPlans()).resolves.toEqual(catalog);
    expect(fetchMock).toHaveBeenCalledWith('/c/payment/subscription/plans', expect.objectContaining({ method: 'GET' }));
  });

  it('loads the catalog from GET /c/payment/subscription/plans with auth', async () => {
    const fetchMock = stubFetch(() => envelope(catalog));
    await expect(testApi().getPlans()).resolves.toEqual(catalog);
    expect(fetchMock).toHaveBeenCalledWith(
      '/c/payment/subscription/plans',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer test-token' }),
      }),
    );
  });

  it('loads subscription and usage from GET /c/payment/subscription', async () => {
    const fetchMock = stubFetch(() => envelope(overview));
    await expect(testApi().getSubscription()).resolves.toEqual(overview);
    expect(fetchMock).toHaveBeenCalledWith('/c/payment/subscription', expect.objectContaining({ method: 'GET' }));
  });

  it('creates checkout with only the plan code', async () => {
    const fetchMock = stubFetch(() =>
      envelope({ checkout_url: 'https://creem.test/checkout/1', subscription: { ...subscription, status: 'pending' } }, 201),
    );
    await expect(testApi().createCheckout('plus')).resolves.toMatchObject({
      checkout_url: 'https://creem.test/checkout/1',
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/c/payment/subscription/checkout',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ plan: 'plus' }),
      }),
    );
  });

  it('proxies upgrade, cancel, resume, and portal', async () => {
    const fetchMock = stubFetch((path) => {
      if (path === '/c/payment/subscription/portal') {
        return envelope({ url: 'https://creem.test/portal/1' });
      }
      return envelope({ subscription });
    });
    const api = testApi();
    await expect(api.upgrade('max')).resolves.toEqual({ subscription });
    await expect(api.cancel()).resolves.toEqual({ subscription });
    await expect(api.resume()).resolves.toEqual({ subscription });
    await expect(api.getPortal()).resolves.toEqual({ url: 'https://creem.test/portal/1' });

    expect(fetchMock).toHaveBeenCalledWith(
      '/c/payment/subscription/upgrade',
      expect.objectContaining({ method: 'POST', body: JSON.stringify({ plan: 'max' }) }),
    );
    expect(fetchMock).toHaveBeenCalledWith('/c/payment/subscription/cancel', expect.objectContaining({ method: 'POST' }));
    expect(fetchMock).toHaveBeenCalledWith('/c/payment/subscription/resume', expect.objectContaining({ method: 'POST' }));
    expect(fetchMock).toHaveBeenCalledWith('/c/payment/subscription/portal', expect.objectContaining({ method: 'POST' }));
  });

  it('keeps the gateway 402 payment error code and message', async () => {
    stubFetch(() => jsonResponse({ code: 'PAYMENT_DECLINED', message: 'card declined', data: null }, 402));
    const error = await testApi().upgrade('max').catch((caught: unknown) => caught);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 402, code: 'PAYMENT_DECLINED', message: 'card declined' });
  });

  it('keeps the gateway 409 conflict code', async () => {
    stubFetch(() => jsonResponse({ code: 'SUBSCRIPTION_ACTIVE', message: 'already active', data: null }, 409));
    await expect(testApi().createCheckout('plus')).rejects.toMatchObject({
      status: 409,
      code: 'SUBSCRIPTION_ACTIVE',
      message: 'already active',
    });
  });

  it('rejects malformed success envelopes instead of pretending success', async () => {
    stubFetch((path) => {
      if (path === '/c/payment/subscription/plans') return envelope({ currency: 'USD' });
      if (path === '/c/payment/subscription/checkout') return envelope({ subscription }, 201);
      if (path === '/c/payment/subscription/portal') return envelope({});
      if (path === '/c/payment/subscription/upgrade') return envelope({});
      return envelope({});
    });
    const api = testApi();
    await expect(api.getPlans()).rejects.toThrow('Invalid subscription plans response');
    await expect(api.getSubscription()).rejects.toThrow('Invalid subscription response');
    await expect(api.createCheckout('plus')).rejects.toThrow('Checkout URL is unavailable');
    await expect(api.getPortal()).rejects.toThrow('Billing portal URL is unavailable');
    await expect(api.upgrade('max')).rejects.toThrow('Invalid subscription response');
  });

  it('orders plans by rank', () => {
    expect(planRank('starter')).toBeLessThan(planRank('plus'));
    expect(planRank('plus')).toBeLessThan(planRank('pro'));
    expect(planRank('pro')).toBeLessThan(planRank('max'));
    expect(planRank('unknown')).toBe(-1);
  });
});
