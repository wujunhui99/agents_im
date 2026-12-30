export type ChatType = 'single' | 'group';
export type MessageContentType = 'text' | 'image' | 'file' | 'at';
/**
 * 发送状态机（issue #704 异步写）：
 *
 * | 状态     | 含义                                                         |
 * |----------|--------------------------------------------------------------|
 * | sending  | 已在本地插入占位，HTTP 发送请求尚未返回                       |
 * | accepted | 服务端已受理（ACK 到达），但还没拿到权威 seq（ACK seq=0/缺失） |
 * | sent     | 已拿到权威 seq（同步 ACK，或异步模式的 WS 推送/pull 回填）     |
 * | failed   | 发送失败；保留 clientMsgId，可用同一个 id 重试                 |
 *
 * `accepted` 只表示"服务端收下了"，不参与已读/排序水位；它仍然可以继续发送
 * 下一条消息（不阻塞输入），但气泡和预览要保持占位语义，直到 seq 回填。
 */
export type MessageStatus = 'sending' | 'accepted' | 'sent' | 'failed';
export type MessageDirection = 'incoming' | 'outgoing';
export type ConversationAccent = 'green' | 'blue' | 'purple' | 'orange' | 'gray';
export type MessageOrigin = 'human' | 'ai' | 'system';
/** Server messages without an explicit origin must not be treated as human. */
export type ChatMessageOrigin = MessageOrigin | 'unknown';

export type ChatMessage = {
  id: string;
  conversationId: string;
  clientMsgId?: string;
  serverMsgId?: string;
  seq?: number;
  senderId: string;
  senderDisplayName?: string;
  receiverId?: string;
  groupId?: string;
  chatType: ChatType;
  contentType: MessageContentType;
  content: string;
  messageOrigin: ChatMessageOrigin;
  agentAccountId?: string;
  triggerServerMsgId?: string;
  agentRunId?: string;
  allowRecursiveTrigger?: boolean;
  mediaUrl?: string;
  mediaUrlExpiresAt?: number;
  sendTime: number;
  createdAt?: number;
  direction: MessageDirection;
  status: MessageStatus;
};

export type Conversation = {
  id: string;
  title: string;
  avatar: string;
  avatarUrl?: string;
  preview: string;
  previewOrigin?: ChatMessageOrigin;
  time: string;
  /** Timestamp used to render the locale-aware relative time. */
  lastMessageAt?: number;
  unread: number;
  maxSeq?: number;
  hasReadSeq?: number;
  color: ConversationAccent;
  chatType: ChatType;
  receiverId?: string;
  groupId?: string;
  groupMemberDisplayNames?: Record<string, string>;
  messages: ChatMessage[];
};
