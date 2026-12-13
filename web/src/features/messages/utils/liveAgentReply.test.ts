import { describe, expect, it } from 'vitest';
import type { Conversation } from '../../../models/messages';
import type { WebSocketServerEvent } from '../../../api/websocketClient';
import {
  conversationBelongsToCurrentUser,
  serverMessageToChatMessage,
  webSocketEventToServerMessage,
} from './serverMessageParser';
import { upsertLiveServerMessage } from './conversationReducers';

// Public ids as the server sends them. A single-chat public conversation id is
// `single:<smaller public id>:<larger public id>`; `agt_` sorts before `hum_`,
// so the agent is the FIRST component for every human↔agent conversation.
const currentUserId = 'hum_1YQ4DwPUoFzr9DNiyKk71P';
const agentId = 'agt_38OJVllDgu5zU3i9QOmjYO';
const conversationId = `single:${agentId}:${currentUserId}`;

function openEchoConversation(): Conversation {
  return {
    id: conversationId,
    title: 'Echo',
    avatar: 'E',
    preview: 'hi',
    time: '',
    unread: 0,
    maxSeq: 3,
    hasReadSeq: 3,
    color: 'blue',
    chatType: 'single',
    receiverId: agentId,
    messages: [
      {
        id: 'srv_human_3',
        conversationId,
        serverMsgId: 'srv_human_3',
        seq: 3,
        senderId: currentUserId,
        receiverId: agentId,
        chatType: 'single',
        contentType: 'text',
        content: 'hi',
        messageOrigin: 'human',
        sendTime: 1777464235604,
        direction: 'outgoing',
        status: 'sent',
      },
    ],
  };
}

// Exactly the frame msg-gateway writes for an agent reply: snake_case delivery
// payload, message_origin=ai, agent_run_id set, sender is the agent account.
function agentReplyFrame(overrides: Record<string, unknown> = {}): WebSocketServerEvent {
  return {
    type: 'message_received',
    data: {
      server_msg_id: 'msg_6B7AL0yqRvkciql7QI70wk',
      client_msg_id: `run-run_ef19386d976d4b35bc18372c279d145f`,
      conversation_id: conversationId,
      seq: 4,
      sender_id: agentId,
      receiver_id: currentUserId,
      chat_type: 'single',
      content_type: 'text',
      content: JSON.stringify({ text: '你好呀！我是 Echo 😊' }),
      message_origin: 'ai',
      agent_account_id: agentId,
      trigger_server_msg_id: 'msg_3tBjunnW9L8YxXMVx0MasU',
      agent_run_id: 'run_ef19386d976d4b35bc18372c279d145f',
      allow_recursive_trigger: false,
      send_time: 1777464236326,
      created_at: 1777464236326,
      ...overrides,
    },
  };
}

describe('agent reply arrives over the live WS channel (no refresh)', () => {
  it('parses the AI delivery frame into an incoming AI chat message', () => {
    const serverMessage = webSocketEventToServerMessage(agentReplyFrame());
    expect(serverMessage).not.toBeNull();

    // The event must not be rejected by the current-user guard: the receiver is
    // the signed-in human, not the agent.
    expect(conversationBelongsToCurrentUser(serverMessage!, currentUserId)).toBe(true);

    const message = serverMessageToChatMessage(serverMessage!, currentUserId);
    expect(message.direction).toBe('incoming');
    expect(message.messageOrigin).toBe('ai');
    expect(message.agentAccountId).toBe(agentId);
    expect(message.agentRunId).toBe('run_ef19386d976d4b35bc18372c279d145f');
    expect(message.seq).toBe(4);
    expect(message.content).toBe('你好呀！我是 Echo 😊');
  });

  it('inserts the reply into the conversation that is already open', () => {
    const message = serverMessageToChatMessage(webSocketEventToServerMessage(agentReplyFrame())!, currentUserId);

    const next = upsertLiveServerMessage([openEchoConversation()], message);

    // One conversation, updated in place: the open thread now shows seq 4
    // without re-opening it or pulling history.
    expect(next).toHaveLength(1);
    expect(next[0].id).toBe(conversationId);
    expect(next[0].messages.map((item) => item.seq)).toEqual([3, 4]);
    expect(next[0].messages[1].direction).toBe('incoming');
    expect(next[0].messages[1].messageOrigin).toBe('ai');
    expect(next[0].maxSeq).toBe(4);
    expect(next[0].preview).toBe('你好呀！我是 Echo 😊');
  });

  it('matches by conversation id even when the thread is not the selected one', () => {
    const other: Conversation = {
      ...openEchoConversation(),
      id: 'single:hum_other:hum_peer',
      receiverId: 'hum_peer',
      messages: [],
    };
    const message = serverMessageToChatMessage(webSocketEventToServerMessage(agentReplyFrame())!, currentUserId);

    const next = upsertLiveServerMessage([other, openEchoConversation()], message);

    expect(next).toHaveLength(2);
    expect(next[0].messages).toHaveLength(0);
    expect(next[1].messages.map((item) => item.seq)).toEqual([3, 4]);
  });
});
