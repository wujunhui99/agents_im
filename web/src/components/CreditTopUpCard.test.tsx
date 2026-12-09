import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CreditAccount, CreditApi } from '../api/credit';
import type { UserProfile } from '../api/user';
import { I18nProvider } from '../i18n';
import { MePage } from '../pages/MePage';
import { CREDIT_REQUEST_TIMEOUT_MS, writeBalanceSnapshot } from '../features/credit/creditSnapshot';
import type { CreditTopUpSelection } from '../features/credit/creditPlans';
import { CreditTopUpCard } from './CreditTopUpCard';

const mocks = vi.hoisted(() => ({
  fetchFeatureFlags: vi.fn(),
  readCachedFeatureFlags: vi.fn(),
  cacheFeatureFlags: vi.fn(),
}));

vi.mock('../api/features', () => ({
  fetchFeatureFlags: mocks.fetchFeatureFlags,
  readCachedFeatureFlags: mocks.readCachedFeatureFlags,
  cacheFeatureFlags: mocks.cacheFeatureFlags,
}));

const profile: UserProfile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice Chen',
  name: 'Alice Chen',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
  account_type: 'user',
};

const account: CreditAccount = {
  account_id: 'acc_1',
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

function createCreditApi(): CreditApi {
  return {
    getBalance: vi.fn(async () => account),
    getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
  };
}

type CardProps = {
  onOpenLedger?: () => void;
  onTopUp?: (selection: CreditTopUpSelection) => void;
  onPrefetch?: () => void;
  topUpBusy?: boolean;
  topUpError?: string;
};

function cardElement(api: CreditApi, props: CardProps) {
  return (
    <I18nProvider initialLocale="zh-CN" storage={null}>
      <CreditTopUpCard profile={profile} creditApi={api} {...props} />
    </I18nProvider>
  );
}

function renderCard(props: CardProps = {}) {
  const api = createCreditApi();
  const onTopUp = props.onTopUp ?? vi.fn();
  const view = render(cardElement(api, { ...props, onTopUp }));
  return { api, onTopUp, view };
}

beforeEach(() => {
  localStorage.clear();
  mocks.fetchFeatureFlags.mockReset().mockResolvedValue({ payments_enabled: true });
  mocks.readCachedFeatureFlags.mockReset().mockReturnValue(null);
  mocks.cacheFeatureFlags.mockReset();
});

afterEach(() => {
  vi.clearAllMocks();
  vi.useRealTimers();
  localStorage.clear();
});

describe('CreditTopUpCard', () => {
  it('hides the whole block when the payments feature flag is off', async () => {
    mocks.fetchFeatureFlags.mockResolvedValue({ payments_enabled: false });
    renderCard();

    await waitFor(() => expect(mocks.fetchFeatureFlags).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('Credit')).not.toBeInTheDocument();
  });

  it('shows the balance in points and opens the ledger', async () => {
    const user = userEvent.setup();
    const onOpenLedger = vi.fn();
    renderCard({ onOpenLedger });

    // 20.0000 USD × 200 = 4000 积分
    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText(/USD/)).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '查看 Credit 明细' }));
    expect(onOpenLedger).toHaveBeenCalledTimes(1);
  });

  it('opens a plan picker with a custom amount field and fixed subscriptions', async () => {
    const user = userEvent.setup();
    const { onTopUp } = renderCard();

    const trigger = await screen.findByRole('button', { name: '充值 Credit' });
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('选择充值方式')).not.toBeInTheDocument();

    await user.click(trigger);

    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(onTopUp).not.toHaveBeenCalled();
    expect(screen.getByText('选择充值方式')).toBeInTheDocument();
    expect(screen.getByText('1 美元 = 200 积分')).toBeInTheDocument();

    // Direct top-up: a user-entered USD amount, not a fixed $1 option.
    expect(screen.getByText('直接充值')).toBeInTheDocument();
    expect(screen.getByText('有效期 36 个月')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: '充值金额（美元）' })).toHaveValue('');
    expect(screen.getByText('输入 1 – 500 美元，最多 2 位小数')).toBeInTheDocument();
    expect(screen.queryByText(/200 积分 \/ \$1/)).not.toBeInTheDocument();

    // Subscriptions: Starter $19.90/4000 points, Pro $59.90/12000 points.
    expect(screen.getByText('订阅 Starter')).toBeInTheDocument();
    expect(screen.getByText('4000 积分 / 月')).toBeInTheDocument();
    expect(screen.getByText('$19.90 / 月')).toBeInTheDocument();
    expect(screen.getByText('订阅 Pro')).toBeInTheDocument();
    expect(screen.getByText('12000 积分 / 月')).toBeInTheDocument();
    expect(screen.getByText('$59.90 / 月')).toBeInTheDocument();
    expect(screen.getByText('订阅积分在当前订阅周期结束时过期。')).toBeInTheDocument();
  });

  it('shows the points and payment preview while typing a custom amount', async () => {
    const user = userEvent.setup();
    const { onTopUp } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    const input = screen.getByRole('textbox', { name: '充值金额（美元）' });

    await user.type(input, '5');
    expect(screen.getByText('= 1000 积分')).toBeInTheDocument();
    expect(screen.getByText('支付 $5.00，获得 1000 积分')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '支付 $5.00 充值' }));
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'topup', amountUsd: '5.00' });
  });

  it('normalizes a one-decimal amount before checkout', async () => {
    const user = userEvent.setup();
    const { onTopUp } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    await user.type(screen.getByRole('textbox', { name: '充值金额（美元）' }), '19.9');

    expect(screen.getByText('= 3980 积分')).toBeInTheDocument();
    expect(screen.getByText('支付 $19.90，获得 3980 积分')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '支付 $19.90 充值' }));
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'topup', amountUsd: '19.90' });
  });

  it('validates the amount as the user types', async () => {
    const user = userEvent.setup();
    const { onTopUp } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    const input = screen.getByRole('textbox', { name: '充值金额（美元）' });

    await user.type(input, '0.5');
    expect(screen.getByRole('alert')).toHaveTextContent('最低充值 1 美元');
    expect(screen.getByRole('button', { name: '去支付' })).toBeDisabled();

    await user.clear(input);
    await user.type(input, '501');
    expect(screen.getByRole('alert')).toHaveTextContent('单次最多充值 500 美元');

    await user.clear(input);
    await user.type(input, '1.234');
    expect(screen.getByRole('alert')).toHaveTextContent('最多 2 位小数');

    await user.clear(input);
    await user.type(input, '8');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '支付 $8.00 充值' })).toBeEnabled();
    expect(onTopUp).not.toHaveBeenCalled();
  });

  it('calls the injected top-up entry with the selected subscription plan', async () => {
    const user = userEvent.setup();
    const { onTopUp } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    await user.click(screen.getByRole('button', { name: '选择 订阅 Starter' }));
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'starter' });

    await user.click(screen.getByRole('button', { name: '选择 订阅 Pro' }));
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'pro' });
    expect(onTopUp).toHaveBeenCalledTimes(2);
  });

  it('retries the failed subscription from the picker', async () => {
    const user = userEvent.setup();
    const { api, onTopUp, view } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    await user.click(screen.getByRole('button', { name: '选择 订阅 Starter' }));
    expect(onTopUp).toHaveBeenCalledWith({ plan: 'starter' });

    view.rerender(cardElement(api, { onTopUp, topUpError: '无法创建支付，请稍后再试。' }));

    expect(screen.getByRole('alert')).toHaveTextContent('无法创建支付');
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(onTopUp).toHaveBeenCalledTimes(2);
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'starter' });
  });

  it('retries a failed top-up with the same amount', async () => {
    const user = userEvent.setup();
    const { api, onTopUp, view } = renderCard();

    await user.click(await screen.findByRole('button', { name: '充值 Credit' }));
    await user.type(screen.getByRole('textbox', { name: '充值金额（美元）' }), '7.5');
    await user.click(screen.getByRole('button', { name: '支付 $7.50 充值' }));
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'topup', amountUsd: '7.50' });

    view.rerender(cardElement(api, { onTopUp, topUpError: '无法创建支付，请稍后再试。' }));

    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(onTopUp).toHaveBeenCalledTimes(2);
    expect(onTopUp).toHaveBeenLastCalledWith({ plan: 'topup', amountUsd: '7.50' });
  });

  it('reflects the injected busy state', async () => {
    renderCard({ topUpBusy: true });

    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    const busyButton = screen.getByRole('button', { name: '充值 Credit' });
    expect(busyButton).toBeDisabled();
    expect(busyButton).toHaveAttribute('aria-busy', 'true');
    expect(within(busyButton).getByText('正在打开…')).toBeInTheDocument();
  });

  it('reflects the injected checkout error', async () => {
    renderCard({ topUpError: '无法创建支付，请稍后再试。' });

    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('无法创建支付');
    expect(screen.getByRole('button', { name: '充值 Credit' })).toBeEnabled();
  });

  it('shows a balance-specific error but keeps the top-up entry usable', async () => {
    const user = userEvent.setup();
    const api = createCreditApi();
    vi.mocked(api.getBalance).mockRejectedValueOnce(new Error('offline'));
    const onTopUp = vi.fn();
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <CreditTopUpCard profile={profile} creditApi={api} onTopUp={onTopUp} />
      </I18nProvider>,
    );

    expect(await screen.findByText('余额加载失败')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '充值 Credit' }));
    await user.type(screen.getByRole('textbox', { name: '充值金额（美元）' }), '1');
    await user.click(screen.getByRole('button', { name: '支付 $1.00 充值' }));
    expect(onTopUp).toHaveBeenCalledWith({ plan: 'topup', amountUsd: '1.00' });
  });

  it('replaces the Services card on Me with the same ListCard row structure as Feedback', async () => {
    const user = userEvent.setup();
    const onOpenCredit = vi.fn();
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <MePage
          profile={profile}
          onUpdateProfile={vi.fn()}
          onUploadAvatar={vi.fn()}
          onOpenCredit={onOpenCredit}
          creditApi={createCreditApi()}
          onTopUp={vi.fn()}
        />
      </I18nProvider>,
    );

    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('服务')).not.toBeInTheDocument();

    const card = screen.getByRole('region', { name: 'Credit' });
    expect(card).toHaveClass('md-card', 'list-card', 'me-credit-card');
    expect(within(card).getByRole('button', { name: '查看 Credit 明细' })).toHaveClass('md-list-item');
    expect(within(card).getByRole('button', { name: '充值 Credit' })).toBeInTheDocument();

    await user.click(within(card).getByRole('button', { name: '查看 Credit 明细' }));
    expect(onOpenCredit).toHaveBeenCalledTimes(1);
  });

  it('uses the English points unit and plan copy', async () => {
    const user = userEvent.setup();
    render(
      <I18nProvider initialLocale="en-US" storage={null}>
        <CreditTopUpCard profile={profile} creditApi={createCreditApi()} onTopUp={vi.fn()} />
      </I18nProvider>,
    );

    expect(await screen.findByText('4000 points')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Top up credits' }));
    await user.type(screen.getByRole('textbox', { name: 'Amount (USD)' }), '5');
    expect(screen.getByText('= 1000 points')).toBeInTheDocument();
    expect(screen.getByText('Pay $5.00 for 1000 points')).toBeInTheDocument();
    expect(screen.getByText('Valid for 36 months')).toBeInTheDocument();
    expect(screen.getByText('4000 points / month')).toBeInTheDocument();
    expect(screen.getByText('$19.90 / month')).toBeInTheDocument();
    expect(screen.getByText('12000 points / month')).toBeInTheDocument();
    expect(screen.getByText('$59.90 / month')).toBeInTheDocument();
  });

  it('requests the balance in parallel with /features instead of waiting for the flag', async () => {
    let resolveFlags: ((flags: { payments_enabled: boolean }) => void) | undefined;
    mocks.fetchFeatureFlags.mockReturnValue(
      new Promise((resolve) => {
        resolveFlags = resolve;
      }),
    );
    const { api } = renderCard();

    await waitFor(() => expect(api.getBalance).toHaveBeenCalledTimes(1));
    // The card itself still waits for the flag, but the balance request no
    // longer sits behind it.
    expect(screen.queryByText('Credit')).not.toBeInTheDocument();

    resolveFlags?.({ payments_enabled: true });
    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
  });

  it('paints a cached balance on the first frame and still revalidates', async () => {
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    writeBalanceSnapshot(profile.user_id, account);
    const { api } = renderCard();

    expect(screen.getByText('4000 积分')).toBeInTheDocument();
    await waitFor(() => expect(api.getBalance).toHaveBeenCalledTimes(1));
  });

  it('keeps the cached balance when the refresh fails', async () => {
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    writeBalanceSnapshot(profile.user_id, account);
    const api = createCreditApi();
    vi.mocked(api.getBalance).mockRejectedValue(new Error('offline'));
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <CreditTopUpCard profile={profile} creditApi={api} onTopUp={vi.fn()} />
      </I18nProvider>,
    );

    await waitFor(() => expect(api.getBalance).toHaveBeenCalledTimes(1));
    expect(screen.getByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('余额加载失败')).not.toBeInTheDocument();
  });

  it('prefetches the ledger on hover or focus', async () => {
    const user = userEvent.setup();
    const onPrefetch = vi.fn();
    renderCard({ onPrefetch });

    await user.hover(await screen.findByRole('button', { name: '查看 Credit 明细' }));
    expect(onPrefetch).toHaveBeenCalled();
  });

  it('does not lose a balance response when the feature flag arrives before it', async () => {
    // First visit: no cached flag, no snapshot. /features resolves first (the
    // common case, it is much smaller than the balance query), then the balance
    // request resolves. The card must still leave the loading state.
    mocks.fetchFeatureFlags.mockResolvedValue({ payments_enabled: true });
    let resolveBalance: ((value: CreditAccount) => void) | undefined;
    const api: CreditApi = {
      getBalance: vi.fn(
        () =>
          new Promise<CreditAccount>((resolve) => {
            resolveBalance = resolve;
          }),
      ),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <CreditTopUpCard profile={profile} creditApi={api} onTopUp={vi.fn()} />
      </I18nProvider>,
    );

    await waitFor(() => expect(api.getBalance).toHaveBeenCalledTimes(1));
    // The flag has arrived and the card is rendered while the balance is still
    // in flight.
    expect(await screen.findByText('Credit')).toBeInTheDocument();
    expect(screen.getByText('加载中…')).toBeInTheDocument();

    resolveBalance?.(account);
    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('加载中…')).not.toBeInTheDocument();
  });

  it('shows an error with retry when the first balance request fails', async () => {
    const user = userEvent.setup();
    // A cached flag means the flag fetch does not race the balance request, so
    // this test sees exactly one attempt before the explicit retry.
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    const failedAccountApi: CreditApi = {
      getBalance: vi
        .fn<CreditApi['getBalance']>()
        .mockRejectedValueOnce(new Error('HTTP 500'))
        .mockResolvedValueOnce(account),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    render(cardElement(failedAccountApi, { onTopUp: vi.fn() }));

    expect(await screen.findByText('余额加载失败')).toBeInTheDocument();
    const retry = screen.getByRole('button', { name: '重试加载余额' });
    await user.click(retry);

    expect(await screen.findByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('余额加载失败')).not.toBeInTheDocument();
    expect(failedAccountApi.getBalance).toHaveBeenCalledTimes(2);
  });

  it('turns a never-settling balance request into an error with retry', async () => {
    vi.useFakeTimers();
    const pendingAccountApi: CreditApi = {
      getBalance: vi
        .fn<CreditApi['getBalance']>()
        .mockImplementationOnce(() => new Promise<CreditAccount>(() => undefined))
        .mockResolvedValueOnce(account),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    render(cardElement(pendingAccountApi, { onTopUp: vi.fn() }));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText('加载中…')).toBeInTheDocument();

    // The loader's own 9s timeout ends the loading state; the 10s watchdog is
    // only a second line of defence.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CREDIT_REQUEST_TIMEOUT_MS);
    });
    expect(screen.getByText('余额加载失败')).toBeInTheDocument();
    expect(screen.queryByText('加载中…')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '重试加载余额' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText('4000 积分')).toBeInTheDocument();
  });

  it('keeps a cached balance while a refresh is pending and after it times out', async () => {
    vi.useFakeTimers();
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    writeBalanceSnapshot(profile.user_id, account);
    const pendingAccountApi: CreditApi = {
      getBalance: vi.fn(() => new Promise<CreditAccount>(() => undefined)),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    render(cardElement(pendingAccountApi, { onTopUp: vi.fn() }));

    expect(screen.getByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('加载中…')).not.toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(CREDIT_REQUEST_TIMEOUT_MS);
    });
    // A failed background refresh never replaces the cached value with an
    // error.
    expect(screen.getByText('4000 积分')).toBeInTheDocument();
    expect(screen.queryByText('余额加载失败')).not.toBeInTheDocument();
  });

  it('renders a zero balance instead of loading when the account does not exist yet', async () => {
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    const zeroAccount: CreditAccount = {
      ...account,
      account_id: '',
      total_amount: '0.0000',
      available_amount: '0.0000',
      permanent_available: '0.0000',
      expiring_available: '0.0000',
      used_amount: '0.0000',
      version: 0,
      updated_at: '0001-01-01T00:00:00Z',
    };
    const zeroApi: CreditApi = {
      getBalance: vi.fn(async () => zeroAccount),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    render(cardElement(zeroApi, { onTopUp: vi.fn() }));

    expect(await screen.findByText('0 积分')).toBeInTheDocument();
    expect(screen.queryByText('加载中…')).not.toBeInTheDocument();
    expect(screen.queryByText('余额加载失败')).not.toBeInTheDocument();
  });

});
