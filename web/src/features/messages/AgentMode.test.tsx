import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { MailAgent, PairedAgentApi } from '../../api/agents';
import type { ContactsApi } from '../../api/contacts';
import type { GroupsApi } from '../../api/groups';
import type { MediaApi } from '../../api/media';
import type { MessageApi, SendMessageRequest, ServerMessage } from '../../api/messages';
import type { WebSocketFactory, WebSocketLike } from '../../api/websocketClient';
import { I18nProvider } from '../../i18n';
import { MessagesPage } from './MessagesPage';

const humanId = 'hum_1';
const agentId = 'agt_1';
const peerId = 'hum_2';
const agentConversationId = `single:${agentId}:${peerId}`;

function serverMessage(
  overrides: Partial<ServerMessage> & Pick<ServerMessage, 'seq' | 'content'>,
): ServerMessage {
  const { seq = 0, content, ...rest } = overrides;
  return {
    serverMsgId: `srv_${seq}`,
    clientMsgId: `cli_${seq}`,
    conversationId: agentConversationId,
    seq,
    senderId: agentId,
    receiverId: peerId,
    groupId: '',
    chatType: 'single',
    contentType: 'text',
    content,
    sendTime: 1777464000000 + seq * 1000,
    createdAt: 1777464000000 + seq * 1000,
    ...rest,
  };
}

function createHumanMessageApi(): MessageApi {
  return {
    getConversationSeqs: vi.fn(async () => ({ states: [] })),
    pullMessages: vi.fn(async (conversationId: string) => ({ conversationId, messages: [] })),
    sendMessage: vi.fn(async () => {
      throw new Error('human message API must not be used in Agent mode');
    }),
    markRead: vi.fn(async (conversationId: string, request) => ({
      conversationId,
      hasReadSeq: request.hasReadSeq,
    })),
  };
}

function createContactsApi(): ContactsApi {
  return {
    listFriends: vi.fn(async () => ({ friends: [] })),
  } as unknown as ContactsApi;
}

function createGroupsApi(): GroupsApi {
  return {
    getGroup: vi.fn(),
    listMembers: vi.fn(async () => ({ group_id: '', members: [] })),
  } as unknown as GroupsApi;
}

const mediaApi = {} as MediaApi;

const agentMessages: ServerMessage[] = [
  serverMessage({
    seq: 1,
    content: '来自对方的人类消息',
    senderId: peerId,
    receiverId: agentId,
    messageOrigin: 'human',
  }),
  serverMessage({ seq: 2, content: 'AI 自动回复', messageOrigin: 'ai' }),
  serverMessage({ seq: 3, content: '无来源消息', messageOrigin: undefined }),
  serverMessage({ seq: 4, content: '人类代发消息', messageOrigin: 'human' }),
];

function createAgentApi(overrides: Partial<MessageApi> = {}): MessageApi {
  return {
    getConversationSeqs: vi.fn(async () => ({
      states: [
        {
          conversationId: agentConversationId,
          maxSeq: 4,
          hasReadSeq: 0,
          unreadCount: 1,
          maxSeqTime: agentMessages[agentMessages.length - 1].sendTime,
          lastMessage: agentMessages[agentMessages.length - 1],
        },
      ],
    })),
    pullMessages: vi.fn(async () => ({
      conversationId: agentConversationId,
      messages: agentMessages,
    })),
    sendMessage: vi.fn(async (request: SendMessageRequest) => ({
      deduplicated: false,
      message: serverMessage({
        serverMsgId: 'srv_sent',
        clientMsgId: request.clientMsgId,
        conversationId: agentConversationId,
        seq: 5,
        content: request.content,
        senderId: agentId,
        receiverId: peerId,
        messageOrigin: 'human',
      }),
    })),
    markRead: vi.fn(async (conversationId: string, request) => ({
      conversationId,
      hasReadSeq: request.hasReadSeq,
    })),
    ...overrides,
  };
}

function renderPage({
  pairedAgentApi,
  agentApi = createAgentApi(),
  humanApi = createHumanMessageApi(),
  webSocketFactory,
}: {
  pairedAgentApi: PairedAgentApi;
  agentApi?: MessageApi;
  humanApi?: MessageApi;
  webSocketFactory?: WebSocketFactory;
}) {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <MessagesPage
        currentUserId={humanId}
        messageApi={humanApi}
        pairedAgentApi={pairedAgentApi}
        agentMessageApi={agentApi}
        contactsApi={createContactsApi()}
        groupsApi={createGroupsApi()}
        mediaApi={mediaApi}
        webSocketUrl={webSocketFactory ? '/ws' : ''}
        webSocketToken={webSocketFactory ? 'test-token' : undefined}
        webSocketFactory={webSocketFactory}
      />
    </I18nProvider>,
  );
}

describe('Human / Agent chat mode switch', () => {
  it('loads paired Agent conversations, uses the Agent identity, labels only human origins, and sends via the Agent API', async () => {
    const user = userEvent.setup();
    const humanApi = createHumanMessageApi();
    const agentApi = createAgentApi();
    const pairedAgentApi: PairedAgentApi = {
      getPairedAgent: vi.fn(async (): Promise<MailAgent> => ({
        agent_id: agentId,
        email: 'agent@example.test',
        display_name: 'Alice Agent',
      })),
    };
    renderPage({ pairedAgentApi, agentApi, humanApi });

    expect(await screen.findByText('暂无会话')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '人类' })).toHaveAttribute('aria-pressed', 'true');

    await user.click(screen.getByRole('button', { name: 'Agent' }));

    expect(pairedAgentApi.getPairedAgent).toHaveBeenCalledTimes(1);
    expect(await screen.findByText(/Agent：Alice Agent/)).toBeInTheDocument();
    expect(agentApi.getConversationSeqs).toHaveBeenCalledWith([]);
    const conversationButton = await screen.findByRole('button', { name: /hum_2/ });
    expect(within(conversationButton).getByText('Human')).toBeInTheDocument();

    await user.click(conversationButton);

    await waitFor(() =>
      expect(agentApi.pullMessages).toHaveBeenCalledWith(
        agentConversationId,
        expect.objectContaining({ fromSeq: 1, order: 'asc' }),
      ),
    );
    const thread = await screen.findByRole('log', { name: '聊天消息' });
    const aiRow = (await within(thread).findByText('AI 自动回复')).closest('article') as HTMLElement;
    // The paired agent is "me" in Agent mode, so its messages are outgoing.
    expect(aiRow).toHaveClass('message-outgoing');
    expect(aiRow).toHaveClass('message-origin-ai');
    expect(within(aiRow).getByText('AI Agent')).toBeInTheDocument();
    expect(within(aiRow).queryByText('Human')).not.toBeInTheDocument();

    const unknownRow = (await within(thread).findByText('无来源消息')).closest('article') as HTMLElement;
    expect(within(unknownRow).queryByText('Human')).not.toBeInTheDocument();

    const humanRow = (await within(thread).findByText('人类代发消息')).closest('article') as HTMLElement;
    expect(within(humanRow).getByText('Human')).toBeInTheDocument();
    expect(within(humanRow).queryByText('AI Agent')).not.toBeInTheDocument();

    await waitFor(() =>
      expect(agentApi.markRead).toHaveBeenCalledWith(agentConversationId, { hasReadSeq: 1 }),
    );

    const composer = screen.getByRole('textbox', { name: '输入消息' });
    await user.type(composer, '人类通过 Agent 发送');
    await user.click(screen.getByRole('button', { name: '发送' }));

    await waitFor(() => expect(agentApi.sendMessage).toHaveBeenCalledTimes(1));
    expect((agentApi.sendMessage as ReturnType<typeof vi.fn>).mock.calls[0][0]).toMatchObject({
      chatType: 'single',
      receiverId: peerId,
      contentType: 'text',
      content: '人类通过 Agent 发送',
    });
    expect(humanApi.sendMessage).not.toHaveBeenCalled();

    const sentRow = (await within(thread).findByText('人类通过 Agent 发送')).closest('article') as HTMLElement;
    expect(within(sentRow).getByText('Human')).toBeInTheDocument();
  });

  it('shows a create-Agent empty state without claiming Agent mode is unavailable when no owned Agent exists', async () => {
    const user = userEvent.setup();
    const agentApi = createAgentApi();
    const pairedAgentApi: PairedAgentApi = { getPairedAgent: vi.fn(async () => null) };
    renderPage({ pairedAgentApi, agentApi });

    await screen.findByText('暂无会话');
    await user.click(screen.getByRole('button', { name: 'Agent' }));

    expect(await screen.findByText('尚未创建 Agent')).toBeInTheDocument();
    expect(screen.queryByText('Agent 模式不可用')).not.toBeInTheDocument();
    expect(screen.getByText(/创建 Agent 后即可使用 Agent 模式/)).toBeInTheDocument();
    expect(agentApi.getConversationSeqs).not.toHaveBeenCalled();
    expect(screen.queryByRole('textbox', { name: '输入消息' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '发送' })).not.toBeInTheDocument();
    const agentButton = screen.getByRole('button', { name: 'Agent' });
    expect(agentButton).toHaveAttribute('aria-pressed', 'true');
    expect(agentButton).not.toHaveAttribute('aria-describedby');
  });

  it('shows a loading state while the paired-Agent lookup is pending', async () => {
    const user = userEvent.setup();
    let resolveAgent!: (value: MailAgent | null) => void;
    const getPairedAgent = vi.fn(
      () =>
        new Promise<MailAgent | null>((resolve) => {
          resolveAgent = resolve;
        }),
    );
    const pairedAgentApi: PairedAgentApi = { getPairedAgent };
    renderPage({ pairedAgentApi });

    await screen.findByText('暂无会话');
    await user.click(screen.getByRole('button', { name: 'Agent' }));
    expect(await screen.findByText('正在查找你的 Agent…')).toBeInTheDocument();

    await act(async () => {
      resolveAgent(null);
    });
    expect(await screen.findByText('尚未创建 Agent')).toBeInTheDocument();
  });

  it('shows a retryable error when the paired-Agent lookup fails', async () => {
    const user = userEvent.setup();
    const errorApi: PairedAgentApi = {
      getPairedAgent: vi
        .fn()
        .mockRejectedValueOnce(new Error('network down'))
        .mockResolvedValueOnce({ agent_id: agentId, email: 'agent@example.test', display_name: 'Alice Agent' }),
    };
    renderPage({ pairedAgentApi: errorApi });
    await screen.findByText('暂无会话');
    await user.click(screen.getByRole('button', { name: 'Agent' }));

    expect(await screen.findByText('加载 Agent 失败')).toBeInTheDocument();
    expect(screen.getByText('network down')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText(/Agent：Alice Agent/)).toBeInTheDocument();
  });

  it('keeps the human WebSocket connection only while Human mode is active', async () => {
    const user = userEvent.setup();
    const sockets: FakeSocket[] = [];
    const factory: WebSocketFactory = () => {
      const socket = new FakeSocket();
      sockets.push(socket);
      return socket;
    };
    renderPage({
      pairedAgentApi: { getPairedAgent: vi.fn(async () => null) },
      webSocketFactory: factory,
    });

    await waitFor(() => expect(sockets).toHaveLength(1));

    await user.click(screen.getByRole('button', { name: 'Agent' }));
    await screen.findByText('尚未创建 Agent');
    expect(sockets).toHaveLength(1);
    expect(sockets[0].readyState).toBe(3);

    await user.click(screen.getByRole('button', { name: '人类' }));
    await waitFor(() => expect(sockets).toHaveLength(2));
  });

  it('does not show a disconnected banner after switching from Human to Agent', async () => {
    const user = userEvent.setup();
    const sockets: FakeSocket[] = [];
    const factory: WebSocketFactory = () => {
      const socket = new FakeSocket();
      sockets.push(socket);
      return socket;
    };
    renderPage({
      pairedAgentApi: {
        getPairedAgent: vi.fn(
          async (): Promise<MailAgent> => ({
            agent_id: agentId,
            email: 'agent@example.test',
            display_name: 'Alice Agent',
          }),
        ),
      },
      webSocketFactory: factory,
    });

    await waitFor(() => expect(sockets).toHaveLength(1));
    await user.click(screen.getByRole('button', { name: 'Agent' }));
    await waitFor(() => expect(sockets[0].readyState).toBe(3));
    expect(await screen.findByText(/Agent：Alice Agent/)).toBeInTheDocument();

    expect(screen.queryByText('WebSocket 已断开，正在重连')).not.toBeInTheDocument();
    expect(screen.queryByText(/正在重连/)).not.toBeInTheDocument();
  });
});

class FakeSocket implements WebSocketLike {
  readyState = 1;
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent<string | ArrayBuffer>) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;

  send() {}

  close(code = 1000, reason = '') {
    this.readyState = 3;
    // Browsers deliver the close event after close(); emit it synchronously
    // here so a component cleanup cannot hide a released callback.
    this.onclose?.({ code, reason } as CloseEvent);
  }
}
