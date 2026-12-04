import { describe, expect, it } from 'vitest';
import type { ServerMessage } from '../../../api/messages';
import type { ChatMessage, Conversation } from '../../../models/messages';
import {
  acknowledgedChatMessage,
  confirmSentMessage,
  createPendingMessage,
  updateMessage,
  upsertLiveServerMessage,
} from './conversationReducers';
import { mergeConversation } from './conversationUtils';
import { orderedChatMessages } from './messageOrdering';

const currentUserId = '1001';
const peerUserId = '2002';
const conversationId = 'single:1001:2002';

function emptyConversation(): Conversation {
  return {
    id: conversationId,
    title: 'Bob Lin',
    avatar: 'BL',
    preview: '',
    time: '',
    unread: 0,
    maxSeq: 0,
    hasReadSeq: 0,
    color: 'blue',
    chatType: 'single',
    receiverId: peerUserId,
    messages: [],
  };
}

function conversationWith(messages: ChatMessage[], overrides: Partial<Conversation> = {}): Conversation {
  return { ...emptyConversation(), messages, ...overrides };
}

function serverAck(overrides: Partial<ServerMessage> = {}): ServerMessage {
  return {
    serverMsgId: 'srv_async_1',
    clientMsgId: 'web-client-1',
    conversationId,
    senderId: currentUserId,
    receiverId: peerUserId,
    chatType: 'single',
    contentType: 'text',
    content: '异步消息',
    sendTime: 1777464300000,
    createdAt: 1777464300000,
    ...overrides,
  };
}

function pushedMessage(overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: 'srv_async_1',
    conversationId,
    clientMsgId: 'web-client-1',
    serverMsgId: 'srv_async_1',
    seq: 2,
    senderId: currentUserId,
    receiverId: peerUserId,
    chatType: 'single',
    contentType: 'text',
    content: '异步消息',
    messageOrigin: 'human',
    sendTime: 1777464300000,
    direction: 'outgoing',
    status: 'sent',
    ...overrides,
  };
}

function pendingMessage() {
  return {
    ...createPendingMessage(emptyConversation(), { contentType: 'text', content: '异步消息' }, currentUserId),
    clientMsgId: 'web-client-1',
    id: 'web-client-1',
  };
}

function singleMessage(conversation: Conversation) {
  expect(conversation.messages).toHaveLength(1);
  return conversation.messages[0];
}

describe('async write state machine (issue #704 web)', () => {
  it('turns a seq-less ACK into accepted without inventing a seq', () => {
    const pending = pendingMessage();
    const ack = acknowledgedChatMessage(serverAck({ seq: 0 }), currentUserId);

    expect(ack.status).toBe('accepted');
    expect(ack.seq).toBeUndefined();
    expect(ack.serverMsgId).toBe('srv_async_1');
    expect(ack.clientMsgId).toBe('web-client-1');

    const afterAck = confirmSentMessage([conversationWith([pending])], conversationId, pending.id, ack);
    const message = singleMessage(afterAck[0]);
    expect(message.status).toBe('accepted');
    expect(message.seq).toBeUndefined();
    expect(message.serverMsgId).toBe('srv_async_1');
  });

  it('accepts a missing seq on the ACK as accepted too', () => {
    const ack = acknowledgedChatMessage(serverAck(), currentUserId);

    expect(ack.status).toBe('accepted');
    expect(ack.seq).toBeUndefined();
  });

  it('keeps the synchronous ACK behaviour when the ACK carries a real seq', () => {
    const pending = pendingMessage();
    const ack = acknowledgedChatMessage(serverAck({ seq: 7 }), currentUserId);

    expect(ack.status).toBe('sent');
    expect(ack.seq).toBe(7);

    const afterAck = confirmSentMessage([conversationWith([pending])], conversationId, pending.id, ack);
    const message = singleMessage(afterAck[0]);
    expect(message.status).toBe('sent');
    expect(message.seq).toBe(7);
  });

  it('backfills seq and status from the own push received after the ACK', () => {
    const pending = pendingMessage();
    const afterAck = confirmSentMessage(
      [conversationWith([pending])],
      conversationId,
      pending.id,
      acknowledgedChatMessage(serverAck({ seq: 0 }), currentUserId),
    );

    const afterPush = upsertLiveServerMessage(afterAck, pushedMessage());
    const message = singleMessage(afterPush[0]);

    expect(message.status).toBe('sent');
    expect(message.seq).toBe(2);
    expect(message.clientMsgId).toBe('web-client-1');
    expect(message.serverMsgId).toBe('srv_async_1');
  });

  it('keeps the authoritative seq when the push arrives before the ACK', () => {
    const pending = pendingMessage();
    const afterPush = upsertLiveServerMessage([conversationWith([pending])], pushedMessage());
    expect(singleMessage(afterPush[0]).seq).toBe(2);
    expect(singleMessage(afterPush[0]).status).toBe('sent');

    // 迟到的 seq=0 ACK 不得把已 sent 的消息降级成 accepted，也不得丢掉 seq。
    const afterLateAck = confirmSentMessage(
      afterPush,
      conversationId,
      pending.id,
      acknowledgedChatMessage(serverAck({ seq: 0 }), currentUserId),
    );
    const message = singleMessage(afterLateAck[0]);
    expect(message.status).toBe('sent');
    expect(message.seq).toBe(2);
  });

  it('deduplicates a push that matches only the serverMsgId of the ACK', () => {
    const pending = pendingMessage();
    const ack = acknowledgedChatMessage(serverAck({ seq: 0, clientMsgId: '' }), currentUserId);
    const afterAck = confirmSentMessage([conversationWith([pending])], conversationId, pending.id, ack);

    const afterPush = upsertLiveServerMessage(afterAck, pushedMessage({ clientMsgId: undefined }));
    expect(singleMessage(afterPush[0]).seq).toBe(2);
    expect(singleMessage(afterPush[0]).status).toBe('sent');
  });

  it('merges a push and the same message pulled later without duplicating it', () => {
    const pushed = upsertLiveServerMessage([conversationWith([])], pushedMessage({ seq: 3 }));
    const pulled = conversationWith([pushedMessage({ seq: 3 })], { maxSeq: 3 });
    const merged = mergeConversation(pushed[0], pulled);

    expect(merged.messages).toHaveLength(1);
    expect(merged.messages[0].seq).toBe(3);
    expect(merged.maxSeq).toBe(3);
  });

  it('sorts seq messages ascending and leaves seq-less placeholders at the end', () => {
    const accepted = pushedMessage({
      id: 'srv_accepted',
      serverMsgId: 'srv_accepted',
      clientMsgId: 'web-accepted',
      seq: undefined,
      status: 'accepted',
    });
    const sending = pendingMessage();
    const ordered = orderedChatMessages([
      pushedMessage({ id: 'srv_2', serverMsgId: 'srv_2', clientMsgId: 'client-2', seq: 2 }),
      accepted,
      pushedMessage({ id: 'srv_1', serverMsgId: 'srv_1', clientMsgId: 'client-1', seq: 1 }),
      sending,
    ]);

    expect(ordered.map((message) => message.id)).toEqual(['srv_1', 'srv_2', 'srv_accepted', 'web-client-1']);
  });

  it('keeps the clientMsgId on a failed send so a retry can reuse it, and lets a push recover it', () => {
    const pending = pendingMessage();
    const failed = updateMessage([conversationWith([pending])], conversationId, pending.id, {
      ...pending,
      status: 'failed',
    });

    expect(singleMessage(failed[0]).status).toBe('failed');
    expect(singleMessage(failed[0]).clientMsgId).toBe('web-client-1');

    const retried = updateMessage(failed, conversationId, pending.id, { ...pending, status: 'sending' });
    expect(singleMessage(retried[0]).status).toBe('sending');
    expect(singleMessage(retried[0]).clientMsgId).toBe('web-client-1');

    const recovered = upsertLiveServerMessage(failed, pushedMessage({ seq: 4 }));
    expect(singleMessage(recovered[0]).status).toBe('sent');
    expect(singleMessage(recovered[0]).seq).toBe(4);
  });
});
