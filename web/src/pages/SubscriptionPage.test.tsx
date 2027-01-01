import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  Subscription,
  SubscriptionApi,
  SubscriptionCatalog,
  SubscriptionOverview,
} from '../api/subscription';
import { I18nProvider } from '../i18n';
import { SubscriptionPage } from './SubscriptionPage';

const catalog: SubscriptionCatalog = {
  currency: 'USD',
  plans: [
    { code: 'starter', name: 'Starter', price_usd: '4.99', price_cents: 499, agents: 12, mailboxes: 12, available: true },
    { code: 'plus', name: 'Plus', price_usd: '9.99', price_cents: 999, agents: 27, mailboxes: 27, available: true },
    { code: 'pro', name: 'Pro', price_usd: '19.99', price_cents: 1999, agents: 60, mailboxes: 60, available: true },
    { code: 'max', name: 'Max', price_usd: '59.99', price_cents: 5999, agents: 200, mailboxes: 200, available: true },
  ],
};

const activeSubscription: Subscription = {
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
  subscription: activeSubscription,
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

const pendingSubscription: Subscription = {
  ...activeSubscription,
  status: 'pending',
  checkout_url: 'https://creem.test/checkout/1',
};

function makeApi(overrides: Partial<SubscriptionApi> = {}): SubscriptionApi {
  return {
    getPlans: vi.fn(async () => catalog),
    getSubscription: vi.fn(async () => overview),
    createCheckout: vi.fn(async () => ({
      checkout_url: 'https://creem.test/checkout/1',
      subscription: pendingSubscription,
    })),
    upgrade: vi.fn(async () => ({ subscription: activeSubscription })),
    cancel: vi.fn(async () => ({
      subscription: { ...activeSubscription, status: 'scheduled_cancel', cancel_at_period_end: true },
    })),
    resume: vi.fn(async () => ({ subscription: activeSubscription })),
    getPortal: vi.fn(async () => ({ url: 'https://creem.test/portal/1' })),
    ...overrides,
  };
}

function renderPage(api: SubscriptionApi, launchExternal = vi.fn()) {
  return render(
    <I18nProvider initialLocale="en-US" storage={null}>
      <SubscriptionPage api={api} launchExternal={launchExternal} />
    </I18nProvider>,
  );
}

beforeEach(() => {
  window.history.replaceState({}, '', '/me/subscription');
});

afterEach(() => {
  vi.useRealTimers();
});

describe('SubscriptionPage', () => {
  it('renders the 4 plans with prices and quotas, current status, date, and usage', async () => {
    const api = makeApi();
    renderPage(api);

    expect(screen.getAllByText('Loading subscription…').length).toBeGreaterThanOrEqual(1);
    expect(await screen.findByText('Current plan: Plus')).toBeInTheDocument();
    expect(screen.getByText('Active')).toBeInTheDocument();
    expect(screen.getByText(/Next renewal date:/)).toBeInTheDocument();
    expect(screen.getByText('2 / 30')).toBeInTheDocument();
    expect(screen.getByText('4 / 30')).toBeInTheDocument();
    expect(screen.getByText('Paid plan seats included: 27')).toBeInTheDocument();

    for (const [name, price, quota] of [
      ['Starter', '$4.99', '12 agents + 12 mailboxes'],
      ['Plus', '$9.99', '27 agents + 27 mailboxes'],
      ['Pro', '$19.99', '60 agents + 60 mailboxes'],
      ['Max', '$59.99', '200 agents + 200 mailboxes'],
    ] as const) {
      const card = screen.getByRole('region', { name });
      expect(within(card).getByText(name)).toBeInTheDocument();
      expect(within(card).getByText(price)).toBeInTheDocument();
      expect(within(card).getByText('/ month')).toBeInTheDocument();
      expect(within(card).getByText(quota)).toBeInTheDocument();
      expect(within(card).getByText('in addition to the free quota')).toBeInTheDocument();
    }
    expect(screen.getAllByText(/free quota/i).length).toBeGreaterThanOrEqual(5);

    const currentCard = screen.getByRole('region', { name: 'Plus' });
    expect(within(currentCard).getByRole('button', { name: 'Current plan' })).toBeDisabled();
    expect(within(screen.getByRole('region', { name: 'Starter' })).getByRole('button', { name: 'Downgrade' })).toBeEnabled();
    expect(within(screen.getByRole('region', { name: 'Pro' })).getByRole('button', { name: 'Upgrade' })).toBeEnabled();
    expect(within(screen.getByRole('region', { name: 'Max' })).getByRole('button', { name: 'Upgrade' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Cancel subscription' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Manage billing' })).toBeInTheDocument();
    expect(api.getPlans).toHaveBeenCalledTimes(1);
    expect(api.getSubscription).toHaveBeenCalledTimes(1);
  });

  it('shows an explicit load error and retries both requests', async () => {
    const user = userEvent.setup();
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce(overview);
    const getPlans = vi
      .fn<SubscriptionApi['getPlans']>()
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce(catalog);
    renderPage(makeApi({ getSubscription, getPlans }));

    expect((await screen.findAllByText('Could not load subscription information')).length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByRole('alert').some((node) => node.textContent?.includes('network down'))).toBe(true);
    const retryButtons = screen.getAllByRole('button', { name: 'Retry' });
    expect(retryButtons.length).toBeGreaterThanOrEqual(2);
    await user.click(retryButtons[0]);
    await user.click(retryButtons[1]);
    expect(await screen.findByText('Current plan: Plus')).toBeInTheDocument();
    expect(await screen.findByRole('region', { name: 'Starter' })).toBeInTheDocument();
    expect(getSubscription).toHaveBeenCalledTimes(2);
    expect(getPlans).toHaveBeenCalledTimes(2);
  });

  it('confirms an upgrade with prorated-charge wording before calling the API', async () => {
    const user = userEvent.setup();
    const proSubscription: Subscription = { ...activeSubscription, plan: 'pro', plan_name: 'Pro' };
    const upgrade = vi.fn(async () => ({ subscription: proSubscription }));
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockResolvedValueOnce(overview)
      .mockResolvedValueOnce({ ...overview, subscription: proSubscription });
    const api = makeApi({ upgrade, getSubscription });
    renderPage(api);

    await screen.findByText('Current plan: Plus');
    const proCard = screen.getByRole('region', { name: 'Pro' });
    await user.click(within(proCard).getByRole('button', { name: 'Upgrade' }));

    const dialog = screen.getByRole('alertdialog');
    expect(within(dialog).getByText('Confirm upgrade')).toBeInTheDocument();
    expect(within(dialog).getByText(/prorated price difference/i)).toBeInTheDocument();
    expect(upgrade).not.toHaveBeenCalled();

    await user.click(within(dialog).getByRole('button', { name: 'Upgrade and pay difference' }));
    await waitFor(() => expect(upgrade).toHaveBeenCalledWith('pro'));
    expect(await screen.findByText('Your plan has been upgraded.')).toBeInTheDocument();
    expect(await screen.findByText('Current plan: Pro')).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(getSubscription).toHaveBeenCalledTimes(2);
  });

  it('shows the upgrade payment error and does not claim success', async () => {
    const user = userEvent.setup();
    const upgrade = vi.fn(async () => {
      throw new Error('card declined');
    });
    const api = makeApi({ upgrade });
    renderPage(api);

    await screen.findByText('Current plan: Plus');
    await user.click(within(screen.getByRole('region', { name: 'Max' })).getByRole('button', { name: 'Upgrade' }));
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Upgrade and pay difference' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('card declined');
    expect(screen.queryByText('Your plan has been upgraded.')).not.toBeInTheDocument();
    expect(screen.getByText('Current plan: Plus')).toBeInTheDocument();
  });

  it('confirms a downgrade at period end and shows the pending downgrade notice', async () => {
    const user = userEvent.setup();
    const downgraded: Subscription = { ...activeSubscription, pending_plan: 'starter' };
    const upgrade = vi.fn(async () => ({ subscription: downgraded }));
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockResolvedValueOnce(overview)
      .mockResolvedValueOnce({ ...overview, subscription: downgraded });
    renderPage(makeApi({ upgrade, getSubscription }));

    await screen.findByText('Current plan: Plus');
    await user.click(within(screen.getByRole('region', { name: 'Starter' })).getByRole('button', { name: 'Downgrade' }));

    const dialog = screen.getByRole('alertdialog');
    expect(within(dialog).getAllByText('Confirm downgrade').length).toBeGreaterThanOrEqual(1);
    expect(within(dialog).getByText(/end of the current billing period/i)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Confirm downgrade' }));

    await waitFor(() => expect(upgrade).toHaveBeenCalledWith('starter'));
    expect(await screen.findByText('Your downgrade is scheduled for the end of the current billing period.')).toBeInTheDocument();
    expect(await screen.findByText(/Downgrade to Starter is scheduled for/)).toBeInTheDocument();
  });

  it('cancels at period end, then resumes from the scheduled-cancel notice', async () => {
    const user = userEvent.setup();
    const canceled: Subscription = {
      ...activeSubscription,
      status: 'scheduled_cancel',
      cancel_at_period_end: true,
    };
    const cancel = vi.fn(async () => ({ subscription: canceled }));
    const resume = vi.fn(async () => ({ subscription: activeSubscription }));
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockResolvedValueOnce(overview)
      .mockResolvedValueOnce({ ...overview, subscription: canceled })
      .mockResolvedValueOnce({ ...overview, subscription: activeSubscription });
    renderPage(makeApi({ cancel, resume, getSubscription }));

    await screen.findByText('Current plan: Plus');
    await user.click(screen.getByRole('button', { name: 'Cancel subscription' }));
    const dialog = screen.getByRole('alertdialog');
    expect(within(dialog).getByText(/will not renew/i)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Confirm cancellation' }));

    await waitFor(() => expect(cancel).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('Your subscription is scheduled to cancel at the end of the current billing period.')).toBeInTheDocument();
    expect(await screen.findByText(/will be canceled at the end of the current billing period/)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Resume subscription' }));
    await waitFor(() => expect(resume).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('Your subscription has been resumed.')).toBeInTheDocument();
  });

  it('opens the billing portal URL and reports portal failures explicitly', async () => {
    const user = userEvent.setup();
    const launch = vi.fn();
    const getPortal = vi.fn(async () => ({ url: 'https://creem.test/portal/1' }));
    renderPage(makeApi({ getPortal }), launch);

    await screen.findByText('Current plan: Plus');
    await user.click(screen.getByRole('button', { name: 'Manage billing' }));
    await waitFor(() => expect(launch).toHaveBeenCalledWith('https://creem.test/portal/1'));
    expect(getPortal).toHaveBeenCalledTimes(1);
  });

  it('blocks unsafe portal URLs and reports the error', async () => {
    const user = userEvent.setup();
    const launch = vi.fn();
    renderPage(makeApi({ getPortal: vi.fn(async () => ({ url: 'javascript:alert(1)' })) }), launch);
    await screen.findByText('Current plan: Plus');
    await user.click(screen.getByRole('button', { name: 'Manage billing' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Billing portal URL is unavailable');
    expect(launch).not.toHaveBeenCalled();
  });

  it('starts a checkout for a plan when no subscription exists, then shows the pending state', async () => {
    const user = userEvent.setup();
    const launch = vi.fn();
    const createCheckout = vi.fn(async () => ({
      checkout_url: 'https://creem.test/checkout/2',
      subscription: pendingSubscription,
    }));
    const getSubscription = vi.fn(async () => ({ ...overview, subscription: null }));
    renderPage(makeApi({ createCheckout, getSubscription }), launch);

    expect(await screen.findByText('You do not have an active subscription')).toBeInTheDocument();
    const plusCard = screen.getByRole('region', { name: 'Plus' });
    await user.click(within(plusCard).getByRole('button', { name: 'Subscribe' }));
    await waitFor(() => expect(createCheckout).toHaveBeenCalledWith('plus'));
    expect(launch).toHaveBeenCalledWith('https://creem.test/checkout/2');
    const currentCard = await screen.findByRole('region', { name: 'Current subscription' });
    expect(within(currentCard).getByText('Payment pending')).toBeInTheDocument();
    expect(screen.getAllByText(/Checkout has been started for/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByRole('button', { name: 'Continue checkout' }).length).toBeGreaterThanOrEqual(1);
  });

  it('polls GET /subscription on checkout=success until the subscription is active', async () => {
    vi.useFakeTimers();
    window.history.replaceState({}, '', '/me/subscription?checkout=success');
    const pendingOverview: SubscriptionOverview = { ...overview, subscription: pendingSubscription };
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockResolvedValueOnce(pendingOverview)
      .mockResolvedValueOnce(overview);
    renderPage(makeApi({ getSubscription }));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText('Payment received. Waiting for the subscription to activate…')).toBeInTheDocument();
    expect(screen.queryByText('Your subscription is active.')).not.toBeInTheDocument();
    expect(getSubscription).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(getSubscription).toHaveBeenCalledTimes(2);
    expect(screen.getByText('Your subscription is active.')).toBeInTheDocument();
    expect(screen.getByText('Current plan: Plus')).toBeInTheDocument();
  });

  it('cancels a pending checkout and returns to the plan picker', async () => {
    const user = userEvent.setup();
    const canceled: Subscription = {
      ...pendingSubscription,
      status: 'canceled',
      checkout_url: null,
    };
    const cancel = vi.fn(async () => ({ subscription: canceled }));
    const getSubscription = vi
      .fn<SubscriptionApi['getSubscription']>()
      .mockResolvedValueOnce({ ...overview, subscription: pendingSubscription })
      .mockResolvedValueOnce({ ...overview, subscription: null });
    renderPage(makeApi({ cancel, getSubscription }));

    expect(await screen.findByText(/Checkout has been started for/)).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'Continue checkout' }).length).toBeGreaterThanOrEqual(1);
    await user.click(screen.getByRole('button', { name: 'Cancel checkout' }));
    const dialog = screen.getByRole('alertdialog');
    expect(within(dialog).getByText(/no longer be shown here/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel checkout' }));

    await waitFor(() => expect(cancel).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('Checkout canceled.')).toBeInTheDocument();
    expect(await screen.findByText('You do not have an active subscription')).toBeInTheDocument();
    expect(screen.queryByText(/Checkout has been started for/)).not.toBeInTheDocument();
    expect(screen.queryAllByRole('button', { name: 'Continue checkout' })).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Manage billing' })).not.toBeInTheDocument();
    expect(within(screen.getByRole('region', { name: 'Plus' })).getByRole('button', { name: 'Subscribe' })).toBeEnabled();
    expect(getSubscription).toHaveBeenCalledTimes(2);
  });

  it('keeps polling without fake success and reports a timeout when activation never arrives', async () => {
    vi.useFakeTimers();
    window.history.replaceState({}, '', '/me/subscription?checkout=success');
    const pendingOverview: SubscriptionOverview = { ...overview, subscription: pendingSubscription };
    const getSubscription = vi.fn(async () => pendingOverview);
    renderPage(makeApi({ getSubscription }));

    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText('Payment received. Waiting for the subscription to activate…')).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000 * 20);
    });
    expect(screen.getByText('We could not confirm activation yet. If you completed payment, refresh in a moment.')).toBeInTheDocument();
    expect(screen.queryByText('Your subscription is active.')).not.toBeInTheDocument();
    expect(getSubscription).toHaveBeenCalledTimes(21);
  });

  it('shows the canceled checkout message and does not poll', async () => {
    vi.useFakeTimers();
    window.history.replaceState({}, '', '/me/subscription?checkout=cancel');
    const getSubscription = vi.fn(async () => ({ ...overview, subscription: null }));
    renderPage(makeApi({ getSubscription }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText('Checkout was canceled. No charge was made.')).toBeInTheDocument();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(9000);
    });
    expect(getSubscription).toHaveBeenCalledTimes(1);
  });
});
