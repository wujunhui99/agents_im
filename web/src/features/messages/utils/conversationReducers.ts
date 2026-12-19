import { getLocale, translate } from '../../../i18n';
import type { MessageApi, ServerMessage } from '../../../api/messages';
import type { ChatMessage, Conversation } from '../../../models/messages';
import type { PendingMessageInput } from '../types';
import { attachGroupSenderDisplayName } from './groupUtils';
import { messageDisplayText } from './mediaUtils';
import {
  canonicalChatMessages,
  hasAuthoritativeSeq,
  maxReadableSeq,
  nextConversationMaxSeq,
  orderedChatMessages,
  upsertCanonicalMessage,
} from './messageOrdering';
import { serverMessageToChatMessage } from './serverMessageParser';
import {
  conversationPreview,
  conversationsRepresentSameMessageThread,
  liveMessagePeerTarget,
  liveMessageToConversation,
  requiredField,
} from './conversationUtils';

// ── Read-seq ────────────────────────────────────────────────────────────────

export function applyReadSeq(conversation: Conversation, hasReadSeq: number): Conversation {
  const nextHasReadSeq = Math.max(conversation.hasReadSeq ?? 0, hasReadSeq);
  return { ...conversation, hasReadSeq: nextHasReadSeq, unread: unreadAfterRead(conversation, nextHasReadSeq) };
}

function unreadAfterRead(conversation: Conversation, hasReadSeq: number) {
  const maxSeq = conversation.maxSeq ?? maxReadableSeq(conversation.messages) ?? 0;
  if (hasReadSeq >= maxSeq) return 0;
  const previousReadSeq = conversation.hasReadSeq ?? 0;
  const readDelta = Math.max(0, hasReadSeq - previousReadSeq);
  return Math.max(0, conversation.unread - readDelta);
}

export function markConversationRead(conversations: Conversation[], conversationId: string, hasReadSeq: number) {
  return conversations.map((c) => (c.id !== conversationId ? c : applyReadSeq(c, hasReadSeq)));
}

// ── State updaters ──────────────────────────────────────────────────────────

export function upsertStartedConversation(conversations: Conversation[], existingConversationId: string | undefined, draft: Conversation) {
  if (existingConversationId) {
    return conversations.map((c) =>
      c.id === existingConversationId
        ? { ...c, title: draft.title, avatar: draft.avatar, avatarUrl: draft.avatarUrl, receiverId: draft.receiverId }
        : c,
    );
  }
  if (conversations.some((c) => c.id === draft.id)) {
    return conversations.map((c) => (c.id === draft.id ? { ...c, ...draft, messages: c.messages } : c));
  }
  return [draft, ...conversations];
}

export function appendMessage(conversations: Conversation[], conversationId: string, message: ChatMessage) {
  return conversations.map((conversation) => {
    if (conversation.id !== conversationId) return conversation;
    const nextMessages = canonicalChatMessages([...conversation.messages, message]);
    return {
      ...conversation,
      preview: conversationPreview(nextMessages, messageDisplayText(message)),
      previewOrigin: message.messageOrigin,
      time: '',
      lastMessageAt: message.sendTime,
      unread: 0,
      maxSeq: nextConversationMaxSeq(conversation, message),
      messages: nextMessages,
    };
  });
}

export function updateMessage(conversations: Conversation[], conversationId: string, messageId: string, nextMessage: ChatMessage) {
  return conversations.map((conversation) => {
    if (conversation.id !== conversationId && !conversation.messages.some((m) => m.id === messageId)) return conversation;
    const nextMessages = upsertCanonicalMessage(conversation.messages, messageId, nextMessage);
    return {
      ...conversation,
      preview: conversationPreview(nextMessages, messageDisplayText(nextMessage)),
      time: '',
      lastMessageAt: nextMessage.sendTime,
      maxSeq: nextConversationMaxSeq(conversation, nextMessage),
      messages: nextMessages,
    };
  });
}

/**
 * WS `message_received` 合并（issue #704 异步写的回填入口）。
 *
 * - 若本地已有同一条消息的占位/ACK（clientMsgId 或 serverMsgId 任一命中），
 *   `upsertCanonicalMessage` 会把推送里的权威 seq/status=sent 合并进去：
 *   回填 seq、状态从 sending/accepted 变 sent，且只保留一条；
 * - 否则按正常新消息插入/创建会话（原行为）；
 * - 发送者也会收到自己消息的推送：direction=outgoing，不增加未读；
 * - 重复推送、推送与 pull 结果重叠也走同一套身份键去重，不会重复渲染。
 */
export function upsertLiveServerMessage(conversations: Conversation[], message: ChatMessage) {
  let matched = false;
  const nextConversations = conversations.map((conversation) => {
    if (!conversationsRepresentSameMessageThread(conversation, message)) return conversation;
    matched = true;
    const nextMessage = attachGroupSenderDisplayName(message, conversation.groupMemberDisplayNames);
    const nextMessages = upsertCanonicalMessage(conversation.messages, nextMessage.id, nextMessage);
    return {
      ...conversation,
      id: nextMessage.conversationId,
      preview: conversationPreview(nextMessages, messageDisplayText(nextMessage)),
      previewOrigin: nextMessage.messageOrigin,
      time: '',
      lastMessageAt: nextMessage.sendTime,
      unread: nextMessage.direction === 'incoming' ? conversation.unread + 1 : conversation.unread,
      maxSeq: nextConversationMaxSeq(conversation, nextMessage),
      receiverId: liveMessagePeerTarget(nextMessage) ?? conversation.receiverId,
      groupId: nextMessage.groupId ?? conversation.groupId,
      messages: nextMessages,
    };
  });

  if (matched) return nextConversations;
  return [liveMessageToConversation(message), ...conversations];
}

/**
 * ACK 落库：把 HTTP send ACK 应用到本地占位。
 *
 * - 同步模式（ACK 带权威 seq）：与旧实现一致，占位被 ACK 消息替换，status=sent；
 * - 异步模式（ACK seq=0/缺失，status=accepted）：写入 serverMsgId 但**不写 seq**，
 *   占位留在末尾等 WS 推送或之后 pull 回填；
 * - 若同一条消息的推送已经先到（status=sent + 权威 seq），后到的 ACK 不得降级：
 *   由 upsertCanonicalMessage/chooseCanonicalMessage 保住已 sent 的那条；
 * - `messageId` 可能是本地 clientMsgId，也可能是已被推送替换后的 serverMsgId，
 *   两种身份都通过 messageIdentityKeys 收敛，避免重复气泡。
 */
export function confirmSentMessage(conversations: Conversation[], conversationId: string, messageId: string, nextMessage: ChatMessage) {
  return conversations.map((conversation) => {
    if (
      conversation.id !== conversationId &&
      conversation.id !== nextMessage.conversationId &&
      !conversation.messages.some((m) => m.id === messageId)
    ) {
      return conversation;
    }
    const nextMessages = upsertCanonicalMessage(conversation.messages, messageId, nextMessage);
    // 预览取合并后的末条（而不是盲目用 ACK 消息）：异步模式下 ACK 可能晚于
    // 推送/新消息到达，不能让旧消息把预览拽回去。
    const ordered = orderedChatMessages(nextMessages);
    const previewMessage = ordered[ordered.length - 1];
    return {
      ...conversation,
      id: nextMessage.conversationId,
      preview: previewMessage ? messageDisplayText(previewMessage) : conversation.preview,
      previewOrigin: previewMessage?.messageOrigin ?? conversation.previewOrigin,
      time: '',
      lastMessageAt: previewMessage?.sendTime ?? conversation.lastMessageAt,
      unread: 0,
      maxSeq: nextConversationMaxSeq(conversation, nextMessage),
      hasReadSeq: conversation.hasReadSeq,
      receiverId: nextMessage.receiverId ?? conversation.receiverId,
      groupId: nextMessage.groupId ?? conversation.groupId,
      messages: nextMessages,
    };
  });
}

// ── Message creation & send ─────────────────────────────────────────────────

export function createPendingMessage(conversation: Conversation, messageInput: PendingMessageInput, currentUserId: string): ChatMessage {
  const now = Date.now();
  const clientMsgId = `web-${now}-${Math.random().toString(36).slice(2, 8)}`;
  return {
    id: clientMsgId,
    conversationId: conversation.id,
    clientMsgId,
    senderId: currentUserId,
    receiverId: conversation.receiverId,
    groupId: conversation.groupId,
    chatType: conversation.chatType,
    contentType: messageInput.contentType,
    content: messageInput.content,
    messageOrigin: 'human',
    sendTime: now,
    direction: 'outgoing',
    status: 'sending',
  };
}

/**
 * 发送 ACK → 本地状态：ACK 带真实 seq 时就是 sent（同步模式，行为不变）；
 * ACK seq=0/缺失时是 accepted——占位保留，等推送/pull 回填权威 seq。
 */
export function acknowledgedChatMessage(serverMessage: ServerMessage, senderId: string): ChatMessage {
  const acknowledged = serverMessageToChatMessage(serverMessage, senderId);
  return {
    ...acknowledged,
    // id 已经在 parser 里按 serverMsgId → clientMsgId 回退；这里保持同样的
    // 身份字段，让 ACK/推送/拉取在 upsertCanonicalMessage 里收敛到一条。
    status: hasAuthoritativeSeq(acknowledged) ? 'sent' : 'accepted',
  };
}

export function sendMessageWithApi(messageApi: MessageApi, message: ChatMessage): Promise<ChatMessage> {
  const request =
    message.chatType === 'group'
      ? {
          groupId: requiredField(message.groupId, 'groupId'),
          chatType: 'group' as const,
          clientMsgId: requiredField(message.clientMsgId, 'clientMsgId'),
          contentType: message.contentType,
          content: message.content,
        }
      : {
          receiverId: requiredField(message.receiverId, 'receiverId'),
          chatType: 'single' as const,
          clientMsgId: requiredField(message.clientMsgId, 'clientMsgId'),
          contentType: message.contentType,
          content: message.content,
        };
  return messageApi.sendMessage(request).then((response) => acknowledgedChatMessage(response.message, message.senderId));
}

export function sendErrorMessage(error: unknown, chatType: Conversation['chatType']) {
  const message = error instanceof Error ? error.message : '';
  if (chatType === 'group' && /group member|群|forbidden|permission/i.test(message)) {
    return translate(getLocale(), 'messages.error.noGroupPermission');
  }
  return message || translate(getLocale(), 'messages.error.sendFailed');
}
