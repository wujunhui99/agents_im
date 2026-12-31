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

const orgMailboxesKey = `GET /c/mailbox/organizations/${ORG.org_id}/mailboxes`;
const sharedMessagesPath = `/c/mailbox/organizations/${ORG.org_id}/mailboxes/${PRIMARY_MAILBOX.id}/messages?limit=20`;
const sharedMessagesKey = `GET ${sharedMessagesPath}`;
const sharedMessagePath = `/c/mailbox/organizations/${ORG.org_id}/mailboxes/${PRIMARY_MAILBOX.id}/messages/${MESSAGE_UNREAD.id}`;
const sharedMessageKey = `GET ${sharedMessagePath}`;
const assignPath = `/c/mailbox/agents/${TEST_AGENT.agent_id}/mailboxes/${PRIMARY_MAILBOX.id}/organization`;
const assignKey = `PUT ${assignPath}`;
const removeKey = `DELETE ${assignPath}`;

function baseRoutes(overrides: Record<string, ReturnType<typeof ok> | ReturnType<typeof fail> | ((init?: RequestInit) => ReturnType<typeof ok> | ReturnType<typeof fail> | Promise<ReturnType<typeof ok> | ReturnType<typeof fail>>)> = {}) {
  return routes({
    'GET /c/mailbox/agents': ok({ agents: [TEST_AGENT] }),
    [agentSummaryKey]: ok({ mailboxes: [PRIMARY_MAILBOX], quota: QUOTA_FREE }),
    [agentDomainsKey]: ok(TEST_DOMAINS),
    'GET /c/social/organizations': ok({ organizations: [ORG] }),
    [orgMailboxesKey]: ok({ mailboxes: [SHARED_MAILBOX] }),
    ...overrides,
  });
}

beforeEach(resetTestEnvironment);

describe('organizations page', () => {
  it('opens the plus menu with exactly two organization actions', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(baseRoutes({ 'GET /c/social/organizations': ok({ organizations: [] }) }));
    renderAppAt('/organizations');

    expect(await screen.findByText('还没有加入任何组织')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('组织名称')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('邀请码')).not.toBeInTheDocument();

    const trigger = screen.getByRole('button', { name: '创建或加入组织' });
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');

    await user.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    const menu = screen.getByRole('menu', { name: '组织操作' });
    const items = within(menu).getAllByRole('menuitem');
    expect(items).toHaveLength(2);
    expect(items.map((item) => item.textContent?.trim())).toEqual(['创建组织', '加入组织']);

    await user.click(trigger);
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('opens and closes create and join dialogs from the menu', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(baseRoutes());
    renderAppAt('/organizations');

    await screen.findByRole('button', { name: /研究团队/ });
    const trigger = screen.getByRole('button', { name: '创建或加入组织' });

    await user.click(trigger);
    await user.click(screen.getByRole('menuitem', { name: '创建组织' }));
    const createDialog = screen.getByRole('dialog', { name: '创建组织' });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(within(createDialog).getByLabelText('组织名称')).toBeInTheDocument();
    expect(within(createDialog).getByLabelText('组织描述（可选）')).toBeInTheDocument();
    expect(within(createDialog).getByRole('button', { name: '取消' })).toBeInTheDocument();
    await user.click(within(createDialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await user.click(trigger);
    await user.click(screen.getByRole('menuitem', { name: '加入组织' }));
    const joinDialog = screen.getByRole('dialog', { name: '通过邀请码加入' });
    expect(within(joinDialog).getByLabelText('邀请码')).toHaveAttribute('placeholder', '8 位邀请码');
    expect(within(joinDialog).getByText(/向组织成员索取 8 位邀请码/)).toBeInTheDocument();
    expect(within(joinDialog).getByText(/旧版 16 位邀请码仍可使用/)).toBeInTheDocument();
    expect(within(joinDialog).getByRole('button', { name: '取消' })).toBeInTheDocument();
    await user.click(within(joinDialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('closes create and join dialogs on Escape, backdrop, cancel, and close button', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(baseRoutes());
    renderAppAt('/organizations');

    await screen.findByRole('button', { name: /研究团队/ });
    const trigger = screen.getByRole('button', { name: '创建或加入组织' });
    const openDialog = async (name: '创建组织' | '加入组织') => {
      await user.click(trigger);
      await user.click(screen.getByRole('menuitem', { name }));
      return screen.getByRole('dialog');
    };

    await openDialog('创建组织');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await openDialog('创建组织');
    await user.click(screen.getByTestId('org-dialog-backdrop'));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await openDialog('加入组织');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await openDialog('加入组织');
    await user.click(screen.getByTestId('org-dialog-backdrop'));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    const dialog = await openDialog('创建组织');
    await user.click(within(dialog).getByRole('button', { name: '关闭对话框' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await user.click(trigger);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
  });

  it('shows loading states for organizations and shared mailboxes', async () => {
    seedSession();
    let resolveOrgs: (value: ReturnType<typeof ok>) => void = () => undefined;
    let resolveMailboxes: (value: ReturnType<typeof ok>) => void = () => undefined;
    installFetch(
      baseRoutes({
        'GET /c/social/organizations': () =>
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
        'GET /c/social/organizations': () => {
          orgListCalls += 1;
          return ok({ organizations: orgListCalls === 1 ? [] : [ORG] });
        },
        'POST /c/social/organizations': ok(ORG),
        [orgMailboxesKey]: ok({ mailboxes: [] }),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByText('还没有加入任何组织');
    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '创建组织' }));
    const dialog = screen.getByRole('dialog', { name: '创建组织' });
    await user.type(within(dialog).getByLabelText('组织名称'), '研究团队');
    await user.type(within(dialog).getByLabelText('组织描述（可选）'), '共享研究 Agent 的收件箱');
    await user.click(within(dialog).getByRole('button', { name: '创建组织' }));

    expect(await screen.findByText('已创建组织「研究团队」。')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    const createCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/c/social/organizations' && init?.method === 'POST',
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
        'GET /c/social/organizations': () => {
          orgListCalls += 1;
          return ok({ organizations: orgListCalls === 1 ? [] : [JOINED_ORG] });
        },
        'POST /c/social/organizations/join': ok({
          member: { org_id: JOINED_ORG.org_id, account_id: 'hum_1', role: 'member', status: 'active' },
          already_member: false,
        }),
        [`GET /c/mailbox/organizations/${JOINED_ORG.org_id}/mailboxes`]: ok({
          mailboxes: [{ ...SHARED_MAILBOX, org_id: JOINED_ORG.org_id }],
        }),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByText('还没有加入任何组织');
    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '加入组织' }));
    const dialog = screen.getByRole('dialog', { name: '通过邀请码加入' });
    await user.type(within(dialog).getByLabelText('邀请码'), 'JOINCODE12345678');
    await user.click(within(dialog).getByRole('button', { name: '加入组织' }));

    expect(await screen.findByText('已加入组织。')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    const joinCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/c/social/organizations/join' && init?.method === 'POST',
    );
    expect(JSON.parse(String(joinCall?.[1]?.body))).toEqual({ invite_code: 'JOINCODE12345678' });
    expect(await screen.findByRole('button', { name: /运营团队/ })).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();
  });

  it('trims outer whitespace but preserves special characters in invite codes', async () => {
    const user = userEvent.setup();
    seedSession();
    let orgListCalls = 0;
    const fetchMock = installFetch(
      baseRoutes({
        'GET /c/social/organizations': () => {
          orgListCalls += 1;
          return ok({ organizations: orgListCalls === 1 ? [] : [JOINED_ORG] });
        },
        'POST /c/social/organizations/join': ok({
          member: { org_id: JOINED_ORG.org_id, account_id: 'hum_1', role: 'member', status: 'active' },
          already_member: false,
        }),
        [`GET /c/mailbox/organizations/${JOINED_ORG.org_id}/mailboxes`]: ok({ mailboxes: [] }),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByText('还没有加入任何组织');
    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '加入组织' }));
    const dialog = screen.getByRole('dialog', { name: '通过邀请码加入' });
    const input = within(dialog).getByLabelText('邀请码');
    await user.type(input, '  A1b2!@#?  ');
    expect(input).toHaveValue('  A1b2!@#?  ');
    await user.click(within(dialog).getByRole('button', { name: '加入组织' }));

    expect(await screen.findByText('已加入组织。')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    const joinCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/c/social/organizations/join' && init?.method === 'POST',
    );
    expect(JSON.parse(String(joinCall?.[1]?.body))).toEqual({ invite_code: 'A1b2!@#?' });
  });

  it('keeps create and join dialogs open and shows API errors', async () => {
    const user = userEvent.setup();
    seedSession();
    installFetch(
      baseRoutes({
        'POST /c/social/organizations': fail(500, 'INTERNAL', '创建失败'),
        'POST /c/social/organizations/join': fail(404, 'NOT_FOUND', '邀请码不存在'),
      }),
    );
    renderAppAt('/organizations');

    await screen.findByRole('button', { name: /研究团队/ });
    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '创建组织' }));
    let dialog = screen.getByRole('dialog', { name: '创建组织' });
    await user.type(within(dialog).getByLabelText('组织名称'), '研究团队');
    await user.click(within(dialog).getByRole('button', { name: '创建组织' }));
    expect(await within(dialog).findByText('创建失败')).toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: '创建组织' })).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '加入组织' }));
    dialog = screen.getByRole('dialog', { name: '通过邀请码加入' });
    await user.type(within(dialog).getByLabelText('邀请码'), 'A1b2!@#?');
    await user.click(within(dialog).getByRole('button', { name: '加入组织' }));
    expect(await within(dialog).findByText('邀请码不存在')).toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: '通过邀请码加入' })).toBeInTheDocument();
  });

  it('surfaces loading errors with retry and create/join validation errors', async () => {
    const user = userEvent.setup();
    seedSession();
    let orgCalls = 0;
    installFetch(
      baseRoutes({
        'GET /c/social/organizations': () => {
          orgCalls += 1;
          return orgCalls === 1 ? fail(503, 'SERVICE_UNAVAILABLE', '组织服务不可用') : ok({ organizations: [ORG] });
        },
      }),
    );
    renderAppAt('/organizations');

    expect(await screen.findByText('组织服务不可用')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByRole('button', { name: /研究团队/ })).toBeInTheDocument();

    // Client-side validation on both dialogs.
    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '创建组织' }));
    const createDialog = screen.getByRole('dialog', { name: '创建组织' });
    await user.click(within(createDialog).getByRole('button', { name: '创建组织' }));
    expect(await screen.findByText('请输入组织名称。')).toBeInTheDocument();
    await user.click(within(createDialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '创建或加入组织' }));
    await user.click(screen.getByRole('menuitem', { name: '加入组织' }));
    const joinDialog = screen.getByRole('dialog', { name: '通过邀请码加入' });
    await user.click(within(joinDialog).getByRole('button', { name: '加入组织' }));
    expect(await screen.findByText('请输入邀请码。')).toBeInTheDocument();
    expect(within(joinDialog).getByRole('alert')).toHaveTextContent('请输入邀请码。');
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
    expect(urls.some((url) => url.startsWith(`/c/mailbox/agents/${TEST_AGENT.agent_id}/mailboxes`))).toBe(false);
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
        'GET /c/mailbox/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt('/organizations');

    expect(await screen.findByRole('button', { name: '打开收件箱' })).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: '尚未关联 Agent' })).toBeInTheDocument();
  });
});
