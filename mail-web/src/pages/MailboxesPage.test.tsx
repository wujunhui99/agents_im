import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Mailbox, MailQuota } from '../api/mail';
import {
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  TEST_AGENT,
  TEST_DOMAINS,
  agentDomainsKey,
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

const NEW_AGENTICIM_MAILBOX: Mailbox = {
  ...NEW_MAILBOX,
  address: 'new-team@agenticim.xyz',
  domain: 'agenticim.xyz',
};

const NEW_AGTSI_MAILBOX: Mailbox = {
  ...NEW_MAILBOX,
  id: 'mbx_4',
  address: 'new-team@agtsi.xyz',
  domain: 'agtsi.xyz',
};

const QUOTA_AFTER_CLAIM: MailQuota = {
  ...QUOTA_FREE,
  used_quantity: 2,
  available_quantity: 1,
};

function summaryRoutes(overrides: Record<string, ReturnType<typeof ok>> = {}) {
  return routes({
    'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
    [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
    [agentDomainsKey]: ok(TEST_DOMAINS),
    ...overrides,
  });
}

async function waitForClaimForm() {
  expect(await screen.findByRole('heading', { name: '领取新邮箱' })).toBeInTheDocument();
  await waitFor(() => {
    expect(screen.getByLabelText('邮箱后缀')).toHaveValue('agtim.io');
  });
}

beforeEach(resetTestEnvironment);

describe('mailboxes page', () => {
  it('renders all mailboxes and the configured domain options', async () => {
    seedSession();
    installFetch(summaryRoutes());
    renderAppAt('/mailboxes');

    await waitForClaimForm();
    const domainSelect = screen.getByLabelText('邮箱后缀');
    expect(domainSelect).toHaveValue('agtim.io');
    expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual([
      '@agtim.io',
      '@agenticim.xyz',
      '@agtrsi.xyz',
      '@agtsi.xyz',
    ]);
    expect(screen.getByText('research@agtim.io')).toBeInTheDocument();
    expect(screen.getByText('全部邮箱')).toBeInTheDocument();
    expect(screen.getByText(/免费额度按账号共享：每个免费账号最多 3 个免费邮箱/)).toBeInTheDocument();
    expect(screen.getByText(/每个 Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个/)).toBeInTheDocument();
    expect(screen.getByTestId('claim-available')).toHaveTextContent('2');
  });

  it('validates the prefix client-side and does not call the claim API', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(summaryRoutes());
    renderAppAt('/mailboxes');
    await waitForClaimForm();

    const input = screen.getByLabelText('邮箱前缀');
    await user.type(input, 'ab');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('邮箱前缀长度需为 3–32 个字符。')).toBeInTheDocument();

    await user.clear(input);
    await user.type(input, 'bad..name');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('邮箱前缀不能包含连续的点（..）。')).toBeInTheDocument();

    // Uppercase input is normalised to lowercase while typing.
    await user.clear(input);
    await user.type(input, 'New-Team');
    expect(input).toHaveValue('new-team');

    const claimCalls = fetchMock.mock.calls.filter(
      ([url, init]) => String(url) === '/c/mailbox/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(claimCalls).toHaveLength(0);
  });

  it('shows a friendly reserved-prefix error returned by the server', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      summaryRoutes({
        [agentMailboxesKey]: fail(400, 'INVALID_ARGUMENT', 'prefix is reserved'),
      }),
    );
    renderAppAt('/mailboxes');
    await waitForClaimForm();
    await user.type(screen.getByLabelText('邮箱前缀'), 'admin');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));
    expect(await screen.findByText('这个前缀是系统保留名称，请换一个。')).toBeInTheDocument();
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
    await waitForClaimForm();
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
    await waitForClaimForm();
    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/邮箱额度不足或该免费额度已用完/);
    expect(alert).toHaveTextContent(/每个免费账号最多 3 个免费邮箱，每个 Agent 最多 1 个/);
    expect(alert).toHaveTextContent(/@agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个/);
    expect(alert).toHaveTextContent(/@agtim.io 及额外邮箱需要购买容量/);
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
        'GET /c/mailbox/agents': () => {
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
        [agentDomainsKey]: ok(TEST_DOMAINS),
        [agentMailboxesKey]: ok({ mailbox: NEW_MAILBOX, quota: QUOTA_AFTER_CLAIM }),
      }),
    );
    renderAppAt('/mailboxes');
    await waitForClaimForm();

    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    expect(await screen.findByRole('status')).toHaveTextContent('已领取 new-team@agtim.io');
    expect(await screen.findByTestId('mailbox-new-team@agtim.io')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByTestId('claim-available')).toHaveTextContent('1');
    });
    expect(summaryCalls).toBeGreaterThanOrEqual(2);
    expect(agentCalls).toBeGreaterThanOrEqual(2);
    expect(screen.getByLabelText('邮箱前缀')).toHaveValue('');

    const claimCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/c/mailbox/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(JSON.parse(String(claimCall?.[1]?.body))).toEqual({
      prefix: 'new-team',
      domain: 'agtim.io',
    });
  });

  it('claims a mailbox on a selected domain suffix', async () => {
    const user = userEvent.setup();
    let summaryCalls = 0;
    seedSession();
    const fetchMock = installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok(
            summaryCalls === 1
              ? { mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }
              : { mailboxes: [PRIMARY_MAILBOX, NEW_AGENTICIM_MAILBOX], quota: QUOTA_AFTER_CLAIM },
          );
        },
        [agentDomainsKey]: ok(TEST_DOMAINS),
        [agentMailboxesKey]: ok({ mailbox: NEW_AGENTICIM_MAILBOX, quota: QUOTA_AFTER_CLAIM }),
      }),
    );
    renderAppAt('/mailboxes');
    await waitForClaimForm();

    await user.selectOptions(screen.getByLabelText('邮箱后缀'), 'agenticim.xyz');
    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    expect(await screen.findByRole('status')).toHaveTextContent('已领取 new-team@agenticim.xyz');
    expect(await screen.findByTestId('mailbox-new-team@agenticim.xyz')).toBeInTheDocument();
    const claimCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/c/mailbox/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(JSON.parse(String(claimCall?.[1]?.body))).toEqual({
      prefix: 'new-team',
      domain: 'agenticim.xyz',
    });
  });

  it('claims a mailbox on the new agtsi.xyz suffix', async () => {
    const user = userEvent.setup();
    let summaryCalls = 0;
    seedSession();
    const fetchMock = installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok(
            summaryCalls === 1
              ? { mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }
              : { mailboxes: [PRIMARY_MAILBOX, NEW_AGTSI_MAILBOX], quota: QUOTA_AFTER_CLAIM },
          );
        },
        [agentDomainsKey]: ok(TEST_DOMAINS),
        [agentMailboxesKey]: ok({ mailbox: NEW_AGTSI_MAILBOX, quota: QUOTA_AFTER_CLAIM }),
      }),
    );
    renderAppAt('/mailboxes');
    await waitForClaimForm();

    await user.selectOptions(screen.getByLabelText('邮箱后缀'), 'agtsi.xyz');
    await user.type(screen.getByLabelText('邮箱前缀'), 'new-team');
    await user.click(screen.getByRole('button', { name: '领取邮箱' }));

    expect(await screen.findByRole('status')).toHaveTextContent('已领取 new-team@agtsi.xyz');
    expect(await screen.findByTestId('mailbox-new-team@agtsi.xyz')).toBeInTheDocument();
    const claimCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/c/mailbox/agents/' + TEST_AGENT.agent_id + '/mailboxes' && init?.method === 'POST',
    );
    expect(JSON.parse(String(claimCall?.[1]?.body))).toEqual({
      prefix: 'new-team',
      domain: 'agtsi.xyz',
    });
  });

  it('shows an error and disables claiming when domains fail to load', async () => {
    seedSession();
    installFetch(
      summaryRoutes({
        [agentDomainsKey]: fail(500, 'INTERNAL', 'domain service unavailable'),
      }),
    );
    renderAppAt('/mailboxes');

    expect(await screen.findByRole('heading', { name: '领取新邮箱' })).toBeInTheDocument();
    expect(await screen.findByText('domain service unavailable')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '领取邮箱' })).toBeDisabled();
    expect(screen.getByLabelText('邮箱后缀')).toBeDisabled();
  });
});
