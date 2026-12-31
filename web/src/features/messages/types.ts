import type { MessageApi } from '../../api/messages';
import type { PairedAgentApi } from '../../api/agents';
import type { ContactsApi, Friendship } from '../../api/contacts';
import type { Group, GroupsApi } from '../../api/groups';
import type { MediaApi } from '../../api/media';
import type { WebSocketFactory } from '../../api/websocketClient';
import type { UserApi, UserProfile } from '../../api/user';
import type { MessageContentType } from '../../models/messages';

export type MessagesPageProps = {
  currentUserId: string;
  messageApi?: MessageApi;
  /** Main-site owned-Agent lookup (GET /me/paired-agent, legacy path name). */
  pairedAgentApi?: PairedAgentApi;
  agentMessageApi?: MessageApi;
  mediaApi?: MediaApi;
  downloadMedia?: MediaDownloadHandler;
  contactsApi?: ContactsApi;
  groupsApi?: GroupsApi;
  userApi?: UserApi;
  webSocketUrl?: string;
  webSocketToken?: string;
  webSocketFactory?: WebSocketFactory;
  onAuthFailure?: (failure: unknown) => void;
  startChatSignal?: number;
  pendingChatProfile?: UserProfile | null;
  pendingGroup?: Group | null;
  onPendingChatConsumed?: () => void;
  onPendingGroupConsumed?: () => void;
  /** External (WebMCP) request to open an existing conversation by id. */
  pendingConversationId?: string | null;
  onPendingConversationConsumed?: () => void;
  /** Reports the visible conversation so app-level tools can read current state. */
  onConversationChange?: (conversationId: string | null) => void;
};

export type AttachmentKind = 'image' | 'file';

export type PendingMessageInput = {
  contentType: MessageContentType;
  content: string;
};

// MentionTarget 是群聊 @ 选中的成员（发送 `at` 消息时用）：userId 决定唤醒，displayName 供展示。
export type MentionTarget = {
  userId: string;
  displayName: string;
};

export type ImageDimensions = {
  width: number;
  height: number;
};

export type MediaDownloadHandler = (downloadUrl: string, filename: string) => void;

export type ImageMessagePayload = {
  mediaId?: string;
  filename?: string;
  width?: number;
  height?: number;
  sizeBytes?: number;
  contentType?: string;
};

export type FileMessagePayload = {
  mediaId?: string;
  filename?: string;
  sizeBytes?: number;
  contentType?: string;
};

export const IMAGE_MAX_BYTES = 15 * 1024 * 1024;
export const FILE_MAX_BYTES = 20 * 1024 * 1024;
export const FALLBACK_CONTENT_TYPE = 'application/octet-stream';
export const allowedImageMimeTypes = new Set(['image/jpeg', 'image/png', 'image/webp', 'image/gif']);


// Re-export API types used across sub-modules
export type { Friendship, Group, UserProfile };
