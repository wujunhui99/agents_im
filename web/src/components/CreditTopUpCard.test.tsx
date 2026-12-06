import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CreditAccount, CreditApi } from '../api/credit';
import type { UserProfile } from '../api/user';
import { I18nProvider } from '../i18n';
import { MePage } from '../pages/MePage';
import { writeBalanceSnapshot } from '../features/credit/creditSnapshot';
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

function renderCard(props: {
  onOpenLedger?: () => void;
  onTopUp?: () => void;
  onPrefetch?: () => void;
  topUpBusy?: boolean;
  topUpError?: string;
} = {}) {
  const api = createCreditApi();
  render(
    <I18nProvider initialLocale="zh-CN" storage={null}>
      <CreditTopUpCard profile={profile} creditApi={api} onTopUp={vi.fn()} {...props} />
    </I18nProvider>,
  );
  return { api };
}

beforeEach(() => {
  localStorage.clear();
  mocks.fetchFeatureFlags.mockReset().mockResolvedValue({ payments_enabled: true });
  mocks.readCachedFeatureFlags.mockReset().mockReturnValue(null);
  mocks.cacheFeatureFlags.mockReset();
});

afterEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
});

describe('CreditTopUpCard', () => {
  it('hides the whole block when the payments feature flag is off', async () => {
    mocks.fetchFeatureFlags.mockResolvedValue({ payments_enabled: false });
    renderCard();

    await waitFor(() => expect(mocks.fetchFeatureFlags).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('Credit')).not.toBeInTheDocument();
  });

  it('shows the formatted balance, opens the ledger, and calls the injected top-up entry', async () => {
    const user = userEvent.setup();
    const onOpenLedger = vi.fn();
    const onTopUp = vi.fn();
    renderCard({ onOpenLedger, onTopUp });

    expect(await screen.findByText('20.00 USD')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '查看 Credit 明细' }));
    expect(onOpenLedger).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '充值 Credit' }));
    expect(onTopUp).toHaveBeenCalledTimes(1);
  });

  it('reflects the injected busy state', async () => {
    renderCard({ topUpBusy: true });

    expect(await screen.findByText('20.00 USD')).toBeInTheDocument();
    const busyButton = screen.getByRole('button', { name: '充值 Credit' });
    expect(busyButton).toBeDisabled();
    expect(busyButton).toHaveAttribute('aria-busy', 'true');
    expect(within(busyButton).getByText('正在打开…')).toBeInTheDocument();
  });

  it('reflects the injected checkout error', async () => {
    renderCard({ topUpError: '无法创建支付，请稍后再试。' });

    expect(await screen.findByText('20.00 USD')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('无法创建支付');
    expect(screen.getByRole('button', { name: '充值 Credit' })).toBeEnabled();
  });

  it('shows a balance-specific error but keeps the top-up entry usable', async () => {
    const api = createCreditApi();
    vi.mocked(api.getBalance).mockRejectedValueOnce(new Error('offline'));
    const onTopUp = vi.fn();
    const user = userEvent.setup();
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <CreditTopUpCard profile={profile} creditApi={api} onTopUp={onTopUp} />
      </I18nProvider>,
    );

    expect(await screen.findByText('余额加载失败')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '充值 Credit' }));
    expect(onTopUp).toHaveBeenCalledTimes(1);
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

    expect(await screen.findByText('20.00 USD')).toBeInTheDocument();
    expect(screen.queryByText('服务')).not.toBeInTheDocument();

    const card = screen.getByRole('region', { name: 'Credit' });
    expect(card).toHaveClass('md-card', 'list-card', 'me-credit-card');
    expect(within(card).getByRole('button', { name: '查看 Credit 明细' })).toHaveClass('md-list-item');
    expect(within(card).getByRole('button', { name: '充值 Credit' })).toBeInTheDocument();

    await user.click(within(card).getByRole('button', { name: '查看 Credit 明细' }));
    expect(onOpenCredit).toHaveBeenCalledTimes(1);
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
    expect(await screen.findByText('20.00 USD')).toBeInTheDocument();
  });

  it('paints a cached balance on the first frame and still revalidates', async () => {
    mocks.readCachedFeatureFlags.mockReturnValue({ payments_enabled: true });
    writeBalanceSnapshot(profile.user_id, account);
    const { api } = renderCard();

    expect(screen.getByText('20.00 USD')).toBeInTheDocument();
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
    expect(screen.getByText('20.00 USD')).toBeInTheDocument();
    expect(screen.queryByText('余额加载失败')).not.toBeInTheDocument();
  });

  it('prefetches the ledger on hover or focus', async () => {
    const user = userEvent.setup();
    const onPrefetch = vi.fn();
    renderCard({ onPrefetch });

    await user.hover(await screen.findByRole('button', { name: '查看 Credit 明细' }));
    expect(onPrefetch).toHaveBeenCalled();
  });
});
