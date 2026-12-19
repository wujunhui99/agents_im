import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';
import { AdminConsole } from './AdminConsole';
import type {
  AdminApi,
  AdminConversationMessagesResponse,
  AdminDashboard,
  AdminLLMProviderListResponse,
  AdminTokenStatsResponse,
  AdminUserSearchResponse,
} from '../api/admin';
import type { MediaApi } from '../api/media';

const ALICE_PUBLIC_ID = 'hum_AAAAAAAAAAAAAAAAAAAAAA';
const BOB_PUBLIC_ID = 'hum_BBBBBBBBBBBBBBBBBBBBBB';
const ALICE_CONVERSATION_ID = `single:${ALICE_PUBLIC_ID}:${BOB_PUBLIC_ID}`;
const GROUP_CONVERSATION_ID = 'group:grp_CCCCCCCCCCCCCCCCCCCCCC';

const dashboard: AdminDashboard = {
  totals: {
    users: 3,
    conversations: 2,
    messages: 4,
  },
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

const llmProviders: AdminLLMProviderListResponse = {
  items: [
    {
      id: 'deepseek',
      displayName: 'DeepSeek',
      baseUrl: 'https://api.deepseek.com',
      model: 'deepseek-chat',
      enabled: true,
      isDefault: true,
      secretName: 'llm-deepseek-api-key',
      keyMasked: '****abcd',
      updatedAt: '2026-12-09T00:00:00Z',
    },
  ],
  activeId: 'deepseek',
  runtimeDeployment: 'agent-runtime-uat',
  runtimeConfigMap: 'agent-runtime-uat',
};

const tokenStats: AdminTokenStatsResponse = {
  from: '2026-12-09T00:00:00Z',
  to: '2026-12-10T00:00:00Z',
  groupBy: 'provider',
  totals: {
    groupKey: '',
    calls: 3,
    succeeded: 2,
    failed: 1,
    pending: 0,
    promptTokens: 1200,
    completionTokens: 400,
    cachedTokens: 300,
    totalTokens: 1600,
    credits: '2.5000',
  },
  items: [
    {
      groupKey: 'deepseek',
      calls: 3,
      succeeded: 2,
      failed: 1,
      pending: 0,
      promptTokens: 1200,
      completionTokens: 400,
      cachedTokens: 300,
      totalTokens: 1600,
      credits: '2.5000',
    },
  ],
};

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
      password: 'GeneratedPw99',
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
    listLLMProviders: vi.fn(async () => llmProviders),
    listLLMModels: vi.fn(async () => ({
      models: ['deepseek-chat', 'deepseek-reasoner'],
      defaultModel: 'deepseek-chat',
      baseUrl: 'https://api.deepseek.com',
    })),
    createLLMProvider: vi.fn(async (request) => ({
      provider: {
        id: request.id,
        displayName: request.displayName || request.id,
        baseUrl: request.baseUrl,
        model: request.model,
        enabled: request.enabled,
        isDefault: request.isDefault,
        secretName: `llm-${request.id}-api-key`,
        keyMasked: request.apiKey ? '****abcd' : '',
      },
      applied: true,
      applyMessage: '已应用：agent-runtime-uat 正在滚动重启',
    })),
    updateLLMProvider: vi.fn(async (id, request) => ({
      provider: {
        id,
        displayName: request.displayName || id,
        baseUrl: request.baseUrl,
        model: request.model,
        enabled: request.enabled,
        isDefault: request.isDefault,
        secretName: `llm-${id}-api-key`,
        keyMasked: '****abcd',
      },
      applied: true,
      applyMessage: '已应用：agent-runtime-uat 正在滚动重启',
    })),
    getLLMTokenStats: vi.fn(async () => tokenStats),
    getPaymentRouter: vi.fn(async () => ({
      provider: 'creem' as const,
      strategy: 'single',
      configMap: 'agents-im-payment-router-uat',
      configured: true,
      availableProviders: ['creem', 'waffo'] as Array<'creem' | 'waffo' | 'alipay'>,
    })),
    updatePaymentRouter: vi.fn(async (request) => ({
      provider: request.provider,
      strategy: 'single',
      configMap: 'agents-im-payment-router-uat',
      configured: true,
      availableProviders: ['creem', 'waffo'] as Array<'creem' | 'waffo' | 'alipay'>,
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
    expect(screen.getByRole('button', { name: 'Feedback' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Config' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '集群配置' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Task Reports' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Observability' })).not.toBeInTheDocument();
    expect(screen.queryByText('LLM Traces')).not.toBeInTheDocument();
    expect(screen.queryByText('Failed AI runs')).not.toBeInTheDocument();
    expect(screen.getByText('Total users')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(await screen.findByRole('table', { name: 'Recent conversations' })).toBeInTheDocument();
    expect(screen.getByText(ALICE_CONVERSATION_ID)).toBeInTheDocument();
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

    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenCalledWith(''));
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
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenCalledWith(''));

    await user.type(screen.getByLabelText('Email or user ID'), 'alice@test.local');
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith('alice@test.local'));

    await user.clear(screen.getByLabelText('Email or user ID'));
    await user.type(screen.getByLabelText('Email or user ID'), BOB_PUBLIC_ID);
    await user.click(screen.getByRole('button', { name: 'Search users' }));
    await waitFor(() => expect(adminApi.searchUsers).toHaveBeenLastCalledWith(BOB_PUBLIC_ID));

    const searchList = await screen.findByRole('table', { name: 'User browse results' });
    expect(within(searchList).getByText('Bob')).toBeInTheDocument();
    expect(within(searchList).getByText(BOB_PUBLIC_ID)).toBeInTheDocument();
  });

  it('creates a test account by email and shows the one-time password', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    render(<AdminConsole adminApi={adminApi} />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await user.type(screen.getByLabelText('Email or name'), 'Test_User1');
    await user.click(screen.getByRole('button', { name: 'Create test account' }));

    expect(await screen.findByText('GeneratedPw99')).toBeInTheDocument();
    expect(screen.getByText('hum_DDDDDDDDDDDDDDDDDDDDDD')).toBeInTheDocument();
    expect(adminApi.createTestAccount).toHaveBeenCalledWith({
      email: 'test_user1@test.local',
      displayName: undefined,
      password: undefined,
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

  it('lists LLM providers with masked keys and saves a new provider without echoing the key', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    const createLLMProvider = vi.fn(async (request) => ({
      provider: {
        id: request.id,
        displayName: request.displayName || request.id,
        baseUrl: request.baseUrl,
        model: request.model,
        enabled: request.enabled,
        isDefault: request.isDefault,
        secretName: `llm-${request.id}-api-key`,
        keyMasked: '****abcd',
      },
      applied: true,
      applyMessage: '已应用：agent-runtime-uat 正在滚动重启',
    }));
    adminApi.createLLMProvider = createLLMProvider;

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: 'LLM 管理' }));

    const table = await screen.findByRole('table', { name: 'LLM provider list' });
    expect(within(table).getByText('****abcd')).toBeInTheDocument();
    expect(within(table).getByText('deepseek-chat')).toBeInTheDocument();
    expect(screen.queryByText(/sk-secret-abcd/)).not.toBeInTheDocument();

    await user.type(screen.getByPlaceholderText('sk-...（只写不读）'), 'sk-secret-abcd');
    await user.click(screen.getByRole('button', { name: '新增供应商' }));

    await waitFor(() =>
      expect(createLLMProvider).toHaveBeenCalledWith(
        expect.objectContaining({ id: 'deepseek', apiKey: 'sk-secret-abcd' }),
      ),
    );
    expect(await screen.findByText(/已应用：agent-runtime-uat/)).toBeInTheDocument();
    expect(screen.queryByText(/sk-secret-abcd/)).not.toBeInTheDocument();
  });

  it('fetches models from the provider, defaults to deepseek-chat and saves the selected model', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    const createLLMProvider = vi.fn(async (request) => ({
      provider: {
        id: request.id,
        displayName: request.displayName || request.id,
        baseUrl: request.baseUrl,
        model: request.model,
        enabled: request.enabled,
        isDefault: request.isDefault,
        secretName: `llm-${request.id}-api-key`,
        keyMasked: '****abcd',
      },
      applied: true,
      applyMessage: '已应用：agent-runtime-uat 正在滚动重启',
    }));
    adminApi.createLLMProvider = createLLMProvider;

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: 'LLM 管理' }));

    await user.type(screen.getByPlaceholderText('sk-...（只写不读）'), 'sk-secret-abcd');
    await user.click(screen.getByRole('button', { name: '拉取模型' }));

    await waitFor(() =>
      expect(adminApi.listLLMModels).toHaveBeenCalledWith({
        apiKey: 'sk-secret-abcd',
        baseUrl: 'https://api.deepseek.com',
      }),
    );
    const select = await screen.findByRole('combobox', { name: /Model/ });
    expect(select).toHaveValue('deepseek-chat');
    expect(await screen.findByRole('status')).toHaveTextContent('已拉取 2 个模型');

    await user.selectOptions(select, 'deepseek-reasoner');
    await user.click(screen.getByRole('button', { name: '新增供应商' }));
    await waitFor(() =>
      expect(createLLMProvider).toHaveBeenCalledWith(
        expect.objectContaining({ model: 'deepseek-reasoner', apiKey: 'sk-secret-abcd' }),
      ),
    );
    expect(screen.queryByText(/sk-secret-abcd/)).not.toBeInTheDocument();
  });

  it('shows token statistics totals and the empty state', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: 'Token 统计' }));

    const table = await screen.findByRole('table', { name: 'Token stats table' });
    expect(within(table).getByText('deepseek')).toBeInTheDocument();
    expect(within(table).getByText('1,200')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Token totals' })).toBeInTheDocument();

    adminApi.getLLMTokenStats = vi.fn(async () => ({
      ...tokenStats,
      totals: { ...tokenStats.totals, calls: 0, succeeded: 0, failed: 0, promptTokens: 0, completionTokens: 0, cachedTokens: 0, totalTokens: 0, credits: '0.0000' },
      items: [],
    }));
    await user.click(screen.getByRole('button', { name: '查询' }));
    const empty = await screen.findByRole('region', { name: 'Empty token stats' });
    expect(within(empty).getByText('该时间范围没有 token 数据')).toBeInTheDocument();
  });

  it('opens the configuration view directly for the /admin/config SPA route', async () => {
    window.history.pushState({}, '', '/admin/config');
    render(<AdminConsole adminApi={createAdminApi()} />);

    expect(await screen.findByRole('heading', { name: '配置' })).toBeInTheDocument();
    expect(await screen.findByRole('table', { name: 'ConfigMap list' })).toBeInTheDocument();
    window.history.pushState({}, '', '/');
  });

  it('switches the payment provider from the admin console', async () => {
    const user = userEvent.setup();
    const adminApi = createAdminApi();
    const updatePaymentRouter = vi.fn(async (request: { provider: 'creem' | 'waffo' | 'alipay' }) => ({
      provider: request.provider,
      strategy: 'single',
      configMap: 'agents-im-payment-router-uat',
      configured: true,
      availableProviders: ['creem', 'waffo'] as Array<'creem' | 'waffo' | 'alipay'>,
    }));
    adminApi.updatePaymentRouter = updatePaymentRouter;

    render(<AdminConsole adminApi={adminApi} />);
    await user.click(await screen.findByRole('button', { name: '支付路由' }));
    expect(await screen.findByRole('heading', { name: '支付路由' })).toBeInTheDocument();
    expect(await screen.findByText('agents-im-payment-router-uat')).toBeInTheDocument();

    await user.click(screen.getByRole('radio', { name: /Waffo/ }));
    await user.click(screen.getByRole('button', { name: '保存切换' }));

    expect(updatePaymentRouter).toHaveBeenCalledWith({ provider: 'waffo' });
    expect(await screen.findByText(/已切换到 waffo/)).toBeInTheDocument();
    expect(screen.queryByText(/creem_test_|webhook_secret/i)).not.toBeInTheDocument();
  });
});
