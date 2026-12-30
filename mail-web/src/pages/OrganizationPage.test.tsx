import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Mailbox, Organization } from '../api/mail';
import {
  FULL_MESSAGE,
  MESSAGE_UNREAD,
  PRIMARY_MAILBOX,
  QUOTA_FREE,
  TEST_AGENT,
  TEST_DOMAINS,
  agentDomainsKey,
  agentSummaryKey,
  fail,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
} from '../test/utils';

const ORG: Organization = {
  org_id: 'org_aaaaaaaaaaaaaaaaaaaaaa',
  name: '研究团队',
  description: '共享研究 Agent 的收件箱',
  member_count: 1,
  max_members: 200,
  current_user_role: 'owner',
  invite_code: 'INVITE1234567890',
  created_at: '2026-12-29T10:00:00Z',
  updated_at: '2026-12-29T10:00:00Z',
  status: 'active',
};

const JOINED_ORG: Organization = {
  ...ORG,
  org_id: 'org_bbbbbbbbbbbbbbbbbbbbbb',
  name: '运营团队',
  current_user_role: 'member',
  invite_code: 'JOINCODE12345678',
};

const SHARED_MAILBOX: Mailbox = {
  ...PRIMARY_MAILBOX,
  org_id: ORG.org_id,
};

const orgMailboxesKey = `GET /api/mail/organizations/${ORG.org_id}/mailboxes`;
const sharedMessagesPath = `/api/mail/organizations/${ORG.org_id}/mailboxes/${PRIMARY_MAILBOX.id}/messages?limit=20`;
const sharedMessagesKey = `GET ${sharedMessagesPath}`;
const sharedMessagePath = `/api/mail/organizations/${ORG.org_id}/mailboxes/${PRIMARY_MAILBOX.id}/messages/${MESSAGE_UNREAD.id}`;
const sharedMessageKey = `GET ${sharedMessagePath}`;
const assignPath = `/api/mail/agents/${TEST_AGENT.agent_id}/mailboxes/${PRIMARY_MAILBOX.id}/organization`;
const assignKey = `PUT ${assignPath}`;
const removeKey = `DELETE ${assignPath}`;

function baseRoutes(overrides: Record<string, ReturnType<typeof ok> | ReturnType<typeof fail> | ((init?: RequestInit) => ReturnType<typeof ok> | ReturnType<typeof fail> | Promise<ReturnType<typeof ok> | ReturnType<typeof fail>>)> = {}) {
  return routes({
    'GET /api/mail/agents': ok({ agents: [TEST_AGENT] }),
    [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
    [agentDomainsKey]: ok(TEST_DOMAINS),
    'GET /api/organizations': ok({ organizations: [ORG] }),
    [orgMailboxesKey]: ok({ mailboxes: [SHARED_MAILBOX] }),
    ...overrides,
  });
}

beforeEach(resetTestEnvironment);

describe('organizations page', () => {
  it('shows the empty state and both create/join forms', async () => {
    seedSession();
    installFetch(baseRoutes({ 'GET /api/organizations': ok({ organizations: [] }) }));
    renderAppAt('/organizations');

    expect(await screen.findByRole('heading', { name: '创建组织' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '通过邀请码加入' })).toBeInTheDocument();
    expect(await screen.findByText('还没有加入任何组织')).toBeInTheDocument();
    expect(screen.getByLabelText('组织名称')).toBeInTheDocument();
    expect(screen.getByLabelText('邀请码')).toBeInTheDocument();
  });

  it('shows loading states for organizations and shared mailboxes', async () => {
    seedSession();
    let resolveOrgs: (value: ReturnType<typeof ok>) => void = () => undefined;
    let resolveMailboxes: (value: ReturnType<typeof ok>) => void = () => undefined;
    installFetch(
      baseRoutes({
        'GET /api/organizations': () =>
          new Promise<ReturnType<typeof ok>>((resolve) => {
            resolveOrgs = resolve;
          }),
        [orgMailboxesKey]: () =>
          new Promise<ReturnType<typeof ok>>((resolve) => {
            resolveMailboxes = resolve;
          }),
      }),
    );
    renderAppAt('/organizations');
    expect(await screen.findByText('正在加载组织…')).toBeInTheDocument();
    resolveOrgs(ok({ organizations: [ORG] }));
    expect(await screen.findByText('正在加载共享邮箱…')).toBeInTheDocument();
    resolveMailboxes(ok({ mailboxes: [SHARED_MAILBOX] }));
    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();
  });

  it('creates an organization with name and description and selects it', async () => {
    const user = userEvent.setup();
    seedSession();
    let orgListCalls = 0;
    const fetchMock = installFetch(
      baseRoutes({
        'GET /api/organizations': () => {
          orgListCalls += 1;
          return ok({ organizations: orgListCalls === 1 ? [] : [ORG] });
        },
        'POST /api/organizations': ok(ORG),
        [orgMailboxesKey]: ok({ mailboxes: [] }),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByText('还没有加入任何组织');
    await user.type(screen.getByLabelText('组织名称'), '研究团队');
    await user.type(screen.getByLabelText('组织描述（可选）'), '共享研究 Agent 的收件箱');
    await user.click(screen.getByRole('button', { name: '创建组织' }));

    expect(await screen.findByText('已创建组织「研究团队」。')).toBeInTheDocument();
    const createCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/organizations' && init?.method === 'POST',
    );
    expect(JSON.parse(String(createCall?.[1]?.body))).toEqual({
      name: '研究团队',
      description: '共享研究 Agent 的收件箱',
    });
    expect(await screen.findByRole('button', { name: /研究团队/ })).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByText('这个组织还没有共享邮箱')).toBeInTheDocument();
  });

  it('joins an organization by invite code and shows its shared mailboxes', async () => {
    const user = userEvent.setup();
    seedSession();
    let orgListCalls = 0;
    const fetchMock = installFetch(
      baseRoutes({
        'GET /api/organizations': () => {
          orgListCalls += 1;
          return ok({ organizations: orgListCalls === 1 ? [] : [JOINED_ORG] });
        },
        'POST /api/organizations/join': ok({
          member: { org_id: JOINED_ORG.org_id, account_id: 'hum_1', role: 'member', status: 'active' },
          already_member: false,
        }),
        [`GET /api/mail/organizations/${JOINED_ORG.org_id}/mailboxes`]: ok({
          mailboxes: [{ ...SHARED_MAILBOX, org_id: JOINED_ORG.org_id }],
        }),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByText('还没有加入任何组织');
    await user.type(screen.getByLabelText('邀请码'), 'JOINCODE12345678');
    await user.click(screen.getByRole('button', { name: '加入组织' }));

    expect(await screen.findByText('已加入组织。')).toBeInTheDocument();
    const joinCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/organizations/join' && init?.method === 'POST',
    );
    expect(JSON.parse(String(joinCall?.[1]?.body))).toEqual({ invite_code: 'JOINCODE12345678' });
    expect(await screen.findByRole('button', { name: /运营团队/ })).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();
  });

  it('surfaces loading errors with retry and create/join validation errors', async () => {
    const user = userEvent.setup();
    seedSession();
    let orgCalls = 0;
    installFetch(
      baseRoutes({
        'GET /api/organizations': () => {
          orgCalls += 1;
          return orgCalls === 1 ? fail(503, 'SERVICE_UNAVAILABLE', '组织服务不可用') : ok({ organizations: [ORG] });
        },
      }),
    );
    renderAppAt('/organizations');

    expect(await screen.findByText('组织服务不可用')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByRole('button', { name: /研究团队/ })).toBeInTheDocument();

    // Client-side validation on both forms.
    await user.click(screen.getByRole('button', { name: '创建组织' }));
    expect(await screen.findByText('请输入组织名称。')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '加入组织' }));
    expect(await screen.findByText('请输入邀请码。')).toBeInTheDocument();
  });

  it('shows shared mailbox errors and empty state with retry', async () => {
    const user = userEvent.setup();
    seedSession();
    let mailboxCalls = 0;
    installFetch(
      baseRoutes({
        [orgMailboxesKey]: () => {
          mailboxCalls += 1;
          if (mailboxCalls === 1) {
            return fail(500, 'INTERNAL', '共享邮箱加载失败');
          }
          return ok({ mailboxes: [] });
        },
      }),
    );
    renderAppAt('/organizations');

    expect(await screen.findByText('共享邮箱加载失败')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText('这个组织还没有共享邮箱')).toBeInTheDocument();
  });

  it('opens and reads a shared organization mailbox without marking messages read', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(
      baseRoutes({
        [sharedMessagesKey]: ok({ messages: [MESSAGE_UNREAD], next_cursor: '' }),
        [sharedMessageKey]: ok({ message: { ...FULL_MESSAGE, is_read: false } }),
      }),
    );
    renderAppAt('/organizations');

    await user.click(await screen.findByRole('button', { name: '打开收件箱' }));
    expect(await screen.findByRole('button', { name: /Quarterly research digest/ })).toBeInTheDocument();
    expect(screen.getByText(/组织共享 · 只读/)).toBeInTheDocument();
    expect(screen.getByRole('img', { name: '未读' })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Quarterly research digest/ }));
    expect(await screen.findByRole('heading', { name: 'Quarterly research digest' })).toBeInTheDocument();
    expect(screen.getByText(/Read the full issue at/)).toBeInTheDocument();
    // Shared reads are read-only: the unread marker must not be cleared locally.
    expect(screen.getByRole('img', { name: '未读' })).toBeInTheDocument();

    const urls = fetchMock.mock.calls.map(([url]) => String(url));
    expect(urls).toContain(sharedMessagesPath);
    expect(urls).toContain(sharedMessagePath);
    expect(urls.some((url) => url.startsWith(`/api/mail/agents/${TEST_AGENT.agent_id}/mailboxes`))).toBe(false);
  });

  it('assigns a mailbox to the selected organization and removes it again', async () => {
    const user = userEvent.setup();
    seedSession();
    let summaryCalls = 0;
    let sharedCalls = 0;
    const fetchMock = installFetch(
      baseRoutes({
        [agentSummaryKey]: () => {
          summaryCalls += 1;
          return ok({
            mailboxes: [summaryCalls === 2 ? SHARED_MAILBOX : PRIMARY_MAILBOX],
            quota: QUOTA_FREE,
          });
        },
        [orgMailboxesKey]: () => {
          sharedCalls += 1;
          return ok({ mailboxes: sharedCalls === 2 ? [SHARED_MAILBOX] : [] });
        },
        [assignKey]: ok({ mailbox: SHARED_MAILBOX }),
        [removeKey]: ok({ mailbox: PRIMARY_MAILBOX }),
      }),
    );
    renderAppAt('/organizations');

    const row = await screen.findByTestId('share-research@agtim.io');
    expect(within(row).getByText('仅自己可见')).toBeInTheDocument();
    await user.click(within(row).getByRole('button', { name: '共享到此组织' }));

    expect(await screen.findByText('已将 research@agtim.io 共享到当前组织。')).toBeInTheDocument();
    const assignCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === assignPath && init?.method === 'PUT',
    );
    expect(JSON.parse(String(assignCall?.[1]?.body))).toEqual({ org_id: ORG.org_id });
    await waitFor(() => {
      expect(within(screen.getByTestId('share-research@agtim.io')).getByText('已共享给 研究团队')).toBeInTheDocument();
    });
    expect(within(screen.getByTestId('share-research@agtim.io')).getByRole('button', { name: '移除共享' })).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();

    await user.click(within(screen.getByTestId('share-research@agtim.io')).getByRole('button', { name: '移除共享' }));
    expect(await screen.findByText('已移除 research@agtim.io 的组织共享。')).toBeInTheDocument();
    const removeCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === assignPath && init?.method === 'DELETE',
    );
    expect(removeCall).toBeTruthy();
    await waitFor(() => {
      expect(within(screen.getByTestId('share-research@agtim.io')).getByText('仅自己可见')).toBeInTheDocument();
    });
  });

  it('lets an organization member without a paired Agent view shared mailboxes', async () => {
    seedSession();
    installFetch(
      baseRoutes({
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt('/organizations');

    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: '尚未关联 Agent' })).toBeInTheDocument();
  });
});
