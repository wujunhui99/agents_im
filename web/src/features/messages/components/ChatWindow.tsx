import { ArrowDown, ChevronLeft, FileText, Image as ImageIcon } from 'lucide-react';
import { Fragment, useCallback, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { MediaApi } from '../../../api/media';
import { Avatar } from '../../../components/ui/Avatar';
import { Button } from '../../../components/ui/Button';
import { MessageBubble } from '../../../components/ui/MessageBubble';
import { useI18n } from '../../../i18n';
import type { ChatMessage, Conversation } from '../../../models/messages';
import type { AttachmentKind, MediaDownloadHandler, MentionTarget } from '../types';
import {
  authoritativeSeq,
  formatMessageDate,
  formatMessageTime,
  orderedChatMessages,
  shouldRenderDateSeparator,
} from '../utils/messageOrdering';
import { messageDisplayText } from '../utils/mediaUtils';
import { parseAtMessagePayload } from '../utils/atMessage';
import { FileMessageBubble, ImageMessageBubble } from './MessageBubbles';
import { SendMessageComposer } from './SendMessageComposer';

const NEAR_BOTTOM_PX = 96;

function escapeRegExp(value: string) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// renderAtMessageContent 解析 `at` content 并把展示文本里被 @ 的昵称高亮。解析失败回退原文。
function renderAtMessageContent(content: string): ReactNode {
  const payload = parseAtMessagePayload(content);
  if (!payload) return content;
  const nicknames = (payload.atUsersInfo ?? [])
    .map((info) => info.groupNickname?.trim())
    .filter((name): name is string => !!name);
  if (nicknames.length === 0) return payload.text;
  const pattern = new RegExp(`(@(?:${nicknames.map(escapeRegExp).join('|')}))`, 'g');
  const segments = payload.text.split(pattern);
  return (
    <>
      {segments.map((segment, index) =>
        index % 2 === 1 ? (
          <span key={index} className="message-mention">
            {segment}
          </span>
        ) : (
          <Fragment key={index}>{segment}</Fragment>
        ),
      )}
    </>
  );
}

type Translate = ReturnType<typeof useI18n>['t'];

function renderMessageMetadata(
  message: ChatMessage,
  hasReadSeq: number | undefined,
  t: Translate,
  locale: string,
  onRetry?: (message: ChatMessage) => void,
): ReactNode {
  return (
    <span className="message-metadata">
      <time className="message-time" dateTime={new Date(message.sendTime).toISOString()}>
        {formatMessageTime(message.sendTime, locale)}
      </time>
      {message.direction === 'outgoing'
        ? renderOutgoingMessageStatus(message, hasReadSeq, t, onRetry)
        : null}
    </span>
  );
}

function renderOutgoingMessageStatus(
  message: ChatMessage,
  hasReadSeq: number | undefined,
  t: Translate,
  onRetry?: (message: ChatMessage) => void,
): ReactNode {
  if (message.status === 'sent') {
    // 只有权威 seq 才参与已读比较；异步写 ACK 的 seq=0/缺失已在 parser 归一成
    // undefined（issue #704），不会把占位误判成"对方已读"。
    const seq = authoritativeSeq(message);
    const read = seq !== undefined && seq <= (hasReadSeq ?? 0);
    return (
      <span className="message-metadata-group">
        <span
          className={`message-status message-status-sent message-status-check${read ? ' message-status-read' : ''}`}
          role="img"
          aria-label={read ? t('messages.chat.read') : t('messages.chat.sent')}
        >
          {read ? '✔✔' : '✔'}
        </span>
      </span>
    );
  }
  if (message.status === 'accepted') {
    return (
      <span
        className="message-status message-status-accepted message-status-check"
        role="img"
        aria-label={t('messages.chat.accepted')}
      >
        ✔
      </span>
    );
  }
  if (message.status === 'failed') {
    return (
      <span className="message-metadata-group">
        <span className="message-status message-status-failed">
          {t('messages.chat.failed')}
        </span>
        {onRetry ? (
          <button type="button" className="message-retry-button" onClick={() => onRetry(message)}>
            {t('messages.chat.retry')}
          </button>
        ) : null}
      </span>
    );
  }
  return (
    <span className="message-status message-status-sending">
      {t('messages.chat.sending')}
    </span>
  );
}

function renderMessageContent(message: ChatMessage): ReactNode {
  if (message.contentType === 'image') {
    return (
      <span className="message-attachment message-attachment-image">
        <ImageIcon size={16} aria-hidden="true" />
        <span>{messageDisplayText(message)}</span>
      </span>
    );
  }
  if (message.contentType === 'file') {
    return (
      <span className="message-attachment message-attachment-file">
        <FileText size={16} aria-hidden="true" />
        <span>{messageDisplayText(message)}</span>
      </span>
    );
  }
  if (message.contentType === 'at') {
    return renderAtMessageContent(message.content);
  }
  return message.content;
}

function messageAriaLabel(message: ChatMessage, t: Translate, agentMode = false) {
  const label = messageDisplayText(message);
  if (agentMode && message.messageOrigin === 'human') return t('messages.chat.originHuman', { text: label });
  if (message.messageOrigin === 'ai') return t('messages.chat.originAi', { text: label });
  if (message.messageOrigin === 'system') return t('messages.chat.originSystem', { text: label });
  return message.direction === 'outgoing'
    ? t('messages.chat.outgoing', { text: label })
    : t('messages.chat.incoming', { text: label });
}

function MessageDateSeparator({ timestamp }: { timestamp: number }) {
  const { locale } = useI18n();
  const label = formatMessageDate(timestamp, locale);
  return (
    <div className="message-date-separator" role="separator" aria-label={label}>
      <span>{label}</span>
    </div>
  );
}

export type DraftRestore = {
  key: number;
  text: string;
};

export function ChatWindow({
  conversation,
  onBack,
  onOpenGroupManagement,
  onSend,
  onSendAttachment,
  mediaApi,
  downloadMedia,
  onStatus,
  status,
  sending,
  currentUserId,
  onRetryMessage,
  draftRestore,
  agentMode = false,
}: {
  conversation: Conversation;
  onBack: () => void;
  onOpenGroupManagement?: () => void;
  onSend: (content: string, mentions: MentionTarget[]) => void;
  onSendAttachment: (file: File, kind: AttachmentKind) => void;
  mediaApi: MediaApi;
  downloadMedia: MediaDownloadHandler;
  onStatus: (status: string) => void;
  status: string;
  sending: boolean;
  currentUserId: string;
  onRetryMessage?: (message: ChatMessage) => void;
  draftRestore?: DraftRestore | null;
  /** Show an explicit Human badge for messageOrigin === 'human' (Agent mode). */
  agentMode?: boolean;
}) {
  const { t, locale } = useI18n();
  const sortedMessages = useMemo(() => orderedChatMessages(conversation.messages), [conversation.messages]);
  // 群聊 @ 候选：成员显示名（排除自己）；单聊为空 → 不启用 @ 选择。
  const mentionCandidates = useMemo(() => {
    if (conversation.chatType !== 'group') return [];
    return Object.entries(conversation.groupMemberDisplayNames ?? {})
      .filter(([userId]) => userId !== currentUserId)
      .map(([userId, displayName]) => ({ userId, displayName }));
  }, [conversation.chatType, conversation.groupMemberDisplayNames, currentUserId]);
  const messageThreadRef = useRef<HTMLDivElement>(null);
  const latestMessage = sortedMessages[sortedMessages.length - 1];
  const latestMessageScrollKey = latestMessage
    ? [
        conversation.id,
        sortedMessages.length,
        latestMessage.id,
        latestMessage.serverMsgId ?? '',
        latestMessage.seq ?? '',
        latestMessage.status,
      ].join(':')
    : `${conversation.id}:empty`;
  const previousKeyRef = useRef('');
  const previousConversationRef = useRef('');
  const nearBottomRef = useRef(true);
  const [showJump, setShowJump] = useState(false);

  const scrollToBottom = useCallback(() => {
    const thread = messageThreadRef.current;
    if (!thread) return;
    thread.scrollTop = thread.scrollHeight;
    nearBottomRef.current = true;
    setShowJump(false);
  }, []);

  // Scroll policy: always land at the newest message when opening a thread,
  // when the user was already near the bottom, or when they sent the message.
  // Otherwise keep the reading position and offer an explicit jump control.
  useLayoutEffect(() => {
    const thread = messageThreadRef.current;
    if (!thread) return;
    const conversationChanged = previousConversationRef.current !== conversation.id;
    const previousKey = previousKeyRef.current;
    previousConversationRef.current = conversation.id;
    previousKeyRef.current = latestMessageScrollKey;

    if (conversationChanged || previousKey === '') {
      scrollToBottom();
      return;
    }
    if (previousKey === latestMessageScrollKey) {
      return;
    }
    const latest = sortedMessages[sortedMessages.length - 1];
    if (latest?.direction === 'outgoing' || nearBottomRef.current) {
      scrollToBottom();
    } else {
      setShowJump(true);
    }
  }, [conversation.id, latestMessageScrollKey, scrollToBottom, sortedMessages]);

  function handleThreadScroll() {
    const thread = messageThreadRef.current;
    if (!thread) return;
    const distance = thread.scrollHeight - thread.scrollTop - thread.clientHeight;
    nearBottomRef.current = distance <= NEAR_BOTTOM_PX;
    if (nearBottomRef.current && showJump) {
      setShowJump(false);
    }
  }

  const headerTitleContent = (
    <>
      <Avatar label={conversation.avatar} color={conversation.color} src={conversation.avatarUrl} alt={t('common.avatarAlt', { name: conversation.title })} />
      <h2>{conversation.title}</h2>
    </>
  );

  return (
    <section className="chat-window" aria-label={t('messages.chat.aria', { title: conversation.title })}>
      <header
        className="chat-header"
        role="banner"
        aria-label={t('messages.chat.headerAria', { title: conversation.title })}
      >
        <Button
          variant="icon"
          className="chat-back-button"
          aria-label={t('messages.chat.back')}
          onClick={onBack}
        >
          <ChevronLeft size={24} aria-hidden="true" />
        </Button>
        {onOpenGroupManagement ? (
          <button
            className="chat-header-title chat-header-title-button"
            type="button"
            aria-label={t('messages.chat.openGroup', { title: conversation.title })}
            onClick={onOpenGroupManagement}
          >
            {headerTitleContent}
          </button>
        ) : (
          <div className="chat-header-title">{headerTitleContent}</div>
        )}
      </header>
      {status ? (
        <p className="inline-status transient-status" role="status">
          {status}
        </p>
      ) : null}
      <div className="message-thread-wrap">
        <div
          className="message-thread"
          role="log"
          aria-label={t('messages.chat.logAria')}
          data-testid="message-thread-scroll-region"
          ref={messageThreadRef}
          onScroll={handleThreadScroll}
        >
          {sortedMessages.length === 0 ? (
            <p className="message-thread-empty">{t('messages.chat.emptyThread')}</p>
          ) : null}
          {sortedMessages.map((message, index) => (
            <Fragment key={message.id}>
              {shouldRenderDateSeparator(message, sortedMessages[index - 1]) ? (
                <MessageDateSeparator timestamp={message.sendTime} />
              ) : null}
              <article
                className={`message-row message-${message.direction} message-origin-${message.messageOrigin}`}
                aria-label={messageAriaLabel(message, t, agentMode)}
              >
                <div className="message-body">
                  {conversation.chatType === 'group' && message.direction === 'incoming' ? (
                    <span className="message-sender-name">
                      {message.senderDisplayName ?? t('messages.chat.senderFallback')}
                    </span>
                  ) : null}
                  {message.messageOrigin === 'ai' ? (
                    <span className="message-origin-badge">{t('messages.chat.aiBadge')}</span>
                  ) : null}
                  {agentMode && message.messageOrigin === 'human' ? (
                    <span className="message-origin-badge message-origin-human" data-origin="human">
                      {t('messages.chat.humanBadge')}
                    </span>
                  ) : null}
                  {message.messageOrigin === 'system' ? (
                    <span className="message-origin-badge message-origin-system">
                      {t('messages.chat.systemBadge')}
                    </span>
                  ) : null}
                  {message.contentType === 'image' ? (
                    <ImageMessageBubble
                      message={message}
                      mediaApi={mediaApi}
                      downloadMedia={downloadMedia}
                      onStatus={onStatus}
                      metadata={renderMessageMetadata(message, conversation.hasReadSeq, t, locale, onRetryMessage)}
                    />
                  ) : message.contentType === 'file' ? (
                    <FileMessageBubble
                      message={message}
                      mediaApi={mediaApi}
                      downloadMedia={downloadMedia}
                      onStatus={onStatus}
                      metadata={renderMessageMetadata(message, conversation.hasReadSeq, t, locale, onRetryMessage)}
                    />
                  ) : (
                    <MessageBubble
                      direction={message.direction}
                      metadata={renderMessageMetadata(message, conversation.hasReadSeq, t, locale, onRetryMessage)}
                    >
                      {renderMessageContent(message)}
                    </MessageBubble>
                  )}
                </div>
              </article>
            </Fragment>
          ))}
        </div>
        {showJump ? (
          <button
            type="button"
            className="jump-to-latest"
            aria-label={t('messages.jumpToLatest')}
            onClick={scrollToBottom}
          >
            <ArrowDown size={16} aria-hidden="true" />
            <span>{t('messages.newMessages')}</span>
          </button>
        ) : null}
      </div>
      <SendMessageComposer
        onSend={onSend}
        onSendAttachment={onSendAttachment}
        sending={sending}
        mentionCandidates={mentionCandidates}
        draftRestore={draftRestore}
      />
    </section>
  );
}
