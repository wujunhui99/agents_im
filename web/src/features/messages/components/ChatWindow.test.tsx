import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { MediaApi } from '../../../api/media';
import type { ChatMessage, Conversation } from '../../../models/messages';
import { I18nProvider } from '../../../i18n';
import { ChatWindow } from './ChatWindow';

function message(overrides: Partial<ChatMessage>): ChatMessage {
  const id = overrides.id ?? 'm1';
  return {
    id,
    conversationId: 'single:1:2',
    clientMsgId: `c-${id}`,
    senderId: '2',
    receiverId: '1',
    chatType: 'single',
    contentType: 'text',
    content: 'hello',
    messageOrigin: 'human',
    sendTime: new Date('2026-05-05T10:30:00Z').getTime(),
    direction: 'incoming',
    status: 'sent',
    ...overrides,
  };
}

function conversation(messages: ChatMessage[]): Conversation {
  return {
    id: 'single:1:2',
    title: 'Bob',
    avatar: 'B',
    preview: messages[messages.length - 1]?.content ?? '',
    time: '',
    unread: 0,
    color: 'blue',
    chatType: 'single',
    receiverId: '2',
    messages,
  };
}

const mediaApi = {
  getDownloadURL: vi.fn(async () => ({ downloadUrl: 'https://media.test/file' })),
} as unknown as MediaApi;

function renderChat(messages: ChatMessage[], locale: 'zh-CN' | 'en-US' = 'zh-CN') {
  return render(
    <I18nProvider initialLocale={locale}>
      <ChatWindow
        conversation={conversation(messages)}
        onBack={() => undefined}
        onSend={() => undefined}
        onSendAttachment={() => undefined}
        mediaApi={mediaApi}
        downloadMedia={() => undefined}
        onStatus={() => undefined}
        status=""
        sending={false}
        currentUserId="1"
      />
    </I18nProvider>,
  );
}

describe('ChatWindow scroll policy', () => {
  it('offers a jump control for new messages when the reader is scrolled away, and clears it on jump', async () => {
    const first = message({ id: 'm1', content: 'first', seq: 1 });
    const { rerender } = renderChat([first]);
    const thread = screen.getByTestId('message-thread-scroll-region');
    Object.defineProperty(thread, 'scrollHeight', { configurable: true, value: 1200 });
    Object.defineProperty(thread, 'clientHeight', { configurable: true, value: 400 });
    thread.scrollTop = 0;
    fireEvent.scroll(thread);

    const second = message({ id: 'm2', content: 'second', seq: 2 });
    rerender(
      <I18nProvider initialLocale="zh-CN">
        <ChatWindow
          conversation={conversation([first, second])}
          onBack={() => undefined}
          onSend={() => undefined}
          onSendAttachment={() => undefined}
          mediaApi={mediaApi}
          downloadMedia={() => undefined}
          onStatus={() => undefined}
          status=""
          sending={false}
          currentUserId="1"
        />
      </I18nProvider>,
    );

    const jump = await screen.findByRole('button', { name: '跳到最新消息' });
    expect(jump).toHaveTextContent('有新消息');

    await userEvent.click(jump);
    expect(thread.scrollTop).toBe(1200);
    expect(screen.queryByRole('button', { name: '跳到最新消息' })).not.toBeInTheDocument();
  });
});

describe('ChatWindow English interface', () => {
  it('renders composer, status and dates in English only', () => {
    renderChat(
      [
        message({ id: 'm1', content: 'hello there', direction: 'incoming', seq: 1 }),
        message({
          id: 'm2',
          content: 'reply',
          direction: 'outgoing',
          status: 'sent',
          seq: 2,
          senderId: '1',
          receiverId: '2',
        }),
      ],
      'en-US',
    );

    expect(screen.getByRole('button', { name: 'Back to conversations' })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Message' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Send' })).toBeInTheDocument();
    expect(screen.getByRole('log', { name: 'Chat messages' })).toBeInTheDocument();
    expect(screen.getByRole('article', { name: 'Received: hello there' })).toBeInTheDocument();
    expect(screen.getByRole('article', { name: 'You sent: reply' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Sent' })).toBeInTheDocument();
    expect(screen.queryByText('发送')).not.toBeInTheDocument();
    expect(screen.queryByText('输入消息')).not.toBeInTheDocument();
    // Date separators use Intl, never the hard-coded Chinese pattern.
    const separator = screen.getByRole('separator');
    expect(separator.getAttribute('aria-label')).not.toContain('年');
  });

  it('labels a failed outgoing message and exposes an English retry action', async () => {
    const onRetry = vi.fn();
    render(
      <I18nProvider initialLocale="en-US">
        <ChatWindow
          conversation={conversation([
            message({
              id: 'm3',
              content: 'oops',
              direction: 'outgoing',
              status: 'failed',
              senderId: '1',
              receiverId: '2',
            }),
          ])}
          onBack={() => undefined}
          onSend={() => undefined}
          onSendAttachment={() => undefined}
          mediaApi={mediaApi}
          downloadMedia={() => undefined}
          onStatus={() => undefined}
          status=""
          sending={false}
          currentUserId="1"
          onRetryMessage={onRetry}
        />
      </I18nProvider>,
    );

    const article = screen.getByRole('article', { name: 'You sent: oops' });
    expect(within(article).getByText('Failed to send')).toBeInTheDocument();
    await userEvent.click(within(article).getByRole('button', { name: 'Retry sending' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});
