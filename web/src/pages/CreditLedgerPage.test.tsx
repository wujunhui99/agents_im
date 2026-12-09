import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  CreditAccount,
  CreditApi,
  CreditLedgerEntry,
  CreditLedgerPage as CreditLedgerPageData,
} from '../api/credit';
import type { UserProfile } from '../api/user';
import { I18nProvider } from '../i18n';
import { writeBalanceSnapshot, writeLedgerSnapshot } from '../features/credit/creditSnapshot';
import { CreditLedgerPage } from './CreditLedgerPage';

const profile: UserProfile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice Chen',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
};

const account: CreditAccount = {
  account_id: 'acc_1',
  owner_type: 'user',
  owner_id: '1001',
  currency: 'USD',
  total_amount: '30.0000',
  available_amount: '30.0000',
  permanent_available: '10.0000',
  expiring_available: '20.0000',
  frozen_amount: '0.0000',
  used_amount: '20.0000',
  version: 4,
  updated_at: '2026-12-06T01:00:00Z',
  next_expiry_at: '2027-01-01T00:00:00Z',
};

function entry(overrides: Partial<CreditLedgerEntry>): CreditLedgerEntry {
  return {
    tx_id: 'ctx_1',
    biz_type: 'grant',
    biz_id: 'grant_1',
    direction: 1,
    amount: '50.0000',
    balance_after: '50.0000',
    available_after: '50.0000',
    reason: 'welcome',
    created_at: '2026-12-05T10:00:00Z',
    ...overrides,
  };
}

const grant = entry({});
const spend = entry({
  tx_id: 'ctx_2',
  biz_type: 'mcp_call',
  biz_id: 'call_1',
  direction: -1,
  amount: '20.0000',
  balance_after: '30.0000',
  available_after: '30.0000',
  reason: '',
  created_at: '2026-12-06T10:00:00Z',
});

function createApi(
  pages: CreditLedgerPageData[],
  balance: () => Promise<CreditAccount> = async () => account,
): CreditApi {
  let index = 0;
  return {
    getBalance: vi.fn(() => balance()),
    getLedger: vi.fn(async () => {
      const page = pages[Math.min(index, pages.length - 1)];
      index += 1;
      return page;
    }),
  };
}

function renderPage(api: CreditApi) {
  render(
    <I18nProvider initialLocale="zh-CN" storage={null}>
      <CreditLedgerPage profile={profile} creditApi={api} />
    </I18nProvider>,
  );
}

beforeEach(() => {
  // Snapshots are per-user first-paint state; keep every test cold so error
  // and empty states are not masked by a previous test's cached page.
  localStorage.clear();
});

describe('CreditLedgerPage', () => {
  it('shows the available balance and every ledger field', async () => {
    renderPage(createApi([{ items: [grant, spend], next_cursor: '' }]));

    const balanceCard = await screen.findByRole('region', { name: '可用余额' });
    expect(within(balanceCard).getByText('6000 积分')).toBeInTheDocument();
    expect(screen.getByText('+10000 积分')).toBeInTheDocument();
    expect(screen.getByText('-4000 积分')).toBeInTheDocument();
    expect(screen.getByText('收入')).toBeInTheDocument();
    expect(screen.getByText('支出')).toBeInTheDocument();
    expect(screen.getByText('welcome')).toBeInTheDocument();
    expect(screen.getByText('mcp_call')).toBeInTheDocument();
    expect(screen.getAllByText('余额').length).toBeGreaterThanOrEqual(2);
    expect(document.querySelectorAll('time')).toHaveLength(2);

    // Balance card splits permanent/expiring credit.
    expect(screen.getByText('永久')).toBeInTheDocument();
    expect(screen.getByText('即将过期')).toBeInTheDocument();
    expect(screen.getByText('下次过期：2027/01/01')).toBeInTheDocument();
    expect(screen.getByText('充值积分有效期 36 个月；订阅积分在当前订阅周期结束时过期。')).toBeInTheDocument();
  });

  it('loads the next page with the cursor from the first page', async () => {
    const user = userEvent.setup();
    const api = createApi([
      { items: [grant], next_cursor: 'cursor_2' },
      { items: [spend], next_cursor: '' },
    ]);
    renderPage(api);

    await user.click(await screen.findByRole('button', { name: '加载更多' }));

    await waitFor(() => expect(screen.getByText('-4000 积分')).toBeInTheDocument());
    expect(api.getLedger).toHaveBeenLastCalledWith('1001', { limit: 20, cursor: 'cursor_2' });
    expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument();
  });

  it('shows an empty state when the ledger has no entries', async () => {
    renderPage(createApi([{ items: [], next_cursor: '' }]));
    expect(await screen.findByText('暂无 Credit 记录')).toBeInTheDocument();
  });

  it('shows load errors and retries from scratch', async () => {
    const user = userEvent.setup();
    const getLedger = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ items: [grant], next_cursor: '' });
    const getBalance = vi.fn(async () => account);
    const api: CreditApi = { getBalance, getLedger };
    renderPage(api);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法加载 Credit 明细');

    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText('+10000 积分')).toBeInTheDocument();
    expect(getLedger).toHaveBeenCalledTimes(2);
  });

  it('shows a balance-specific error but still renders the ledger', async () => {
    renderPage(
      createApi([{ items: [grant], next_cursor: '' }], async () => {
        throw new Error('offline');
      }),
    );

    expect(await screen.findByText('余额加载失败')).toBeInTheDocument();
    expect(await screen.findByText('+10000 积分')).toBeInTheDocument();
  });
  it('paints the cached page on the first frame and revalidates in the background', async () => {
    writeBalanceSnapshot(profile.user_id, account);
    writeLedgerSnapshot(profile.user_id, { items: [grant], nextCursor: '' });
    let resolveLedger: ((page: CreditLedgerPageData) => void) | undefined;
    const api: CreditApi = {
      getBalance: vi.fn(async () => account),
      getLedger: vi.fn(
        () =>
          new Promise<CreditLedgerPageData>((resolve) => {
            resolveLedger = resolve;
          }),
      ),
    };
    renderPage(api);

    expect(screen.getByText('6000 积分')).toBeInTheDocument();
    expect(screen.getByText('+10000 积分')).toBeInTheDocument();

    resolveLedger?.({ items: [spend], next_cursor: '' });
    expect(await screen.findByText('-4000 积分')).toBeInTheDocument();
  });

  it('renders skeleton rows instead of a bare loading line on a cold visit', () => {
    const api: CreditApi = {
      getBalance: vi.fn(() => new Promise<CreditAccount>(() => {})),
      getLedger: vi.fn(() => new Promise<CreditLedgerPageData>(() => {})),
    };
    renderPage(api);

    expect(document.querySelectorAll('.credit-ledger-skeleton-row')).toHaveLength(3);
  });

  it('offers a balance retry even when the ledger itself succeeded', async () => {
    const user = userEvent.setup();
    let fail = true;
    const api: CreditApi = {
      getBalance: vi.fn(async () => {
        if (fail) {
          throw new Error('HTTP 500');
        }
        return account;
      }),
      getLedger: vi.fn(async () => ({ items: [], next_cursor: '' })),
    };
    // A distinct user id keeps this test off the in-flight promise that the
    // "never settles" test above intentionally leaves for user 1001.
    render(
      <I18nProvider initialLocale="zh-CN" storage={null}>
        <CreditLedgerPage profile={{ ...profile, user_id: '9009' }} creditApi={api} />
      </I18nProvider>,
    );

    expect(await screen.findByText('余额加载失败')).toBeInTheDocument();
    expect(api.getLedger).toHaveBeenCalledTimes(1);

    fail = false;
    await user.click(screen.getByRole('button', { name: '重试加载余额' }));
    expect(await screen.findByText('6000 积分')).toBeInTheDocument();
    expect(api.getBalance).toHaveBeenCalledTimes(2);
  });

});
