import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';
import { AdminConsole } from './AdminConsole';
import type { AdminApi, AdminConversationMessagesResponse, AdminDashboard, AdminUserSearchResponse } from '../api/admin';
import type { MailApi, MailSummaryResponse } from '../api/agents';
import type { MediaApi } from '../api/media';

const ALICE_PUBLIC_ID = 'hum_AAAAAAAAAAAAAAAAAAAAAA';
const BOB_PUBLIC_ID = 'hum_BBBBBBBBBBBBBBBBBBBBBB';
const ALICE_CONVERSATION_ID = `single:${ALICE_PUBLIC_ID}:${BOB_PUBLIC_ID}`;
const GROUP_CONVERSATION_ID = 'group:grp_CCCCCCCCCCCCCCCCCCCCCC';

const dashboardDailyNewHumanUsers = Array.from({ length: 30 }, (_, index) => ({
  date: new Date(Date.UTC(2026, 11, 1) + index * 86_400_000).toISOString().slice(0, 10),
  count: 2,
}));

const dashboard: AdminDashboard = {
  totals: {
    users: 3,
    conversations: 2,
    messages: 4,
  },
  dailyNewHumanUsers: dashboardDailyNewHumanUsers,
  recentConversations: [
    {
      conversationId: ALICE_CONVERSATION_ID,
      maxSeq: 2,
      unreadCount: 0,
      maxSeqTime: 1777464010000,
      lastMessage: {
        serverMsgId: 'msg_AAAAAAAAAAAAAAAAAAAAAA',
        clientMsgId: 'client_2',
        conversationId: ALICE_CONVERSATION_ID,
        seq: 2,
        senderId: BOB_PUBLIC_ID,
        receiverId: ALICE_PUBLIC_ID,
        chatType: 'single',
        contentType: 'text',
        content: 'AI response for inspector',
        messageOrigin: 'ai',
        sendTime: 1777464010000,
        createdAt: 1777464010000,
      },
    },
  ],
};

const conversationMessages: AdminConversationMessagesResponse = {
  conversationId: GROUP_CONVERSATION_ID,
  messages: [
    {
      serverMsgId: 'msg_AAAAAAAAAAAAAAAAAAAAAA',
      clientMsgId: 'client_1',
      conversationId: GROUP_CONVERSATION_ID,
      seq: 1,
      senderId: ALICE_PUBLIC_ID,
      groupId: 'grp_CCCCCCCCCCCCCCCCCCCCCC',
      chatType: 'group',
      contentType: 'text',
      content: 'hello from admin inspector',
      messageOrigin: 'human',
      sendTime: 1777464000000,
      createdAt: 1777464000000,
    },
    {
      serverMsgId: 'msg_BBBBBBBBBBBBBBBBBBBBBB',
      clientMsgId: 'client_2',
      conversationId: GROUP_CONVERSATION_ID,
      seq: 2,
      senderId: BOB_PUBLIC_ID,
      groupId: 'grp_CCCCCCCCCCCCCCCCCCCCCC',
      chatType: 'group',
      contentType: 'text',
      content: 'AI response for inspector',
      messageOrigin: 'ai',
      sendTime: 1777464010000,
      createdAt: 1777464010000,
    },
  ],
  isEnd: true,
  nextSeq: 3,
};

const userSearch: AdminUserSearchResponse = {
  users: [
    {
      userId: ALICE_PUBLIC_ID,
      email: 'alice@test.local',
      displayName: 'Alice',
      name: 'Alice',
      gender: 'female',
      birthDate: '1996-05-02',
      region: 'Shanghai',
      accountType: 'user',
      createdAt: '2026-05-01T00:00:00Z',
      updatedAt: '2026-05-01T00:00:00Z',
    },
  ],
};

const bobSearch: AdminUserSearchResponse = {
  users: [
    {
      userId: BOB_PUBLIC_ID,
      email: 'bob@test.local',
      displayName: 'Bob',
      name: 'Bob Zhang',
      gender: '',
      birthDate: '',
      region: 'Hangzhou',
      accountType: 'user',
      createdAt: '2026-05-02T00:00:00Z',
      updatedAt: '2026-05-03T00:00:00Z',
    },
  ],
};

function createMediaApi(): MediaApi {
  return {
    createUploadIntent: vi.fn(),
    completeUpload: vi.fn(),
    getDownloadURL: vi.fn(async (mediaId: string) => ({
      mediaId,
      downloadUrl: `https://media.test/${mediaId}`,
      expiresAt: Date.now() + 600_000,
    })),
  };
}

function createAdminApi(overrides?: Partial<AdminApi>): AdminApi {
  return {
    getDashboard: vi.fn(async () => dashboard),
    getConversationMessages: vi.fn(async () => conversationMessages),
    searchUsers: vi.fn(async () => userSearch),
    createTestAccount: vi.fn(async () => ({
      user: {
        userId: 'hum_DDDDDDDDDDDDDDDDDDDDDD',
        email: 'test_user1@test.local',
        displayName: '测试账户',
        name: '测试账户',
        gender: '',
        birthDate: '',
        region: '',
        accountType: 'test',
        createdAt: '2026-06-10T00:00:00Z',
        updatedAt: '2026-06-10T00:00:00Z',
      },
      alreadyExisted: false,
    })),
    getUserDetail: vi.fn(async () => ({ user: userSearch.users[0] })),
    getUserFriends: vi.fn(async () => ({
      friends: [
        {
          userId: ALICE_PUBLIC_ID,
          friendId: BOB_PUBLIC_ID,
          status: 'accepted',
          isFriend: true,
          createdAt: '2026-05-01T00:00:00Z',
          updatedAt: '2026-05-01T00:00:00Z',
          friend: {
            userId: BOB_PUBLIC_ID,
            email: 'bob@test.local',
            displayName: 'Bob',
            name: 'Bob',
            gender: '',
            birthDate: '',
            region: '',
            accountType: 'user',
          },
        },
      ],
    })),
    getUserConversations: vi.fn(async () => ({
      conversations: [
        {
          conversationId: ALICE_CONVERSATION_ID,
          maxSeq: 2,
          unreadCount: 0,
          maxSeqTime: 1777464000000,
        },
      ],
    })),
    listFeedback: vi.fn(async () => ({
      items: [
        {
          feedbackId: 'fb_1',
          userId: ALICE_PUBLIC_ID,
          category: 'bug',
          status: 'new',
          title: '消息发送失败',
          content: '点击发送后没有响应',
          contact: 'alice@example.com',
          createdAt: '2026-05-25T01:00:00Z',
          updatedAt: '2026-05-25T01:00:00Z',
        },
      ],
    })),
    getFeedback: vi.fn(async () => ({
      feedback: {
        feedbackId: 'fb_1',
        userId: ALICE_PUBLIC_ID,
        category: 'bug',
        status: 'new',
        title: '消息发送失败',
        content: '点击发送后没有响应',
        contact: 'alice@example.com',
        clientMeta: {
          attachmentCount: 1,
          attachmentUploadStatus: 'uploaded',
          attachments: [
            { mediaId: 'med_feedback_1', filename: 'feedback-screen.png', sizeBytes: 1024, contentType: 'image/png' },
          ],
        },
        createdAt: '2026-05-25T01:00:00Z',
        updatedAt: '2026-05-25T01:00:00Z',
      },
    })),
    updateFeedback: vi.fn(async () => ({
      feedback: {
        feedbackId: 'fb_1',
        userId: ALICE_PUBLIC_ID,
        category: 'bug',
        status: 'triaged',
        title: '消息发送失败',
        content: '点击发送后没有响应',
        adminNote: '已分派',
        createdAt: '2026-05-25T01:00:00Z',
        updatedAt: '2026-05-25T01:05:00Z',
      },
    })),
    listConfigMaps: vi.fn(async () => ({
      items: [
        { name: 'agents-im-config', key_count: 3, created_at: '2026-01-01T00:00:00Z' },
        { name: 'runtime-flags', key_count: 1, created_at: '2026-01-02T00:00:00Z' },
      ],
    })),
    getConfigMap: vi.fn(async (name: string) => ({
      name,
      namespace: 'agents-im',
      created_at: '2026-01-01T00:00:00Z',
      data: [
        { key: 'LOG_LEVEL', value: 'info', masked: false, length: 4 },
        { key: 'JWT_SECRET', value: '••••••••', masked: true, length: 64 },
      ],
    })),
    listSecrets: vi.fn(async () => ({
      items: [
        { name: 'agents-im-secrets', type: 'Opaque', key_count: 2, created_at: '2026-01-03T00:00:00Z' },
      ],
    })),
    getSecret: vi.fn(async (name: string) => ({
      name,
      namespace: 'agents-im',
      type: 'Opaque',
      created_at: '2026-01-03T00:00:00Z',
      keys: [
        { key: 'JWT_SECRET', length: 64, masked: '••••••••' },
        { key: 'DB_PASSWORD', length: 16, masked: '••••••••' },
      ],
    })),
    ...overrides,
  };
}

function createMailApi(overrides?: Partial<MailApi>): MailApi {
  return {
    getSummary: vi.fn(async () => ({
      mailboxes: [
        {
          id: 'mbx_1',
          address: 'admin@agenticim.xyz',
          prefix: 'admin',
          domain: 'agenticim.xyz',
          status: 'active',
          is_primary: true,
          is_free: false,
          created_at: '2026-12-31T00:00:00Z',
        },
      ],
      quota: {
        base_quantity: 2,
        purchased_quantity: 20,
        used_quantity: 1,
        available_quantity: 21,
      },
    })),
    listMessages: vi.fn(async () => ({ messages: [], next_cursor: '' })),
    readMessage: vi.fn(async () => ({
      message: {
        id: 'msg_1',
        from: 'sender@example.test',
        to: ['admin@agenticim.xyz'],
        subject: 'Test message',
        text_body: 'Hello',
        received_at: '2026-12-31T00:00:00Z',
        is_read: true,
      },
    })),
    ...overrides,
  };
}

describe('AdminConsole', () => {
  // 管理台原本文案以英文为主；显式固定 en-US，避免默认 zh-CN 协商改变既有断言。
  beforeEach(() => {
    setLocale('en-US');
  });

  afterEach(() => {
    setLocale('zh-CN');
  });

  it('renders the aligned navigation and dashboard without agent-era entries', async () => {
    render(<AdminConsole adminApi={createAdminApi()} adminEmail="admin@test.local" />);

    expect(screen.getByText('Loading admin dashboard')).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: 'Agents IM Admin' })).toBeInTheDocument();
    expect(screen.getByText('admin@test.local')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Dashboard' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Conversation' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Users' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Agent Mail' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Feedback' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Config' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '集群配置' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Task Reports' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Observability' })).not.toBeInTheDocument();
    expect(screen.queryByText('LLM Traces')).not.toBeInTheDocument();
    expect(screen.queryByText('Failed AI runs')).not.toBeInTheDocument();
    expect(screen.getByText('Total users (human)')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Daily new users' })).toBeInTheDocument();
    expect(
      screen.getByText('Human accounts only (agents excluded), by calendar day in Asia/Shanghai (UTC+8).'),
    ).toBeInTheDocument();
    expect(await screen.findByRole('table', { name: 'Recent conversations' })).toBeInTheDocument();
    expect(screen.getByText(ALICE_CONVERSATION_ID)).toBeInTheDocument();
  });

  it('shows daily new human users and switches the chart range', async () => {
    const user = userEvent.setup();
    render(<AdminConsole adminApi={createAdminApi()} />);

    const chart = await screen.findByRole('list', { name: 'Daily new human users bar chart' });
    expect(within(chart).getAllByRole('img')).toHaveLength(14);
    const todayStat = screen.getByText('New today').closest('div');
    const rangeStat = screen.getByText('Range total').closest('div');
    expect(todayStat).not.toBeNull();
    expect(rangeStat).not.toBeNull();
    expect(within(todayStat as HTMLElement).getByText('2')).toBeInTheDocument();
    expect(within(rangeStat as HTMLElement).getByText('28')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '7 days' }));
    expect(within(chart).getAllByRole('img')).toHaveLength(7);
    expect(within(rangeStat as HTMLElement).getByText('14')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '7 days' })).toHaveAttribute('aria-pressed', 'true');

    await user.click(screen.getByRole('button', { name: '30 days' }));
    expect(within(chart).getAllByRole('img')).toHaveLength(30);
    expect(within(rangeStat as HTMLElement).getByText('60')).toBeInTheDocument();
    expect(
      within(chart).getByRole('img', { name: `${dashboardDailyNewHumanUsers[29].date}: 2 new users` }),
    ).toBeInTheDocument();
  });

  it('formats dashboard totals with Intl thousands separators', async () => {
    const adminApi = createAdminApi({
      getDashboard: vi.fn(async () => ({
        ...dashboard,
        totals: { users: 311, conversations: 340, messages: 335348 },
        recentConversations: [{ ...dashboard.recentConversations[0], maxSeq: 12345 }],
      })),
    });

    render(<AdminConsole adminApi={adminApi} />);

    expect(await screen.findByText('335,348')).toBeInTheDocument();
    expect(screen.getByText(/12,345/)).toBeInTheDocument();
    expect(screen.queryByText('335348')).not.toBeInTheDocument();
  });

  it('updates document.title per admin view with the management brand', async () => {
    const user = userEvent.setup();
    render(<AdminConsole adminApi={createAdminApi()} />);

    await screen.findByRole('heading', { name: 'Agents IM Admin' });
    expect(document.title).toBe('Dashboard · Agents IM Admin');

    await user.click(screen.getByRole('button', { name: 'Config' }));
    expect(document.title).toBe('Config · Agents IM Admin');
  });

  it('loads messages after entering a public conversation id and shows msg_ server ids', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Conversation' }));
    await user.type(screen.getByLabelText('Conversation ID'), GROUP_CONVERSATION_ID);
    await user.click(screen.getByRole('button', { name: 'Load conversation' }));

    const messages = await screen.findByLabelText('Conversation messages');
    expect(within(messages).getByText('hello from admin inspector')).toBeInTheDocument();
    expect(within(messages).getByText('AI response for inspector')).toBeInTheDocument();
    expect(within(messages).getByText('seq 2')).toBeInTheDocument();
    expect(within(messages).getByText('msg_BBBBBBBBBBBBBBBBBBBBBB')).toBeInTheDocument();
    expect(within(messages).getByText(/from hum_BBBBBBBBBBBBBBBBBBBBBB/)).toBeInTheDocument();
    expect(adminApi.getConversationMessages).toHaveBeenCalledWith(GROUP_CONVERSATION_ID);
  });

  it('renders the recent conversation list with public single:hum_ ids', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Conversation' }));

    const browseList = await screen.findByRole('table', { name: 'Conversation browse list' });
    expect(within(browseList).getByText(ALICE_CONVERSATION_ID)).toBeInTheDocument();
    expect(within(browseList).getByText('Max seq 2')).toBeInTheDocument();
    expect(within(browseList).getByText('AI response for inspector')).toBeInTheDocument();
    expect(within(browseList).getByText(/2026/)).toBeInTheDocument();

    await user.click(within(browseList).getByRole('button', { name: `Open conversation ${ALICE_CONVERSATION_ID}` }));

    const messages = await screen.findByLabelText('Conversation messages');
    expect(within(messages).getByText('hello from admin inspector')).toBeInTheDocument();
    expect(adminApi.getConversationMessages).toHaveBeenCalledWith(ALICE_CONVERSATION_ID);
  });

  it('shows public user ids in search results and the drill-down', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));

    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenCalledWith('', ''));
    const browseList = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(browseList).getByText('Alice')).toBeInTheDocument();
    expect(within(browseList).getByText('alice@test.local')).toBeInTheDocument();
    expect(within(browseList).getByText(ALICE_PUBLIC_ID)).toBeInTheDocument();

    await user.click(within(browseList).getByRole('button', { name: 'Open alice@test.local' }));

    expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'User detail' })).toHaveTextContent(ALICE_PUBLIC_ID);
    expect(screen.getByRole('table', { name: 'Accepted friends' })).toHaveTextContent(BOB_PUBLIC_ID);
    expect(screen.getByRole('region', { name: 'User conversations' })).toHaveTextContent(ALICE_CONVERSATION_ID);
    expect(adminApi.getUserDetail).toHaveBeenCalledWith(ALICE_PUBLIC_ID);
    expect(adminApi.getUserFriends).toHaveBeenCalledWith(ALICE_PUBLIC_ID);
    expect(adminApi.getUserConversations).toHaveBeenCalledWith(ALICE_PUBLIC_ID);
  });

  it('searches users by email and by hum_ public id', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      searchUsers: vi.fn(async (query) =>
        query.includes('bob') || query.includes('hum_B') ? bobSearch : userSearch,
      ),
    });

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenCalledWith('', ''));

    await user.type(screen.getByLabelText('Email or user ID'), 'alice@test.local');
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith('alice@test.local', ''));

    await user.clear(screen.getByLabelText('Email or user ID'));
    await user.type(screen.getByLabelText('Email or user ID'), BOB_PUBLIC_ID);
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith(BOB_PUBLIC_ID, ''));

    const searchList = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(searchList).getByText('Bob')).toBeInTheDocument();
    expect(within(searchList).getByText(BOB_PUBLIC_ID)).toBeInTheDocument();
  });

  it('filters users by account type and keeps the filter when searching', async () => {
    const user = userEvent.setup();
    const agentSearch: AdminUserSearchResponse = {
      users: [
        {
          ...userSearch.users[0],
          userId: 'hum_BBBBBBBBBBBBBBBBBBBBBB',
          email: 'agent@test.local',
          displayName: 'Agent One',
          name: 'Agent One',
          accountType: 'agent',
        },
      ],
    };
    const adminApi = createAdminApi({
      searchUsers: vi.fn(async (_query, accountType) =>
        accountType === 'agent' ? agentSearch : userSearch,
      ),
    });

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenCalledWith('', ''));

    const typeSelect = screen.getByLabelText('Type');
    expect(typeSelect).toHaveValue('');
    await user.selectOptions(typeSelect, 'user');
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith('', 'user'));
    let list = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(list).getByText('Alice')).toBeInTheDocument();
    expect(within(list).queryByText('Agent One')).not.toBeInTheDocument();

    await user.selectOptions(typeSelect, 'agent');
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith('', 'agent'));
    list = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(list).getByText('Agent One')).toBeInTheDocument();
    expect(within(list).queryByText('Alice')).not.toBeInTheDocument();

    await user.type(screen.getByLabelText('Email or user ID'), 'alice@test.local');
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith('alice@test.local', 'agent'));
  });

  it('creates a test account by email and shows its details', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await user.type(screen.getByLabelText('Email or name'), 'Test_User1');
    await user.click(screen.getByRole('button', { name: 'Create test account' }));

    expect(screen.getByText('hum_DDDDDDDDDDDDDDDDDDDDDD')).toBeInTheDocument();
    expect(adminApi.createTestAccount).toHaveBeenCalledWith({
      email: 'test_user1@test.local',
      displayName: undefined,
    });
    expect(adminApi.searchUsers).toHaveBeenCalled();
  });

  it('lists feedback attachments and allows admin status updates', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    const mediaApi = createMediaApi();

    render(<AdminConsole adminApi={adminApi} mediaApi={mediaApi} />);

    await user.click(await screen.findByRole('button', { name: 'Feedback' }));
    await waitFor(() => expect(adminApi.listFeedback).toHaveBeenCalledWith({ status: 'new' }));
    const feedbackTable = await screen.findByRole('table', { name: 'Feedback list' });
    expect(within(feedbackTable).getByText('消息发送失败')).toBeInTheDocument();
    expect(within(feedbackTable).getByText('bug')).toBeInTheDocument();
    expect(within(feedbackTable).getByText('New')).toBeInTheDocument();
    expect(within(feedbackTable).getByText(ALICE_PUBLIC_ID)).toBeInTheDocument();

    await user.click(within(feedbackTable).getByRole('button', { name: 'Open feedback fb_1' }));
    expect(await screen.findByRole('heading', { name: '消息发送失败' })).toBeInTheDocument();
    await waitFor(() => expect(mediaApi.getDownloadURL).toHaveBeenCalledWith('med_feedback_1'));
    const attachments = await screen.findByRole('region', { name: '反馈图片' });
    expect(within(attachments).getByRole('link', { name: '打开 feedback-screen.png' })).toHaveAttribute(
      'href',
      'https://media.test/med_feedback_1',
    );
    expect(within(attachments).getByAltText('feedback-screen.png')).toHaveAttribute('src', 'https://media.test/med_feedback_1');
    await user.selectOptions(screen.getByLabelText('反馈状态'), 'triaged');
    await user.type(screen.getByLabelText('管理员备注'), '已分派');
    await user.click(screen.getByRole('button', { name: '保存反馈处理' }));

    await waitFor(() => expect(adminApi.updateFeedback).toHaveBeenCalledWith('fb_1', { status: 'triaged', adminNote: '已分派' }));
    expect(await screen.findByRole('status')).toHaveTextContent('反馈已更新');
  });

  it('shows MCP provenance for agent-submitted feedback', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      listFeedback: vi.fn(async () => ({
        items: [
          {
            feedbackId: 'fb_mcp',
            userId: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
            category: 'bug',
            status: 'new',
            title: 'MCP bug',
            content: 'details',
            createdAt: '2026-05-25T01:00:00Z',
            updatedAt: '2026-05-25T01:00:00Z',
          },
        ],
      })),
      getFeedback: vi.fn(async () => ({
        feedback: {
          feedbackId: 'fb_mcp',
          userId: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
          category: 'bug',
          status: 'new',
          title: 'MCP bug',
          content: 'details',
          clientMeta: {
            source: 'mcp',
            surface: 'mail',
            product: 'mail',
            trace_id: 'trace-123',
          },
          createdAt: '2026-05-25T01:00:00Z',
          updatedAt: '2026-05-25T01:00:00Z',
        },
      })),
    });

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Feedback' }));
    const feedbackTable = await screen.findByRole('table', { name: 'Feedback list' });
    await user.click(within(feedbackTable).getByRole('button', { name: 'Open feedback fb_mcp' }));

    expect(await screen.findByText('MCP · Agent Mail · mail endpoint')).toBeInTheDocument();
    expect(screen.getByText('trace-123')).toBeInTheDocument();
  });

  it('shows a polished empty feedback state without treating empty data as an error', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      listFeedback: vi.fn(async () => ({ items: [] })),
    });

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Feedback' }));

    await waitFor(() => expect(adminApi.listFeedback).toHaveBeenCalledWith({ status: 'new' }));
    expect(screen.getByLabelText('Feedback status')).toHaveClass('admin-select-control');
    const emptyState = await screen.findByRole('region', { name: 'Empty feedback state' });
    expect(within(emptyState).getByText('No feedback yet')).toBeInTheDocument();
    expect(within(emptyState).getByText('没有反馈')).toBeInTheDocument();
    expect(screen.queryByText('Could not load feedback')).not.toBeInTheDocument();
  });

  it('opens feedback directly for the /admin/feedback SPA route', async () => {
    window.history.pushState({}, '', '/admin/feedback');
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);

    expect(await screen.findByRole('heading', { name: 'Feedback' })).toBeInTheDocument();
    await waitFor(() => expect(adminApi.listFeedback).toHaveBeenCalledWith({ status: 'new' }));
    window.history.pushState({}, '', '/');
  });

  it('falls back to the dashboard for removed legacy admin routes', async () => {
    window.history.pushState({}, '', '/admin/task-reports');
    render(<AdminConsole adminApi={createAdminApi()} />);

    expect(await screen.findByRole('heading', { name: 'Dashboard' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Task Reports' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Task Reports' })).not.toBeInTheDocument();
    window.history.pushState({}, '', '/');
  });

  it('does not render user mutation or impersonated send controls', async () => {
    render(<AdminConsole adminApi={createAdminApi()} />);

    await screen.findByRole('heading', { name: 'Agents IM Admin' });
    expect(screen.queryByRole('button', { name: /edit user/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /delete friend/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /send message/i })).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/message composer/i)).not.toBeInTheDocument();
  });

  it('shows empty and error states with the API error message', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      searchUsers: vi.fn(async () => {
        throw new Error('search backend unavailable');
      }),
      getConversationMessages: vi.fn(async () => {
        throw new Error('conversation not found');
      }),
    });

    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await user.type(screen.getByLabelText('Email or user ID'), 'missing');
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    expect(await screen.findByText('Could not search users: search backend unavailable')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Conversation' }));
    await user.type(screen.getByLabelText('Conversation ID'), 'missing-conversation');
    await user.click(screen.getByRole('button', { name: 'Load conversation' }));
    expect(await screen.findByText('Could not load conversation: conversation not found')).toBeInTheDocument();
  });

  it('shows the dashboard API error instead of a blank page', async () => {
    const adminApi = createAdminApi({
      getDashboard: vi.fn(async () => {
        throw new Error('gateway returned 502');
      }),
    });

    render(<AdminConsole adminApi={adminApi} />);

    expect(await screen.findByText('Could not load admin dashboard: gateway returned 502')).toBeInTheDocument();
  });
});

describe('AdminConsole Agent Mail', () => {
  beforeEach(() => {
    setLocale('en-US');
  });

  afterEach(() => {
    setLocale('zh-CN');
    window.history.pushState({}, '', '/');
  });

  it('shows loading, then renders human mailbox fields, quota, and opens mail in the console', async () => {
    const user = userEvent.setup();
    let resolveSummary!: (value: Awaited<ReturnType<MailApi['getSummary']>>) => void;
    const mailApi = createMailApi({
      getSummary: vi.fn(
        () =>
          new Promise<MailSummaryResponse>((resolve) => {
            resolveSummary = resolve;
          }),
      ),
    });

    render(
      <AdminConsole adminApi={createAdminApi()} mailApi={mailApi} adminEmail="admin@test.local" />,
    );
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    expect(screen.getByText('Loading mail')).toBeInTheDocument();

    await act(async () => {
      resolveSummary({
        mailboxes: [
          {
            id: 'mbx_1',
            address: 'admin@agenticim.xyz',
            prefix: 'admin',
            domain: 'agenticim.xyz',
            status: 'active',
            is_primary: true,
            is_free: false,
            created_at: '2026-12-31T00:00:00Z',
          },
        ],
        quota: {
          base_quantity: 2,
          purchased_quantity: 20,
          used_quantity: 1,
          available_quantity: 21,
        },
      });
    });

    const summary = await screen.findByRole('region', { name: 'Account mailbox summary' });
    expect(within(summary).getByRole('heading', { name: 'admin@test.local' })).toBeInTheDocument();
    const table = await screen.findByRole('table', { name: 'Mailboxes' });
    expect(within(table).getByText('admin@agenticim.xyz')).toBeInTheDocument();
    expect(within(table).getByText('agenticim.xyz')).toBeInTheDocument();
    expect(within(table).getByText('active')).toBeInTheDocument();
    expect(within(table).getByText('Yes')).toBeInTheDocument();
    expect(within(table).getByText('No')).toBeInTheDocument();
    expect(within(table).getByText('2026-12-31T00:00:00Z')).toBeInTheDocument();
    expect(mailApi.getSummary).toHaveBeenCalledTimes(1);
    expect(mailApi.getSummary).toHaveBeenCalledWith();

    const quota = screen.getByRole('region', { name: 'Mailbox quota' });
    expect(within(quota).getByText('Base')).toBeInTheDocument();
    expect(within(quota).getByText('2')).toBeInTheDocument();
    expect(within(quota).getByText('20')).toBeInTheDocument();
    expect(within(quota).getByText('1')).toBeInTheDocument();
    expect(within(quota).getByText('21')).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(within(table).getByRole('button', { name: 'Open mailbox admin@agenticim.xyz' })).toBeInTheDocument();
  });

  it('shows the human account summary with empty mailbox and quota states', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({
      getSummary: vi.fn(async () => ({ mailboxes: [], quota: null })),
    });

    render(
      <AdminConsole adminApi={createAdminApi()} mailApi={mailApi} adminEmail="admin@test.local" />,
    );
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));

    const summary = await screen.findByRole('region', { name: 'Account mailbox summary' });
    expect(within(summary).getByRole('heading', { name: 'admin@test.local' })).toBeInTheDocument();
    expect(within(summary).getByText('No mailboxes yet')).toBeInTheDocument();
    expect(screen.getByText('No quota data')).toBeInTheDocument();
    expect(mailApi.getSummary).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/Could not load mail/)).not.toBeInTheDocument();
    expect(screen.queryByText(/paired Agent/)).not.toBeInTheDocument();
  });

  it('shows the mail API error without breaking other admin tabs', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({
      getSummary: vi.fn(async (): Promise<MailSummaryResponse> => {
        throw new Error('mail BFF unavailable');
      }),
    });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));

    expect(await screen.findByText('Could not load mail: mail BFF unavailable')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Dashboard' }));
    expect(await screen.findByText('Total users (human)')).toBeInTheDocument();
  });

  it('opens the Agent Mail view directly for the /admin/mail SPA route', async () => {
    window.history.pushState({}, '', '/admin/mail');
    const mailApi = createMailApi();

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);

    expect(await screen.findByRole('heading', { name: 'Agent Mail' })).toBeInTheDocument();
    expect(await screen.findByRole('table', { name: 'Mailboxes' })).toBeInTheDocument();
  });

  it('opens a mailbox, lists messages, and reads a message inside the console', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({
      listMessages: vi.fn(async () => ({
        messages: [
          {
            id: 'msg_1',
            from: 'sender@example.test',
            from_name: 'Sender',
            to: ['admin@agenticim.xyz'],
            subject: 'Quarterly digest',
            snippet: 'Read the digest',
            received_at: '2026-12-30T09:00:00Z',
            is_read: false,
            has_attachments: true,
          },
        ],
        next_cursor: '',
      })),
      readMessage: vi.fn(async () => ({
        message: {
          id: 'msg_1',
          from: 'sender@example.test',
          from_name: 'Sender',
          to: ['admin@agenticim.xyz'],
          cc: ['copy@example.test'],
          subject: 'Quarterly digest',
          text_body: 'Full message body',
          received_at: '2026-12-30T09:00:00Z',
          is_read: true,
          attachments: [{ filename: 'report.pdf', content_type: 'application/pdf', size: 2048 }],
        },
      })),
    });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    const table = await screen.findByRole('table', { name: 'Mailboxes' });
    expect(screen.queryByRole('link')).not.toBeInTheDocument();

    await user.click(within(table).getByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    expect(mailApi.listMessages).toHaveBeenCalledWith('mbx_1', { limit: 20 });

    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });
    const messageButton = await within(inbox).findByRole('button', { name: /Quarterly digest/ });
    expect(within(messageButton).getByRole('img', { name: 'Unread' })).toBeInTheDocument();
    expect(within(inbox).getByText('Read the digest')).toBeInTheDocument();

    await user.click(messageButton);
    expect(mailApi.readMessage).toHaveBeenCalledWith('mbx_1', 'msg_1');
    expect(await within(inbox).findByText('Full message body')).toBeInTheDocument();
    expect(within(inbox).getByText('Sender <sender@example.test>')).toBeInTheDocument();
    expect(within(inbox).getByText('copy@example.test')).toBeInTheDocument();
    expect(within(inbox).getByText('report.pdf · application/pdf · 2 KB')).toBeInTheDocument();
    expect(within(messageButton).queryByRole('img', { name: 'Unread' })).not.toBeInTheDocument();

    await user.click(within(inbox).getByRole('button', { name: 'Close inbox' }));
    expect(screen.queryByRole('region', { name: 'Inbox for admin@agenticim.xyz' })).not.toBeInTheDocument();
  });

  it('renders HTML message bodies only through a sandboxed iframe', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({
      listMessages: vi.fn(async () => ({
        messages: [
          {
            id: 'msg_html',
            from: 'sender@example.test',
            subject: 'HTML message',
            snippet: 'html',
            received_at: '2026-12-30T09:00:00Z',
            is_read: true,
          },
        ],
        next_cursor: '',
      })),
      readMessage: vi.fn(async () => ({
        message: {
          id: 'msg_html',
          from: 'sender@example.test',
          subject: 'HTML message',
          received_at: '2026-12-30T09:00:00Z',
          is_read: true,
          html_body: '<p>Hello HTML</p><script>window.__pwned = true;</script><img src="https://example.test/a.png" onerror="alert(1)">',
        },
      })),
    });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    await user.click(await screen.findByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });
    await user.click(await within(inbox).findByRole('button', { name: /HTML message/ }));

    const iframe = await within(inbox).findByTitle('Message body: HTML message');
    expect(iframe.tagName).toBe('IFRAME');
    expect(iframe).toHaveAttribute('sandbox', '');
    const srcDoc = iframe.getAttribute('srcdoc') ?? '';
    expect(srcDoc).toContain('<p>Hello HTML</p>');
    expect(srcDoc).not.toMatch(/<script/i);
    expect(srcDoc).not.toMatch(/onerror/i);
  });

  it('shows an empty inbox when the mailbox has no messages', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({ listMessages: vi.fn(async () => ({ messages: [], next_cursor: '' })) });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    await user.click(await screen.findByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });

    expect(await within(inbox).findByText('Inbox is empty')).toBeInTheDocument();
    expect(within(inbox).getByText('Select a message to read')).toBeInTheDocument();
  });

  it('surfaces mailbox list and message read failures', async () => {
    const user = userEvent.setup();
    const mailApi = createMailApi({
      listMessages: vi.fn(async () => {
        throw new Error('mailbox unavailable');
      }),
    });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    await user.click(await screen.findByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });
    expect(await within(inbox).findByText('Could not load messages: mailbox unavailable')).toBeInTheDocument();
    expect(within(inbox).getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(mailApi.listMessages).toHaveBeenCalledTimes(1);
  });

  it('surfaces a message read failure and retries the selected message', async () => {
    const user = userEvent.setup();
    const readMessage = vi
      .fn()
      .mockRejectedValueOnce(new Error('message unavailable'))
      .mockResolvedValueOnce({
        message: {
          id: 'msg_retry',
          from: 'sender@example.test',
          subject: 'Retry me',
          text_body: 'Recovered body',
          received_at: '2026-12-30T09:00:00Z',
          is_read: true,
        },
      });
    const mailApi = createMailApi({
      listMessages: vi.fn(async () => ({
        messages: [
          {
            id: 'msg_retry',
            from: 'sender@example.test',
            subject: 'Retry me',
            snippet: 'retry',
            received_at: '2026-12-30T09:00:00Z',
            is_read: false,
          },
        ],
        next_cursor: '',
      })),
      readMessage,
    });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    await user.click(await screen.findByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });
    await user.click(await within(inbox).findByRole('button', { name: /Retry me/ }));
    expect(await within(inbox).findByText('Could not load this message: message unavailable')).toBeInTheDocument();

    await user.click(within(inbox).getByRole('button', { name: 'Retry' }));
    expect(await within(inbox).findByText('Recovered body')).toBeInTheDocument();
    expect(readMessage).toHaveBeenCalledTimes(2);
    expect(readMessage).toHaveBeenLastCalledWith('mbx_1', 'msg_retry');
  });

  it('loads the next page of messages with the returned cursor', async () => {
    const user = userEvent.setup();
    const listMessages = vi
      .fn()
      .mockResolvedValueOnce({
        messages: [
          {
            id: 'msg_1',
            from: 'a@example.test',
            subject: 'First message',
            snippet: 'one',
            received_at: '2026-12-30T09:00:00Z',
            is_read: true,
          },
        ],
        next_cursor: 'cursor_1',
      })
      .mockResolvedValueOnce({
        messages: [
          {
            id: 'msg_2',
            from: 'b@example.test',
            subject: 'Second message',
            snippet: 'two',
            received_at: '2026-12-29T09:00:00Z',
            is_read: true,
          },
        ],
        next_cursor: '',
      });
    const mailApi = createMailApi({ listMessages });

    render(<AdminConsole adminApi={createAdminApi()} mailApi={mailApi} />);
    await user.click(await screen.findByRole('button', { name: 'Agent Mail' }));
    await user.click(await screen.findByRole('button', { name: 'Open mailbox admin@agenticim.xyz' }));
    const inbox = await screen.findByRole('region', { name: 'Inbox for admin@agenticim.xyz' });
    await user.click(await within(inbox).findByRole('button', { name: 'Load more' }));

    expect(await within(inbox).findByText('Second message')).toBeInTheDocument();
    expect(within(inbox).getByText('First message')).toBeInTheDocument();
    expect(listMessages).toHaveBeenLastCalledWith('mbx_1', { limit: 20, cursor: 'cursor_1' });
    expect(within(inbox).queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });
});

describe('AdminConsole config viewer', () => {
  it('lists ConfigMaps and opens a copyable value detail', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: '配置' }));

    const list = await screen.findByRole('table', { name: 'ConfigMap list' });
    expect(within(list).getByText('agents-im-config')).toBeInTheDocument();
    expect(within(list).getByText('3')).toBeInTheDocument();

    await user.click(within(list).getByRole('button', { name: 'Open ConfigMap agents-im-config' }));

    const detail = await screen.findByRole('region', { name: 'ConfigMap detail' });
    expect(within(detail).getByText('LOG_LEVEL')).toBeInTheDocument();
    expect(within(detail).getByText('info')).toBeInTheDocument();
    expect(within(detail).getByText('JWT_SECRET')).toBeInTheDocument();
    expect(within(detail).getByText('••••••••')).toBeInTheDocument();
    expect(within(detail).getByText('敏感 key，已掩码')).toBeInTheDocument();

    await user.click(within(detail).getByRole('button', { name: '复制 LOG_LEVEL' }));
    expect(writeText).toHaveBeenCalledWith('info');
    expect(await screen.findByRole('status')).toHaveTextContent('LOG_LEVEL 已复制');
  });

  it('shows Secret keys, lengths and masks but never a value', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: '配置' }));
    await user.click(await screen.findByRole('tab', { name: 'Secrets' }));

    const list = await screen.findByRole('table', { name: 'Secret list' });
    expect(within(list).getByText('agents-im-secrets')).toBeInTheDocument();
    expect(within(list).getByText('Opaque')).toBeInTheDocument();

    await user.click(within(list).getByRole('button', { name: 'Open Secret agents-im-secrets' }));

    const detail = await screen.findByRole('region', { name: 'Secret detail' });
    expect(within(detail).getByText('Secret 值不可查看。这里只显示 key、字节长度和固定掩码，接口不会返回 Secret 值。')).toBeInTheDocument();
    const keys = within(detail).getByRole('table', { name: 'Secret keys' });
    expect(within(keys).getByText('JWT_SECRET')).toBeInTheDocument();
    expect(within(keys).getByText('64')).toBeInTheDocument();
    expect(within(keys).getAllByText('••••••••')).toHaveLength(2);
    expect(within(detail).queryByRole('button', { name: /复制/ })).not.toBeInTheDocument();
  });

  it('scrolls to the selected Secret detail and highlights the clicked row', async () => {
    const user = userEvent.setup();
    const scrollIntoView = vi.fn();
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      value: scrollIntoView,
    });
    const adminApi = createAdminApi();

    try {
      render(<AdminConsole adminApi={adminApi} />);
      await user.click(await screen.findByRole('button', { name: '配置' }));
      await user.click(await screen.findByRole('tab', { name: 'Secrets' }));

      const list = await screen.findByRole('table', { name: 'Secret list' });
      const row = within(list).getByRole('button', { name: 'Open Secret agents-im-secrets' });
      await user.click(row);

      await screen.findByRole('region', { name: 'Secret detail' });
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalled());
      expect(row).toHaveAttribute('aria-current', 'true');
      expect(row).toHaveClass('admin-row-selected');
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, 'scrollIntoView');
    }
  });

  it('shows empty states for both configuration tabs', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      listConfigMaps: vi.fn(async () => ({ items: [] })),
      listSecrets: vi.fn(async () => ({ items: [] })),
    });

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: '配置' }));

    const emptyConfigMaps = await screen.findByRole('region', { name: 'Empty ConfigMap list' });
    expect(within(emptyConfigMaps).getByText('No ConfigMaps found')).toBeInTheDocument();
    expect(within(emptyConfigMaps).getByText('agents-im 命名空间没有 ConfigMap')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'Secrets' }));
    const emptySecrets = await screen.findByRole('region', { name: 'Empty Secret list' });
    expect(within(emptySecrets).getByText('No Secrets found')).toBeInTheDocument();
  });

  it('shows the configuration API error', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi({
      listSecrets: vi.fn(async () => {
        throw new Error('kubernetes API unavailable');
      }),
    });

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: '配置' }));

    expect(await screen.findByText('Could not load configuration: kubernetes API unavailable')).toBeInTheDocument();
  });

  it('opens the configuration view directly for the /admin/config SPA route', async () => {
    window.history.pushState({}, '', '/admin/config');
    render(<AdminConsole adminApi={createAdminApi()} />);

    expect(await screen.findByRole('heading', { name: '配置' })).toBeInTheDocument();
    expect(await screen.findByRole('table', { name: 'ConfigMap list' })).toBeInTheDocument();
    window.history.pushState({}, '', '/');
  });

  it('shows the activation funnel and channel breakdown on the dashboard', async () => {
    setLocale('en-US');
    const adminApi = createAdminApi({
      getDashboard: vi.fn(async () => ({
        ...dashboard,
        activationFunnel: {
          windowDays: 30,
          since: '2026-12-03T00:00:00Z',
          stages: [
            { key: 'signup', count: 10 },
            { key: 'owns_agent', count: 6 },
            { key: 'first_message', count: 5 },
            { key: 'mailbox_claimed', count: 4 },
            { key: 'first_inbound_email', count: 3 },
            { key: 'activated', count: 5 },
          ],
          channels: [
            {
              signupOrigin: 'agtim.io',
              utmSource: 'hackernews',
              utmMedium: 'launch',
              utmCampaign: 'first-users-2027-01',
              signups: 10,
              ownsAgent: 6,
              firstMessage: 5,
              mailboxClaimed: 4,
              firstInboundEmail: 3,
              activated: 5,
            },
          ],
        },
      })),
    });
    render(<AdminConsole adminApi={adminApi} />);

    expect(await screen.findByRole('heading', { name: 'Activation funnel' })).toBeInTheDocument();
    const stages = screen.getByRole('list', { name: 'Activation stages' });
    const signups = within(stages).getByText('Signups').closest('article');
    expect(signups).not.toBeNull();
    expect(within(signups as HTMLElement).getByText('10')).toBeInTheDocument();
    expect(within(signups as HTMLElement).getByText('100% of signups')).toBeInTheDocument();
    const table = screen.getByRole('table', { name: 'Activation by channel' });
    expect(within(table).getByText('agtim.io · hackernews · launch · first-users-2027-01')).toBeInTheDocument();
    setLocale('zh-CN');
  });

  it('shows signup origin and first-touch UTMs in user list and detail', async () => {
    setLocale('en-US');
    const user = userEvent.setup();
    const attributedAlice = {
      ...userSearch.users[0],
      signupOrigin: 'mail.agtim.io',
      utmSource: 'reddit',
      utmMedium: 'community',
      utmCampaign: 'first-users-2027-01',
      referrer: 'https://www.reddit.com/r/selfhosted/comments/abc',
    };
    const adminApi = createAdminApi({
      searchUsers: vi.fn(async () => ({ users: [attributedAlice] })),
      getUserDetail: vi.fn(async () => ({ user: attributedAlice })),
    });
    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    const browseList = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(browseList).getByText('mail.agtim.io · reddit · first-users-2027-01')).toBeInTheDocument();

    await user.click(within(browseList).getByRole('button', { name: 'Open alice@test.local' }));
    const detail = await screen.findByRole('region', { name: 'User detail' });
    expect(within(detail).getByText('mail.agtim.io')).toBeInTheDocument();
    expect(within(detail).getByText('reddit')).toBeInTheDocument();
    expect(within(detail).getByText('first-users-2027-01')).toBeInTheDocument();
    expect(within(detail).getByText('https://www.reddit.com/r/selfhosted/comments/abc')).toBeInTheDocument();
    setLocale('zh-CN');
  });
});
