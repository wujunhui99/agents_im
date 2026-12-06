import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { UserProfile } from '../../api/user';
import { I18nProvider } from '../../i18n';
import { useCreditTopUp } from './useCreditTopUp';

const mocks = vi.hoisted(() => ({
  createCreditCheckout: vi.fn(),
  createSubscriptionCheckout: vi.fn(),
}));

vi.mock('../../api/payments', () => ({
  createCreditCheckout: mocks.createCreditCheckout,
  createSubscriptionCheckout: mocks.createSubscriptionCheckout,
}));

const profile: UserProfile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice Chen',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
};

function wrapper({ children }: { children: ReactNode }) {
  return (
    <I18nProvider initialLocale="zh-CN" storage={null}>
      {children}
    </I18nProvider>
  );
}

function renderTopUp() {
  const launchCheckout = vi.fn();
  const hook = renderHook(() => useCreditTopUp({ profile, launchCheckout }), { wrapper });
  return { ...hook, launchCheckout };
}

beforeEach(() => {
  mocks.createCreditCheckout.mockReset();
  mocks.createSubscriptionCheckout.mockReset();
});

describe('useCreditTopUp', () => {
  it('creates a 100-point direct top-up and hands the URL to the launcher', async () => {
    mocks.createCreditCheckout.mockResolvedValue({
      topup_id: 'topup_1',
      checkout_url: 'https://waffo.test/checkout/1',
    });
    const { result, launchCheckout } = renderTopUp();

    await act(async () => {
      await result.current.topUp();
    });

    expect(mocks.createCreditCheckout).toHaveBeenCalledWith(
      expect.objectContaining({
        buyer_identity: '1001',
        buyer_email: 'alice@example.test',
        credit_amount: '100',
      }),
    );
    expect(mocks.createSubscriptionCheckout).not.toHaveBeenCalled();
    expect(launchCheckout).toHaveBeenCalledWith('https://waffo.test/checkout/1');
    expect(result.current.busy).toBe(false);
    expect(result.current.error).toBe('');
  });

  it.each([
    ['starter', 'https://waffo.test/sub/starter'],
    ['pro', 'https://waffo.test/sub/pro'],
  ] as const)('creates a %s subscription checkout', async (plan, checkoutUrl) => {
    mocks.createSubscriptionCheckout.mockResolvedValue({
      topup_id: `sub_${plan}`,
      checkout_url: checkoutUrl,
    });
    const { result, launchCheckout } = renderTopUp();

    await act(async () => {
      await result.current.topUp(plan);
    });

    expect(mocks.createSubscriptionCheckout).toHaveBeenCalledWith(
      expect.objectContaining({
        buyer_identity: '1001',
        buyer_email: 'alice@example.test',
        plan,
      }),
    );
    expect(mocks.createCreditCheckout).not.toHaveBeenCalled();
    expect(launchCheckout).toHaveBeenCalledWith(checkoutUrl);
    expect(result.current.error).toBe('');
  });

  it('clears the error and creates a brand-new top-up session when retrying after a failure', async () => {
    mocks.createCreditCheckout
      .mockRejectedValueOnce(new Error('checkout failed'))
      .mockResolvedValueOnce({ topup_id: 'topup_2', checkout_url: 'https://waffo.test/checkout/2' });
    const { result, launchCheckout } = renderTopUp();

    await act(async () => {
      await result.current.topUp('topup');
    });
    expect(result.current.error).toBe('无法创建支付，请稍后再试。');
    expect(result.current.busy).toBe(false);
    expect(launchCheckout).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.topUp('topup');
    });

    expect(result.current.error).toBe('');
    expect(launchCheckout).toHaveBeenCalledWith('https://waffo.test/checkout/2');
    expect(mocks.createCreditCheckout).toHaveBeenCalledTimes(2);
  });

  it('creates a fresh subscription session when a subscription attempt fails and is retried', async () => {
    mocks.createSubscriptionCheckout
      .mockRejectedValueOnce(new Error('checkout failed'))
      .mockResolvedValueOnce({ topup_id: 'sub_2', checkout_url: 'https://waffo.test/sub/2' });
    const { result, launchCheckout } = renderTopUp();

    await act(async () => {
      await result.current.topUp('starter');
    });
    expect(result.current.error).toBe('无法创建支付，请稍后再试。');
    expect(launchCheckout).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.topUp('starter');
    });

    expect(result.current.error).toBe('');
    expect(mocks.createSubscriptionCheckout).toHaveBeenCalledTimes(2);
    expect(launchCheckout).toHaveBeenCalledWith('https://waffo.test/sub/2');
  });

  it('never replays a previous top-up session: every click creates a fresh checkout', async () => {
    mocks.createCreditCheckout
      .mockResolvedValueOnce({ topup_id: 'topup_1', checkout_url: 'https://waffo.test/checkout/1' })
      .mockResolvedValueOnce({ topup_id: 'topup_2', checkout_url: 'https://waffo.test/checkout/2' });
    const { result, launchCheckout } = renderTopUp();

    await act(async () => {
      await result.current.topUp();
    });
    await act(async () => {
      await result.current.topUp();
    });

    expect(mocks.createCreditCheckout).toHaveBeenCalledTimes(2);
    expect(launchCheckout).toHaveBeenNthCalledWith(1, 'https://waffo.test/checkout/1');
    expect(launchCheckout).toHaveBeenNthCalledWith(2, 'https://waffo.test/checkout/2');
  });

  it('resets a failed attempt when the page is restored from bfcache', async () => {
    mocks.createCreditCheckout.mockRejectedValueOnce(new Error('checkout failed'));
    const { result } = renderTopUp();

    await act(async () => {
      await result.current.topUp();
    });
    expect(result.current.error).not.toBe('');

    act(() => {
      const event = new Event('pageshow') as PageTransitionEvent;
      Object.defineProperty(event, 'persisted', { value: true });
      window.dispatchEvent(event);
    });

    expect(result.current.error).toBe('');
    expect(result.current.busy).toBe(false);
  });
});
