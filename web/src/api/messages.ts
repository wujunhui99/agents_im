import { createApiClient, type ApiClient } from './client';
import type { ChatType, MessageContentType, MessageOrigin } from '../models/messages';

export type ServerMessage = {
  serverMsgId: string;
  clientMsgId: string;
  conversationId: string;
  /**
   * 权威会话序号。同步写模式下 ACK/pull/push 都带真实 seq（>0）；异步写模式
   * （issue #704）下发送 ACK 可能是 `0` 或直接缺失，真实 seq 之后由 WS
   * `message_received` 推送（发送者也会收到自己的消息）或 pull 回填。
   * `0`/缺失都不代表权威 seq，不能用于已读比较或排序水位。
   */
  seq?: number;
  senderId: string;
  receiverId?: string;
  groupId?: string;
  chatType: ChatType;
  contentType: MessageContentType;
  content: string;
  messageOrigin?: MessageOrigin;
  agentAccountId?: string;
  triggerServerMsgId?: string;
  agentRunId?: string;
  allowRecursiveTrigger?: boolean;
  mediaUrl?: string;
  mediaUrlExpiresAt?: number;
  sendTime: number;
  createdAt: number;
};

export type SendMessageRequest =
  | {
      receiverId: string;
      chatType: 'single';
      clientMsgId: string;
      contentType: MessageContentType;
      content: string;
    }
  | {
      groupId: string;
      chatType: 'group';
      clientMsgId: string;
      contentType: MessageContentType;
      content: string;
    };

export type SendMessageResponse = {
  message: ServerMessage;
  deduplicated: boolean;
};

export type ConversationSeqState = {
  conversationId: string;
  maxSeq: number;
  hasReadSeq?: number;
  unreadCount?: number;
  maxSeqTime?: number;
  lastMessage?: ServerMessage;
};

export type ConversationSeqsResponse = {
  states?: ConversationSeqState[];
  conversations?: ConversationSeqState[];
  seqs?: ConversationSeqState[];
};

export type PullMessagesRequest = {
  fromSeq: number;
  toSeq?: number;
  limit?: number;
  order?: 'asc' | 'desc';
};

export type PullMessagesResponse = {
  conversationId: string;
  messages: ServerMessage[];
  hasMore?: boolean;
  nextSeq?: number;
};

export type MarkReadRequest = {
  hasReadSeq: number;
};

export type MarkReadResponse = {
  conversationId?: string;
  hasReadSeq?: number;
};

export type MessageApi = {
  sendMessage: (request: SendMessageRequest) => Promise<SendMessageResponse>;
  getConversationSeqs: (conversationIds: string[]) => Promise<ConversationSeqsResponse>;
  pullMessages: (conversationId: string, request: PullMessagesRequest) => Promise<PullMessagesResponse>;
  markRead: (conversationId: string, request: MarkReadRequest) => Promise<MarkReadResponse>;
};

export function createMessageApi(api: ApiClient = createApiClient()): MessageApi {
  return {
    sendMessage(request) {
      return api.post<SendMessageResponse>('/c/messages', request);
    },
    getConversationSeqs(conversationIds) {
      const params = new URLSearchParams();
      params.set('conversationIds', conversationIds.join(','));
      return api.get<ConversationSeqsResponse>(`/c/messages/conversations/seqs?${params.toString()}`);
    },
    pullMessages(conversationId, request) {
      const params = new URLSearchParams();
      params.set('fromSeq', String(request.fromSeq));
      params.set('limit', String(request.limit ?? 50));
      params.set('order', request.order ?? 'asc');
      if (request.toSeq !== undefined) {
        params.set('toSeq', String(request.toSeq));
      }
      return api.get<PullMessagesResponse>(`/c/messages/conversations/${encodeURIComponent(conversationId)}/messages?${params.toString()}`);
    },
    markRead(conversationId, request) {
      return api.post<MarkReadResponse>(`/c/messages/conversations/${encodeURIComponent(conversationId)}/read`, request);
    },
  };
}

const defaultMessageApi = createMessageApi();

export function sendMessage(request: SendMessageRequest) {
  return defaultMessageApi.sendMessage(request);
}

export function getConversationSeqs(conversationIds: string[]) {
  return defaultMessageApi.getConversationSeqs(conversationIds);
}

export function pullMessages(conversationId: string, request: PullMessagesRequest) {
  return defaultMessageApi.pullMessages(conversationId, request);
}

export function markRead(conversationId: string, request: MarkReadRequest) {
  return defaultMessageApi.markRead(conversationId, request);
}
