import { screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import {
  ORDER_PENDING,
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  TEST_AGENT,
  agentSummaryKey,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
} from '../test/utils';

const ORDER_KEY = 'GET /c/mailbox/orders/ord_123';

beforeEach(resetTestEnvironment);

describe('billing success page', () => {
  it('shows the granted result, order details and refreshes the summary', async () => {
    seedSession();
    let summaryCalls = 0;
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE });
        },
        [ORDER_KEY]: async () => {
          // Resolve after the initial agent/summary load so the post-purchase
          // summary refresh is observable as a second request.
          await new Promise((resolve) => setTimeout(resolve, 30));
          return ok({ order: { ...ORDER_PENDING, status: 'granted' } });
        },
      }),
    );
    renderAppAt('/billing/success?order=ord_123');

    expect(await screen.findByRole('heading', { name: '邮箱额度已到账' })).toBeInTheDocument();
    expect(screen.getByText('ord_123')).toBeInTheDocument();
    expect(screen.getByText('$4.00')).toBeInTheDocument();
    expect(screen.getByText('已到账')).toBeInTheDocument();
    expect(screen.getByText('20 个')).toBeInTheDocument();
    await waitFor(() => {
      expect(summaryCalls).toBeGreaterThanOrEqual(2);
    });
    expect(screen.getByRole('link', { name: '查看总览' })).toBeInTheDocument();
  });

  it('polls a pending order until it reaches a final status', async () => {
    seedSession();
    let orderCalls = 0;
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
        [ORDER_KEY]: () => {
          orderCalls += 1;
          return ok({
            order: { ...ORDER_PENDING, status: orderCalls === 1 ? 'pending' : 'granted' },
          });
        },
      }),
    );
    renderAppAt('/billing/success?order=ord_123');

    // Wait for the pending-specific hint first: the loading and pending
    // branches both render the same heading, so the loading heading may be
    // swapped out before an assertion on it runs.
    expect(await screen.findByText(/自动查询一次/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '正在确认支付结果' })).toBeInTheDocument();
    expect(
      await screen.findByRole('heading', { name: '邮箱额度已到账' }, { timeout: 6000 }),
    ).toBeInTheDocument();
    expect(orderCalls).toBeGreaterThanOrEqual(2);
  });

  it('shows the paid state as a success result', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
        [ORDER_KEY]: ok({ order: { ...ORDER_PENDING, status: 'paid' } }),
      }),
    );
    renderAppAt('/billing/success?order=ord_123');
    expect(await screen.findByRole('heading', { name: '支付成功' })).toBeInTheDocument();
    expect(screen.getByText('已支付')).toBeInTheDocument();
  });

  it('shows a failed order with retry links', async () => {
    seedSession();
    let summaryCalls = 0;
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE });
        },
        [ORDER_KEY]: ok({ order: { ...ORDER_PENDING, status: 'failed' } }),
      }),
    );
    renderAppAt('/billing/success?order=ord_123');

    expect(await screen.findByRole('heading', { name: '支付失败' })).toBeInTheDocument();
    expect(screen.getByText('已失败')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '重新购买' })).toBeInTheDocument();
    await waitFor(() => {
      expect(summaryCalls).toBe(1);
    });
  });

  it('shows the missing-order state without querying an order', async () => {
    seedSession();
    const fetchMock = installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
      }),
    );
    renderAppAt('/billing/success');
    expect(await screen.findByRole('heading', { name: '缺少订单号' })).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(([url]) => String(url).includes('/c/mailbox/orders/')),
    ).toBe(false);
  });
});
