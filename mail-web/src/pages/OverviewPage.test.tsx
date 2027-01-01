import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { MAIL_AUTH_STORAGE_KEY } from '../auth/session';
import { EMPTY_AGENT_COPY_KEY } from '../components/EmptyAgentState';
import { translate } from '../i18n';
import {
  PRIMARY_MAILBOX,
  QUOTA_EXTENDED,
  QUOTA_FREE,
  READONLY_MAILBOX,
  TEST_AGENT,
  agentSummaryKey,
  fail,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
} from '../test/utils';

const EMPTY_AGENT_COPY = translate('zh-CN', EMPTY_AGENT_COPY_KEY);

beforeEach(resetTestEnvironment);

describe('overview page', () => {
  it('renders quota numbers and mailbox states for the paired agent', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({
          mailboxes: [PRIMARY_MAILBOX, READONLY_MAILBOX],
          quota: QUOTA_EXTENDED,
        }),
      }),
    );

    renderAppAt('/');

    expect(await screen.findByText('research@agtim.io')).toBeInTheDocument();
    expect(screen.getByText('ops@agtim.io')).toBeInTheDocument();
    expect(screen.getByText('主邮箱')).toBeInTheDocument();
    expect(screen.getByText('只读')).toBeInTheDocument();
    expect(screen.getByText('Research Agent')).toBeInTheDocument();

    expect(screen.getByTestId('quota-free')).toHaveTextContent('3');
    expect(screen.getByTestId('quota-purchased')).toHaveTextContent('3');
    expect(screen.getByTestId('quota-used')).toHaveTextContent('3');
    expect(screen.getByTestId('quota-available')).toHaveTextContent('3');
    expect(screen.getByTestId('quota-available-big')).toHaveTextContent('3');
    expect(screen.getByRole('progressbar', { name: '邮箱额度使用进度' })).toHaveAttribute(
      'aria-valuenow',
      '3',
    );
    expect(screen.getByRole('progressbar', { name: '邮箱额度使用进度' })).toHaveAttribute(
      'aria-valuemax',
      '6',
    );
    expect(
      screen.getByText('免费额度按账号共享：每个免费账号最多 3 个免费邮箱，每个 Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀最多 1 个；@agtim.io 与超额邮箱使用已购买容量。'),
    ).toBeInTheDocument();

    expect(screen.getByRole('link', { name: /领取邮箱/ })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /购买更多/ })).toBeInTheDocument();
    expect(screen.queryByText(EMPTY_AGENT_COPY)).not.toBeInTheDocument();
  });

  it('shows the empty agent state (no fake agent) and reloads on refresh', async () => {
    const user = userEvent.setup();
    let agentCalls = 0;
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': () => {
          agentCalls += 1;
          return ok({ agents: agentCalls === 1 ? [] : [TEST_AGENT] });
        },
        [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
      }),
    );

    renderAppAt('/');

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    expect(screen.getByText('尚未关联 Agent')).toBeInTheDocument();
    expect(screen.queryByText(/agt_/)).not.toBeInTheDocument();
    expect(screen.queryByText('research@agtim.io')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '刷新' }));

    expect(await screen.findByText('research@agtim.io')).toBeInTheDocument();
    expect(agentCalls).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText(EMPTY_AGENT_COPY)).not.toBeInTheDocument();
  });

  it('shows an empty-mailbox call to action instead of fake mailboxes', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({ mailboxes: [], quota: QUOTA_FREE }),
      }),
    );
    renderAppAt('/');
    expect(await screen.findByText('还没有邮箱')).toBeInTheDocument();
    expect(screen.queryByTestId(/^mailbox-/)).not.toBeInTheDocument();
  });

  it('clears the session and returns to the auth screen when the API answers 401', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': fail(401, 'UNAUTHENTICATED', 'token expired'),
      }),
    );
    renderAppAt('/');

    expect(await screen.findByText('登录状态已失效，请重新登录。')).toBeInTheDocument();
    await waitFor(() => {
      expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
    });
    expect(screen.getByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
  });

  it('shows a warning inside the quota panel when over quota', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
        [agentSummaryKey]: ok({
          mailboxes: [PRIMARY_MAILBOX],
          quota: { ...QUOTA_FREE, used_quantity: 3, available_quantity: 0, over_quota: true },
        }),
      }),
    );
    renderAppAt('/');
    expect(await screen.findByText(/当前已超出可用额度/)).toBeInTheDocument();
  });
});
