import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { ContactsApi } from '../../api/contacts';
import type { GroupsApi } from '../../api/groups';
import type { MediaApi } from '../../api/media';
import type { MessageApi, ServerMessage } from '../../api/messages';
import { I18nProvider } from '../../i18n';
import { MessagesPage } from './MessagesPage';

const currentUserId = '1';

function serverMessage(
  conversationId: string,
  seq: number,
  content: string,
  overrides: Partial<ServerMessage> = {},
): ServerMessage {
  return {
    serverMsgId: `srv_${conversationId}_${seq}`,
    clientMsgId: `cli_${conversationId}_${seq}`,
    conversationId,
    seq,
    senderId: '2',
    receiverId: currentUserId,
    groupId: '',
    chatType: 'single',
    contentType: 'text',
    content,
    sendTime: new Date('2026-05-05T10:00:00Z').getTime() + seq * 1000,
    createdAt: new Date('2026-05-05T10:00:00Z').getTime() + seq * 1000,
    ...overrides,
  };
}

const bobId = 'single:1:2';
const aliceId = 'single:1:3';
const bobMessage = serverMessage(bobId, 1, 'hello world from Bob');
const aliceMessage = serverMessage(aliceId, 1, 'dinner plans with Alice', { senderId: '3' });

function conversationStates() {
  return {
    states: [
      {
        conversationId: bobId,
        maxSeq: 1,
        hasReadSeq: 1,
        unreadCount: 0,
        maxSeqTime: bobMessage.sendTime,
        lastMessage: bobMessage,
      },
      {
        conversationId: aliceId,
        maxSeq: 1,
        hasReadSeq: 0,
        unreadCount: 1,
        maxSeqTime: aliceMessage.sendTime,
        lastMessage: aliceMessage,
      },
    ],
  };
}

function createMessageApi(overrides: Partial<MessageApi> = {}): MessageApi {
  return {
    getConversationSeqs: vi.fn(async () => conversationStates()),
    pullMessages: vi.fn(async (conversationId: string) => ({
      conversationId,
      messages: conversationId === bobId ? [bobMessage] : [aliceMessage],
    })),
    sendMessage: vi.fn(async (request) => ({
      deduplicated: false,
      message: serverMessage(bobId, 2, request.content, {
        senderId: currentUserId,
        receiverId: '2',
        chatType: 'single',
        clientMsgId: request.clientMsgId,
      }),
    })),
    markRead: vi.fn(async (conversationId: string, request) => ({
      conversationId,
      hasReadSeq: request.hasReadSeq,
    })),
    ...overrides,
  } as MessageApi;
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

function renderPage(messageApi: MessageApi, props: Record<string, unknown> = {}) {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <MessagesPage
        currentUserId={currentUserId}
        messageApi={messageApi}
        contactsApi={createContactsApi()}
        groupsApi={createGroupsApi()}
        mediaApi={mediaApi}
        webSocketUrl={undefined}
        {...props}
      />
    </I18nProvider>,
  );
}

describe('MessagesPage first screen', () => {
  it('filters conversations by title and preview and shows a search empty state', async () => {
    const user = userEvent.setup();
    renderPage(createMessageApi());

    expect(await screen.findByRole('button', { name: /Bob/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Alice/ })).toBeInTheDocument();

    const search = screen.getByRole('searchbox', { name: '搜索会话' });
    await user.type(search, 'hello world');
    expect(screen.getByRole('button', { name: /Bob/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Alice/ })).not.toBeInTheDocument();

    await user.clear(search);
    await user.type(search, 'nobody-matches');
    expect(screen.getByText('没有匹配“nobody-matches”的会话')).toBeInTheDocument();
    expect(screen.queryByText('暂无会话')).not.toBeInTheDocument();
  });

  it('renders an error with a reason and retry, and never shows the empty state', async () => {
    const user = userEvent.setup();
    const getConversationSeqs = vi
      .fn()
      .mockRejectedValueOnce(new Error('gateway unavailable'))
      .mockResolvedValueOnce(conversationStates());
    renderPage(createMessageApi({ getConversationSeqs } as Partial<MessageApi>));

    expect(await screen.findByText('无法加载会话')).toBeInTheDocument();
    expect(screen.getByText('gateway unavailable')).toBeInTheDocument();
    expect(screen.queryByText('暂无会话')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByRole('button', { name: /Bob/ })).toBeInTheDocument();
    expect(screen.queryByText('无法加载会话')).not.toBeInTheDocument();
  });

  it('shows the real empty state only after a successful empty load', async () => {
    renderPage(
      createMessageApi({ getConversationSeqs: vi.fn(async () => ({ states: [] })) } as Partial<MessageApi>),
    );
    expect(await screen.findByText('暂无会话')).toBeInTheDocument();
  });

});

describe('MessagesPage conversation URL contract', () => {
  it('renders the conversation selected by the URL and reports closing through the callback', async () => {
    const user = userEvent.setup();
    const onConversationSelect = vi.fn();
    renderPage(createMessageApi(), {
      conversationId: bobId,
      onConversationSelect,
      onOpenMoments: () => undefined,
    });

    const log = await screen.findByRole('log', { name: '聊天消息' });
    expect(within(log).getByText('hello world from Bob')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Alice/ })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '返回消息列表' }));
    expect(onConversationSelect).toHaveBeenCalledWith(null);
  });
});

describe('MessagesPage send failure recovery', () => {
  it('restores the draft and retries the failed message without retyping', async () => {
    const user = userEvent.setup();
    const sendMessage = vi
      .fn()
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce({
        deduplicated: false,
        message: serverMessage(bobId, 2, 'please retry me', {
          senderId: currentUserId,
          receiverId: '2',
          clientMsgId: 'retry-client-id',
        }),
      });
    renderPage(createMessageApi({ sendMessage } as Partial<MessageApi>), { conversationId: bobId });

    const composer = await screen.findByRole('textbox', { name: '输入消息' });
    await user.type(composer, 'please retry me');
    await user.click(screen.getByRole('button', { name: '发送' }));

    expect(await screen.findByText('发送失败')).toBeInTheDocument();
    expect(composer).toHaveValue('please retry me');

    await user.click(screen.getByRole('button', { name: '重试发送' }));
    await waitFor(() => expect(sendMessage).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText('发送失败')).not.toBeInTheDocument());
  });
});

describe('MessagesPage deep links', () => {
  it('restores a conversation from /chats/:id even when it is not in the seq list', async () => {
    const messageApi = createMessageApi({
      getConversationSeqs: vi.fn(async () => ({ states: [] })),
      pullMessages: vi.fn(async () => ({ conversationId: bobId, messages: [bobMessage] })),
    } as Partial<MessageApi>);
    renderPage(messageApi, { conversationId: bobId });

    const log = await screen.findByRole('log', { name: '聊天消息' });
    expect(within(log).getByText('hello world from Bob')).toBeInTheDocument();
  });
});
