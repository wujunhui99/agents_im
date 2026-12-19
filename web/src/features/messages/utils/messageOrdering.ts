import type { ChatMessage, Conversation } from '../../../models/messages';

type MessageEntry = {
  message: ChatMessage;
  index: number;
};

export function canonicalMessageEntries(messages: ChatMessage[]) {
  const entries = new Map<string, MessageEntry>();
  const aliases = new Map<string, string>();

  messages.forEach((message, index) => {
    const identityKeys = messageIdentityKeys(message);
    const existingKey =
      identityKeys.map((key) => aliases.get(key)).find((key): key is string => Boolean(key)) ??
      identityKeys.find((key) => entries.has(key)) ??
      identityKeys[0];
    const existing = entries.get(existingKey);
    if (!existing) {
      entries.set(existingKey, { message, index });
    } else {
      entries.set(existingKey, {
        message: chooseCanonicalMessage(existing.message, message),
        index: Math.min(existing.index, index),
      });
    }
    identityKeys.forEach((key) => aliases.set(key, existingKey));
  });

  return Array.from(entries.values());
}

export function canonicalChatMessages(messages: ChatMessage[]) {
  return canonicalMessageEntries(messages).map((entry) => entry.message);
}

/**
 * 展示顺序：有权威 seq 的按 seq 升序；没有 seq 的本地占位（sending/accepted）
 * 统一排到末尾，且彼此保持插入顺序。这样占位不会挡住之后到达的 seq 消息，
 * 也不会让"异步 ACK 还没拿到 seq"把整段历史挤乱。
 */
export function orderedChatMessages(messages: ChatMessage[]) {
  return canonicalMessageEntries(messages)
    .sort(compareMessageEntries)
    .map((entry) => entry.message);
}

function compareMessageEntries(left: MessageEntry, right: MessageEntry) {
  const leftSeq = authoritativeSeq(left.message);
  const rightSeq = authoritativeSeq(right.message);
  if (leftSeq !== undefined && rightSeq !== undefined && leftSeq !== rightSeq) {
    return leftSeq - rightSeq;
  }
  if (leftSeq !== undefined && rightSeq === undefined) return -1;
  if (leftSeq === undefined && rightSeq !== undefined) return 1;
  if (leftSeq === undefined && rightSeq === undefined) return left.index - right.index;
  return stableMessageTieBreaker(left.message).localeCompare(stableMessageTieBreaker(right.message));
}

export function upsertCanonicalMessage(messages: ChatMessage[], pendingMessageId: string, nextMessage: ChatMessage) {
  let replaced = false;
  const nextIdentityKeys = new Set(messageIdentityKeys(nextMessage));
  const updatedMessages = messages.map((message) => {
    if (message.id === pendingMessageId || messageIdentityKeys(message).some((key) => nextIdentityKeys.has(key))) {
      replaced = true;
      return chooseCanonicalMessage(message, nextMessage);
    }
    return message;
  });
  if (!replaced) {
    updatedMessages.push(nextMessage);
  }
  return canonicalChatMessages(updatedMessages);
}

export function hasAuthoritativeSeq(message: ChatMessage): message is ChatMessage & { seq: number } {
  return authoritativeSeq(message) !== undefined;
}

export function authoritativeSeq(message: ChatMessage) {
  return typeof message.seq === 'number' && Number.isFinite(message.seq) && message.seq > 0 ? message.seq : undefined;
}

export function isServerCanonical(message: ChatMessage) {
  return Boolean(message.serverMsgId) || hasAuthoritativeSeq(message);
}

export function maxReadableSeq(messages: ChatMessage[]) {
  return orderedChatMessages(messages).reduce<number | undefined>((maxSeq, message) => {
    const seq = authoritativeSeq(message);
    if (seq === undefined) return maxSeq;
    return maxSeq === undefined ? seq : Math.max(maxSeq, seq);
  }, undefined);
}

export function nextConversationMaxSeq(conversation: Conversation, message: ChatMessage) {
  const nextSeq = authoritativeSeq(message) ?? 0;
  return Math.max(conversation.maxSeq ?? 0, nextSeq);
}

export function shouldRenderDateSeparator(message: ChatMessage, previousMessage: ChatMessage | undefined) {
  return !previousMessage || messageLocalDayKey(message.sendTime) !== messageLocalDayKey(previousMessage.sendTime);
}

export function formatMessageTime(timestamp: number, locale = 'zh-CN') {
  const date = new Date(timestamp);
  try {
    return new Intl.DateTimeFormat(locale, {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    }).format(date);
  } catch {
    return `${padTwoDigits(date.getHours())}:${padTwoDigits(date.getMinutes())}`;
  }
}

export function formatMessageDate(timestamp: number, locale = 'zh-CN') {
  const date = new Date(timestamp);
  try {
    return new Intl.DateTimeFormat(locale, {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
    }).format(date);
  } catch {
    return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`;
  }
}

function messageLocalDayKey(timestamp: number) {
  const date = new Date(timestamp);
  return `${date.getFullYear()}-${padTwoDigits(date.getMonth() + 1)}-${padTwoDigits(date.getDate())}`;
}

function padTwoDigits(value: number) {
  return value.toString().padStart(2, '0');
}

function messageIdentityKeys(message: ChatMessage) {
  return uniqueStrings([
    message.serverMsgId ? `server:${message.serverMsgId}` : '',
    message.clientMsgId ? `client:${message.clientMsgId}` : '',
    `local:${message.id}`,
  ]);
}

function chooseCanonicalMessage(current: ChatMessage, candidate: ChatMessage) {
  // 权威 seq 是单向水位：拿到之后不能被后到的 ACK（seq=0/缺失）或本地占位覆盖。
  // 异步写模式下 WS 推送可能先于 HTTP ACK 到达，这里防止 "先 sent 后 accepted"
  // 的降级，也防止 maxSeq/已读水位回退。
  const currentSeq = authoritativeSeq(current);
  const candidateSeq = authoritativeSeq(candidate);
  if (currentSeq !== undefined && candidateSeq === undefined) return current;
  if (currentSeq === undefined && candidateSeq !== undefined) return candidate;

  const currentCanonical = isServerCanonical(current);
  const candidateCanonical = isServerCanonical(candidate);
  if (candidateCanonical && !currentCanonical) return candidate;
  if (currentCanonical && !candidateCanonical) return current;
  // 同一身份的两条记录里，sent 最高；accepted 不能被迟到的 sending 占位覆盖，
  // 但 failed ↔ sending 要跟随"最新一次转换"——失败后重试（同 clientMsgId）
  // 必须能回到 sending，重试失败也必须能再次变回 failed。
  if (candidate.status === 'sent' && current.status !== 'sent') return candidate;
  if (current.status === 'sent' && candidate.status !== 'sent') return current;
  if (candidate.status === 'sending' && current.status === 'accepted') return current;
  return candidate;
}

function stableMessageTieBreaker(message: ChatMessage) {
  return message.serverMsgId ?? message.clientMsgId ?? message.id;
}

function uniqueStrings(values: string[]) {
  return values.filter((value, index) => value !== '' && values.indexOf(value) === index);
}
