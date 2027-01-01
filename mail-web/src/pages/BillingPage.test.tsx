import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { redirectTo } from '../utils/redirect';
import {
  ORDER_PENDING,
  PLANS,
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  ordersKey,
  summaryKey,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
  type RouteEntry,
} from '../test/utils';

vi.mock('../utils/redirect', () => ({ redirectTo: vi.fn() }));

function billingRoutes(overrides: Record<string, RouteEntry> = {}) {
  return routes({
    [summaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
    'GET /c/mailbox/plans': ok(PLANS),
    ...overrides,
  });
}

beforeEach(() => {
  resetTestEnvironment();
  vi.mocked(redirectTo).mockClear();
});

describe('billing page', () => {
  it('calculates the price from the catalog unit price: 20 -> $4.00 and 21 -> $4.20', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(billingRoutes());
    renderAppAt('/billing');

    expect(await screen.findByTestId('order-total')).toHaveTextContent('$4.00');
    expect(screen.getAllByText('Junhui').length).toBeGreaterThan(0);
    expect(screen.getByText('额度将归属当前登录账号')).toBeInTheDocument();
    expect(screen.queryByText(/agt_/)).not.toBeInTheDocument();
    expect(screen.getByLabelText('购买数量')).toHaveValue('20');
    expect(screen.getByText('$0.20 × 20 个')).toBeInTheDocument();

    const facts = screen.getByRole('complementary', { name: '计费规则' });
    expect(facts).toHaveTextContent('每账号共 3 个免费邮箱');
    expect(facts).toHaveTextContent('@agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个');
    expect(facts).toHaveTextContent('@agtim.io 及超额邮箱使用已购买容量');
    expect(facts).toHaveTextContent('$0.20 / 个 · 12 个月');
    expect(facts).toHaveTextContent('最少购买 20 个');
    expect(facts).toHaveTextContent('一次性年付，无自动续费');

    await user.click(screen.getByRole('button', { name: '增加数量' }));
    expect(screen.getByTestId('order-total')).toHaveTextContent('$4.20');
    expect(screen.getByLabelText('购买数量')).toHaveValue('21');
    expect(screen.getByText('$0.20 × 21 个')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '减少数量' }));
    expect(screen.getByTestId('order-total')).toHaveTextContent('$4.00');
    expect(screen.getByRole('button', { name: '减少数量' })).toBeDisabled();
  });

  it('uses the backend min_quantity and marks unavailable providers as Unavailable', async () => {
    seedSession();
    installFetch(
      billingRoutes({
        'GET /c/mailbox/plans': ok({
          ...PLANS,
          min_quantity: 25,
          unit_price_usd: '0.20',
          default_provider: 'creem',
        }),
      }),
    );
    renderAppAt('/billing');

    expect(await screen.findByTestId('order-total')).toHaveTextContent('$5.00');
    expect(screen.getByLabelText('购买数量')).toHaveValue('25');
    expect(screen.getByRole('radio', { name: /Waffo/ })).toBeChecked();
    const creem = screen.getByRole('radio', { name: /Creem/ });
    expect(creem).toBeDisabled();
    expect(creem).not.toBeChecked();
    expect(screen.getByText('不可用')).toBeInTheDocument();
    expect(screen.getByText('$0.20 × 25 个')).toBeInTheDocument();
  });

  it('accepts any integer quantity above the minimum and recalculates in real time: 100 -> $20.00', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(
      billingRoutes({
        [ordersKey]: ok({
          order: {
            ...ORDER_PENDING,
            quantity: 100,
            amount_usd: '20.00',
            checkout_url: 'https://pay.example/checkout/ord_100',
          },
        }),
      }),
    );
    renderAppAt('/billing');
    const input = await screen.findByLabelText('购买数量');
    await user.clear(input);
    await user.type(input, '100');

    expect(screen.getByTestId('order-total')).toHaveTextContent('$20.00');
    expect(screen.getByText('$0.20 × 100 个')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '继续支付' }));

    await waitFor(() => {
      expect(redirectTo).toHaveBeenCalledWith('https://pay.example/checkout/ord_100');
    });
    const orderCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/c/mailbox/orders' &&
        init?.method === 'POST',
    );
    expect(JSON.parse(String(orderCall?.[1]?.body))).toEqual({ quantity: 100, provider: 'waffo' });
  });

  it('validates the quantity as an integer at or above the minimum and disables checkout', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(billingRoutes());
    renderAppAt('/billing');
    const input = await screen.findByLabelText('购买数量');
    const submit = screen.getByRole('button', { name: '继续支付' });
    expect(submit).toBeEnabled();

    await user.clear(input);
    await user.type(input, '19');
    expect(await screen.findByText('最少购买 20 个。')).toBeInTheDocument();
    expect(submit).toBeDisabled();
    expect(screen.getByTestId('order-total')).toHaveTextContent('—');

    await user.clear(input);
    await user.type(input, '20.5');
    expect(await screen.findByText('购买数量必须是整数。')).toBeInTheDocument();
    expect(submit).toBeDisabled();

    await user.clear(input);
    await user.type(input, '22');
    expect(screen.getByTestId('order-total')).toHaveTextContent('$4.40');
    expect(submit).toBeEnabled();
  });

  it('creates the order with only quantity + provider and redirects to order.checkout_url', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(
      billingRoutes({
        [ordersKey]: ok({
          order: {
            ...ORDER_PENDING,
            quantity: 21,
            amount_usd: '4.20',
            checkout_url: 'https://pay.example/checkout/ord_123',
          },
        }),
      }),
    );
    renderAppAt('/billing');
    await screen.findByTestId('order-total');
    await user.click(screen.getByRole('button', { name: '增加数量' }));
    await user.click(screen.getByRole('button', { name: '继续支付' }));

    await waitFor(() => {
      expect(redirectTo).toHaveBeenCalledWith('https://pay.example/checkout/ord_123');
    });
    expect(screen.getByRole('button', { name: '继续支付' })).toBeEnabled();
    expect(screen.queryByText('正在创建订单…')).not.toBeInTheDocument();
    const orderCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/c/mailbox/orders' &&
        init?.method === 'POST',
    );
    expect(orderCall).toBeTruthy();
    expect(JSON.parse(String(orderCall?.[1]?.body))).toEqual({ quantity: 21, provider: 'waffo' });
  });

  it('shows a friendly error when order creation fails and does not redirect', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      billingRoutes({
        [ordersKey]: {
          status: 400,
          body: { code: 'INVALID_ARGUMENT', message: 'invalid provider' },
        },
      }),
    );
    renderAppAt('/billing');
    await screen.findByTestId('order-total');
    await user.click(screen.getByRole('button', { name: '继续支付' }));
    expect(
      await screen.findByText('购买信息无效，请检查购买数量和支付渠道后重试。'),
    ).toBeInTheDocument();
    expect(redirectTo).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: '继续支付' })).toBeEnabled();
  });

  it('does not proceed when the order response has no checkout_url', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      billingRoutes({
        [ordersKey]: ok({ order: { ...ORDER_PENDING, checkout_url: undefined } }),
      }),
    );
    renderAppAt('/billing');
    await screen.findByTestId('order-total');
    await user.click(screen.getByRole('button', { name: '继续支付' }));
    expect(await screen.findByText(/缺少支付链接/)).toBeInTheDocument();
    expect(redirectTo).not.toHaveBeenCalled();
  });

  it('releases the creating-order state when restored from the back-forward cache mid-request', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      billingRoutes({
        [ordersKey]: () => new Promise(() => {}),
      }),
    );
    renderAppAt('/billing');
    await screen.findByTestId('order-total');
    await user.click(screen.getByRole('button', { name: '继续支付' }));
    expect(screen.getByRole('button', { name: '正在创建订单…' })).toBeDisabled();

    // Back from the provider checkout restores the frozen page from bfcache.
    const pageShow = new Event('pageshow');
    Object.defineProperty(pageShow, 'persisted', { value: true });
    act(() => {
      window.dispatchEvent(pageShow);
    });

    expect(await screen.findByRole('button', { name: '继续支付' })).toBeEnabled();
    expect(screen.queryByText('正在创建订单…')).not.toBeInTheDocument();
  });
});
