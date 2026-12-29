import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Mailbox, MailQuota } from '../api/mail';
import {
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  TEST_AGENT,
  agentMailboxesKey,
  agentSummaryKey,
  fail,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
} from '../test/utils';

const NEW_MAILBOX: Mailbox = {
  id: 'mbx_3',
  address: 'new-team@agtim.io',
  prefix: 'new-team',
  domain: 'agtim.io',
  is_primary: false,
  status: 'active',
  created_at: '2026-12-29T11:00:00Z',
};

const QUOTA_AFTER_CLAIM: MailQuota = {
  ...QUOTA_FREE,
  used_quantity: 2,
  available_quantity: 0,
  claim_capacity: 0,
};

function summaryRoutes(overrides: Record<string, ReturnType<typeof ok>> = {}) {
  return routes({
    'GET /api/mail/agents': ok({ agents: [TEST_AGENT] }),
    [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
    ...overrides,
  });
}

beforeEach(resetTestEnvironment);

describe('mailboxes page', () => {
  it('renders all mailboxes and the fixed @agtim.io suffix', async () => {
    seedSession();
    installFetch(summaryRoutes());
    renderAppAt('/mailboxes');

    expect(await screen.findByRole('heading', { name: '领取新邮箱' })).toBeInTheDocument();
    expect(screen.getAllByText('@agtim.io').length).toBeGreaterThan(0);
    expect(screen.getByText('research@agtim.io')).toBeInTheDocument();
    expect(screen.getByText('全部邮箱')).toBeInTheDocument();
    expect(screen.getByTestId('claim-available')).toHaveTextContent('1');
  });

  it('validates the prefix client-side and does not call the claim API', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(summaryRoutes());
    renderAppAt('/mailboxes');
    await screen.findByRole('heading', { name: '领取新邮箱' });

    const input = screen.getByLabelText('邮箱前缀');
    await user.type(input, 'ab');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('邮箱前缀长度需为 3–32 个字符。')).toBeInTheDocument();

    await user.clear(input);
    await user.type(input, 'admin');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('这个前缀是系统保留名称，请换一个。')).toBeInTheDocument();

    await user.clear(input);
    await user.type(input, 'bad..name');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('邮箱前缀不能包含连续的点（..）。')).toBeInTheDocument();

    // Uppercase input is normalised to lowercase while typing.
    await user.clear(input);
    await user.type(input, 'New-Team');
    expect(input).toHaveValue('new-team');

    const claimCalls = fetchMock.mock.calls.filter(
      ([url, init]) => String(url) === '/api/mail/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(claimCalls).toHaveLength(0);
  });

  it('shows a friendly prefix-taken error from the server', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      summaryRoutes({
        [agentMailboxesKey]: fail(409, 'ALREADY_EXISTS', 'mailbox already exists'),
      }),
    );
    renderAppAt('/mailboxes');
    await screen.findByRole('heading', { name: '领取新邮箱' });
    await user.type(screen.getByLabelText('邮箱前缀'), 'research');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(
      await screen.findByText('这个邮箱前缀已被占用，请换一个前缀试试。'),
    ).toBeInTheDocument();
    expect(screen.getByLabelText('邮箱前缀')).toHaveValue('research');
  });

  it('distinguishes quota errors from prefix errors', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      summaryRoutes({
        [agentMailboxesKey]: fail(409, 'QUOTA_EXCEEDED', 'quota exceeded'),
      }),
    );
    renderAppAt('/mailboxes');
    await screen.findByRole('heading', { name: '领取新邮箱' });
    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/邮箱额度不足，无法领取新的邮箱/);
    expect(alert).toHaveTextContent(/前往 Billing/);
    expect(screen.getByLabelText('邮箱前缀')).toHaveValue('new-team');
  });

  it('claims a mailbox with {prefix, domain}, then refreshes the list and quota', async () => {
    const user = userEvent.setup();
    let summaryCalls = 0;
    let agentCalls = 0;
    seedSession();
    const fetchMock = installFetch(
      routes({
        'GET /api/mail/agents': () => {
          agentCalls += 1;
          return ok({ agents: [TEST_AGENT] });
        },
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok(
            summaryCalls === 1
              ? { mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }
              : { mailboxes: [PRIMARY_MAILBOX, NEW_MAILBOX], quota: QUOTA_AFTER_CLAIM },
          );
        },
        [agentMailboxesKey]: ok({ mailbox: NEW_MAILBOX, quota: QUOTA_AFTER_CLAIM }),
      }),
    );
    renderAppAt('/mailboxes');
    await screen.findByRole('heading', { name: '领取新邮箱' });

    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    expect(await screen.findByRole('status')).toHaveTextContent('已领取 new-team@agtim.io');
    expect(await screen.findByTestId('mailbox-new-team@agtim.io')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByTestId('claim-available')).toHaveTextContent('0');
    });
    expect(summaryCalls).toBeGreaterThanOrEqual(2);
    expect(agentCalls).toBeGreaterThanOrEqual(2);
    expect(screen.getByLabelText('邮箱前缀')).toHaveValue('');

    const claimCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/mail/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(JSON.parse(String(claimCall?.[1]?.body))).toEqual({
      prefix: 'new-team',
      domain: 'agtim.io',
    });
  });
});
