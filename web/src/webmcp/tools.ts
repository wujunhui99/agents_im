import type { SendMessageRequest } from '../api/messages';
import { inferPeerId } from '../features/messages/utils/conversationUtils';
import type {
  WebMcpJsonSchema,
  WebMcpToolAnnotations,
  WebMcpToolDefinition,
} from '../types/webmcp';

/**
 * WebMCP tools exposed to browser agents.
 *
 * Design constraints:
 * - Every tool reuses an injected app context. There is no global singleton
 *   and no direct DOM manipulation from this module.
 * - Only read-only navigation and one explicitly consequential action (send a
 *   text message) are exposed. Delete / payment / admin operations are out of
 *   scope by design.
 * - Schemas are plain JSON Schema objects (Chrome validates them).
 */

export const WEBMCP_TABS = ['messages', 'contacts', 'organizations', 'discover', 'me'] as const;
export type WebMcpTab = (typeof WEBMCP_TABS)[number];

export type WebMcpAppState = {
  tab: WebMcpTab;
  /** Signed-in user's public id (hum_... after the public-id migration). */
  user_id: string;
  /** Currently open conversation id, or null when the list is shown. */
  conversation_id: string | null;
};

export type WebMcpContact = {
  user_id: string;
  display_name: string;
  email?: string;
  account_type?: string;
};

/** Minimal profile shape needed to match a contact search query. */
export type WebMcpContactProfile = {
  user_id: string;
  display_name?: string;
  name?: string;
  email?: string;
};

/**
 * Case-insensitive match used by `app.search_contacts`. Kept as a pure helper
 * so the matching rule is covered without mounting the app.
 */
export function contactMatchesQuery(profile: WebMcpContactProfile, query: string): boolean {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) {
    return false;
  }
  return [profile.display_name, profile.name, profile.email, profile.user_id].some(
    (value) => typeof value === 'string' && value.toLocaleLowerCase().includes(needle),
  );
}

export type WebMcpSendMessageInput = {
  conversationId: string;
  content: string;
  signal?: AbortSignal;
};

export type WebMcpSendMessageResult = {
  conversation_id: string;
  message_id: string;
  seq: number | null;
  deduplicated: boolean;
};

export type WebMcpToolContext = {
  getState: () => WebMcpAppState;
  switchTab: (tab: WebMcpTab) => void;
  openConversation: (conversationId: string) => void;
  sendMessage: (input: WebMcpSendMessageInput) => Promise<WebMcpSendMessageResult>;
  searchContacts: (query: string) => Promise<WebMcpContact[]>;
};

const GET_STATE_SCHEMA: WebMcpJsonSchema = {
  type: 'object',
  properties: {},
  additionalProperties: false,
};

const SWITCH_TAB_SCHEMA: WebMcpJsonSchema = {
  type: 'object',
  properties: {
    tab: {
      type: 'string',
      enum: WEBMCP_TABS,
      description: 'Primary tab to activate.',
    },
  },
  required: ['tab'],
  additionalProperties: false,
};

const OPEN_CONVERSATION_SCHEMA: WebMcpJsonSchema = {
  type: 'object',
  properties: {
    conversation_id: {
      type: 'string',
      minLength: 1,
      description:
        "Existing conversation id, e.g. 'single:<user-a>:<user-b>', 'draft-single:<user-id>' or 'group:<group-id>'.",
    },
  },
  required: ['conversation_id'],
  additionalProperties: false,
};

const SEND_MESSAGE_SCHEMA: WebMcpJsonSchema = {
  type: 'object',
  properties: {
    conversation_id: {
      type: 'string',
      minLength: 1,
      description:
        "Existing conversation id, e.g. 'single:<user-a>:<user-b>' or 'group:<group-id>'.",
    },
    content: {
      type: 'string',
      minLength: 1,
      maxLength: 4000,
      description: 'Plain text content. Attachments are not supported by this tool.',
    },
  },
  required: ['conversation_id', 'content'],
  additionalProperties: false,
};

const SEARCH_CONTACTS_SCHEMA: WebMcpJsonSchema = {
  type: 'object',
  properties: {
    query: {
      type: 'string',
      minLength: 1,
      maxLength: 200,
      description: 'Case-insensitive text matched against name, email and public id.',
    },
  },
  required: ['query'],
  additionalProperties: false,
};

const READ_ONLY_ANNOTATIONS: WebMcpToolAnnotations = { readOnlyHint: true };

export function createWebMcpTools(context: WebMcpToolContext): WebMcpToolDefinition[] {
  return [
    {
      name: 'app.get_state',
      title: 'Get app state',
      description:
        "Read-only. Returns the active tab, the signed-in user's public id, and the currently open conversation id. " +
        'This tool is only registered when WebMCP is explicitly enabled for testing.',
      inputSchema: GET_STATE_SCHEMA,
      annotations: READ_ONLY_ANNOTATIONS,
      execute: (input) => {
        if (input !== undefined) {
          readInputObject(input);
        }
        return context.getState();
      },
    },
    {
      name: 'app.switch_tab',
      title: 'Switch primary tab',
      description:
        'Navigate to one of the five primary tabs (messages, contacts, organizations, discover, me). ' +
        'Read-only with respect to server data: it only changes client-side navigation.',
      inputSchema: SWITCH_TAB_SCHEMA,
      annotations: READ_ONLY_ANNOTATIONS,
      execute: (input) => {
        const record = readInputObject(input);
        const tab = readRequiredString(record, 'tab');
        if (!isWebMcpTab(tab)) {
          throw new Error(`tab must be one of: ${WEBMCP_TABS.join(', ')}`);
        }
        context.switchTab(tab);
        return { tab };
      },
    },
    {
      name: 'app.open_conversation',
      title: 'Open conversation',
      description:
        'Open an existing conversation in the Messages tab. Read-only navigation: it does not send or modify anything. ' +
        "conversation_id must start with 'single:', 'draft-single:' or 'group:'; unknown ids leave the conversation list open.",
      inputSchema: OPEN_CONVERSATION_SCHEMA,
      annotations: READ_ONLY_ANNOTATIONS,
      execute: (input) => {
        const record = readInputObject(input);
        const conversationId = readRequiredString(record, 'conversation_id');
        if (!isSupportedConversationId(conversationId)) {
          throw new Error(
            "conversation_id must start with 'single:', 'draft-single:' or 'group:'",
          );
        }
        context.openConversation(conversationId);
        return { conversation_id: conversationId, opened: true };
      },
    },
    {
      name: 'app.send_message',
      title: 'Send message',
      description:
        "Send one plain-text message to an existing conversation through the app's normal message API. " +
        'This is consequential: the message is delivered immediately and cannot be unsent. ' +
        'Attachments, nonexistent conversations, and unauthenticated sessions are rejected by the API. ' +
        'Confirm with the user before calling this tool.',
      inputSchema: SEND_MESSAGE_SCHEMA,
      annotations: { consequentialHint: true, readOnlyHint: false },
      execute: (input, options) => {
        const record = readInputObject(input);
        const conversationId = readRequiredString(record, 'conversation_id');
        const content = readMessageContent(record);
        return context.sendMessage({
          conversationId,
          content,
          ...(options?.signal ? { signal: options.signal } : {}),
        });
      },
    },
    {
      name: 'app.search_contacts',
      title: 'Search contacts',
      description:
        "Read-only. Search the signed-in user's accepted friends by display name, name, email or public id. " +
        'Returns at most 20 matches. It does not search the global user directory and never sends friend requests.',
      inputSchema: SEARCH_CONTACTS_SCHEMA,
      annotations: READ_ONLY_ANNOTATIONS,
      execute: (input) => {
        const record = readInputObject(input);
        const query = readRequiredString(record, 'query', 200);
        return context.searchContacts(query).then((matches) => ({
          query,
          count: matches.length,
          matches,
        }));
      },
    },
  ];
}

export function isWebMcpTab(value: string): value is WebMcpTab {
  return (WEBMCP_TABS as readonly string[]).includes(value);
}

/**
 * Conversation ids are the app's existing routing keys, not an invented tool
 * format: `single:<a>:<b>` (server), `draft-single:<peer>` (local draft) and
 * `group:<group-id>`.
 */
export function isSupportedConversationId(conversationId: string): boolean {
  return (
    conversationId.startsWith('single:') ||
    conversationId.startsWith('draft-single:') ||
    conversationId.startsWith('group:')
  );
}

/**
 * Resolve a tool-level `conversation_id` into the same SendMessageRequest the
 * MessagesPage builds. This keeps message delivery on the existing API client
 * and auth path instead of adding a WebMCP-only endpoint.
 */
export function buildSendMessageRequest(input: {
  conversationId: string;
  currentUserId: string;
  content: string;
  clientMsgId?: string;
}): SendMessageRequest {
  const conversationId = input.conversationId.trim();
  if (!conversationId) {
    throw new Error('conversation_id is required');
  }
  if (!isSupportedConversationId(conversationId)) {
    throw new Error("conversation_id must start with 'single:', 'draft-single:' or 'group:'");
  }
  if (!input.content.trim()) {
    throw new Error('content must not be empty');
  }

  const clientMsgId =
    input.clientMsgId ?? `webmcp-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;

  if (conversationId.startsWith('group:')) {
    const groupId = conversationId.slice('group:'.length);
    if (!groupId) {
      throw new Error('conversation_id does not contain a group id');
    }
    return {
      groupId,
      chatType: 'group',
      clientMsgId,
      contentType: 'text',
      content: input.content,
    };
  }

  const receiverId = conversationId.startsWith('draft-single:')
    ? conversationId.slice('draft-single:'.length)
    : inferPeerId(conversationId, input.currentUserId);

  if (!receiverId) {
    throw new Error('conversation_id does not identify a peer');
  }

  return {
    receiverId,
    chatType: 'single',
    clientMsgId,
    contentType: 'text',
    content: input.content,
  };
}

function readInputObject(input: unknown): Record<string, unknown> {
  if (!input || typeof input !== 'object' || Array.isArray(input)) {
    throw new Error('input must be an object');
  }
  return input as Record<string, unknown>;
}

function readRequiredString(
  input: Record<string, unknown>,
  key: string,
  maxLength?: number,
): string {
  const value = input[key];
  if (typeof value !== 'string' || !value.trim()) {
    throw new Error(`${key} is required`);
  }
  const trimmed = value.trim();
  if (maxLength !== undefined && trimmed.length > maxLength) {
    throw new Error(`${key} must be at most ${maxLength} characters`);
  }
  return trimmed;
}

function readMessageContent(input: Record<string, unknown>): string {
  const value = input.content;
  if (typeof value !== 'string' || !value.trim()) {
    throw new Error('content is required');
  }
  if (value.length > 4000) {
    throw new Error('content must be at most 4000 characters');
  }
  return value;
}
