import { describe, expect, it, vi } from 'vitest';
import {
  buildSendMessageRequest,
  contactMatchesQuery,
  createWebMcpTools,
  isSupportedConversationId,
  isWebMcpTab,
  WEBMCP_TABS,
  type WebMcpContact,
  type WebMcpToolContext,
} from './tools';
import type { WebMcpToolDefinition } from '../types/webmcp';

function createContext(): WebMcpToolContext {
  return {
    getState: vi.fn(() => ({
      tab: 'messages' as const,
      user_id: 'hum_test',
      conversation_id: 'single:hum_a:hum_b',
    })),
    switchTab: vi.fn(),
    openConversation: vi.fn(),
    sendMessage: vi.fn(async () => ({
      conversation_id: 'single:hum_a:hum_b',
      message_id: 'msg_1',
      seq: 7,
      deduplicated: false,
    })),
    searchContacts: vi.fn(async (): Promise<WebMcpContact[]> => [
      { user_id: 'hum_b', display_name: 'Bob', email: 'bob@example.test' },
    ]),
  };
}

function findTool(tools: WebMcpToolDefinition[], name: string): WebMcpToolDefinition {
  const definition = tools.find((candidate) => candidate.name === name);
  expect(definition).toBeDefined();
  return definition!;
}

describe('WebMCP tool definitions', () => {
  it('exposes exactly the five safe tools with whitespace-free unique names', () => {
    const tools = createWebMcpTools(createContext());
    const names = tools.map((candidate) => candidate.name);

    expect(names).toEqual([
      'app.get_state',
      'app.switch_tab',
      'app.open_conversation',
      'app.send_message',
      'app.search_contacts',
    ]);
    expect(new Set(names).size).toBe(names.length);
    for (const name of names) {
      expect(name).not.toMatch(/\s/);
    }
    for (const definition of tools) {
      expect(definition.title.length).toBeGreaterThan(0);
      expect(definition.description.length).toBeGreaterThan(0);
      expect(definition.inputSchema.type).toBe('object');
    }
  });

  it('marks only send_message as consequential and non-read-only', () => {
    const tools = createWebMcpTools(createContext());
    const definitions = Object.fromEntries(tools.map((tool) => [tool.name, tool]));

    expect(definitions['app.send_message'].annotations).toEqual({
      consequentialHint: true,
      readOnlyHint: false,
    });
    for (const name of [
      'app.get_state',
      'app.switch_tab',
      'app.open_conversation',
      'app.search_contacts',
    ]) {
      expect(definitions[name].annotations?.readOnlyHint).toBe(true);
      expect(definitions[name].annotations?.consequentialHint).toBeUndefined();
    }
  });

  it('declares JSON Schemas with required fields and the tab enum', () => {
    const tools = createWebMcpTools(createContext());
    const definitions = Object.fromEntries(tools.map((tool) => [tool.name, tool]));

    expect(definitions['app.get_state'].inputSchema).toEqual({
      type: 'object',
      properties: {},
      additionalProperties: false,
    });
    expect(definitions['app.switch_tab'].inputSchema.properties?.tab?.enum).toEqual([
      ...WEBMCP_TABS,
    ]);
    expect(definitions['app.switch_tab'].inputSchema.required).toEqual(['tab']);
    expect(definitions['app.open_conversation'].inputSchema.required).toEqual([
      'conversation_id',
    ]);
    expect(definitions['app.send_message'].inputSchema.required).toEqual([
      'conversation_id',
      'content',
    ]);
    expect(definitions['app.send_message'].inputSchema.properties?.content?.maxLength).toBe(4000);
    expect(definitions['app.search_contacts'].inputSchema.required).toEqual(['query']);
    for (const definition of Object.values(definitions)) {
      expect(definition.inputSchema.additionalProperties).toBe(false);
    }
  });
});

describe('WebMCP tool execution', () => {
  it('app.get_state returns the injected app state', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.get_state');

    expect(definition.execute({})).toEqual({
      tab: 'messages',
      user_id: 'hum_test',
      conversation_id: 'single:hum_a:hum_b',
    });
    expect(context.getState).toHaveBeenCalledTimes(1);
  });

  it('app.switch_tab validates the enum and calls the injected switcher', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.switch_tab');

    expect(definition.execute({ tab: 'contacts' })).toEqual({ tab: 'contacts' });
    expect(context.switchTab).toHaveBeenCalledWith('contacts');

    expect(() => definition.execute({ tab: 'admin' })).toThrow(/tab must be one of/);
    expect(() => definition.execute({})).toThrow(/tab is required/);
    expect(context.switchTab).toHaveBeenCalledTimes(1);
  });

  it('app.open_conversation validates the conversation id format', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.open_conversation');

    expect(definition.execute({ conversation_id: 'group:grp_1' })).toEqual({
      conversation_id: 'group:grp_1',
      opened: true,
    });
    expect(context.openConversation).toHaveBeenCalledWith('group:grp_1');

    expect(() => definition.execute({ conversation_id: 'https://evil.test' })).toThrow(
      /must start with/,
    );
    expect(context.openConversation).toHaveBeenCalledTimes(1);
  });

  it('app.send_message forwards trimmed ids, preserves content and calls the message API', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.send_message');

    await expect(
      definition.execute({ conversation_id: '  single:hum_a:hum_b  ', content: ' hello ' }),
    ).resolves.toEqual({
      conversation_id: 'single:hum_a:hum_b',
      message_id: 'msg_1',
      seq: 7,
      deduplicated: false,
    });
    expect(context.sendMessage).toHaveBeenCalledWith({
      conversationId: 'single:hum_a:hum_b',
      content: ' hello ',
    });

    expect(() => definition.execute({ conversation_id: 'single:a:b', content: '   ' })).toThrow(
      /content is required/,
    );
    expect(() => definition.execute({ conversation_id: 'single:a:b' })).toThrow(
      /content is required/,
    );
    expect(() => definition.execute({ content: 'hi' })).toThrow(/conversation_id is required/);
    expect(() =>
      definition.execute({ conversation_id: 'single:a:b', content: 'x'.repeat(4001) }),
    ).toThrow(/content must be at most 4000 characters/);
  });

  it('app.send_message passes the execution signal through to the context', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.send_message');
    const controller = new AbortController();

    await definition.execute(
      { conversation_id: 'group:grp_1', content: 'hi' },
      { signal: controller.signal },
    );

    expect(context.sendMessage).toHaveBeenCalledWith({
      conversationId: 'group:grp_1',
      content: 'hi',
      signal: controller.signal,
    });
  });

  it('app.search_contacts trims the query and reports the matches', async () => {
    const context = createContext();
    const definition = findTool(createWebMcpTools(context), 'app.search_contacts');

    await expect(definition.execute({ query: '  bob  ' })).resolves.toEqual({
      query: 'bob',
      count: 1,
      matches: [{ user_id: 'hum_b', display_name: 'Bob', email: 'bob@example.test' }],
    });
    expect(context.searchContacts).toHaveBeenCalledWith('bob');

    expect(() => definition.execute({ query: '   ' })).toThrow(/query is required/);
    expect(() => definition.execute({ query: 'x'.repeat(201) })).toThrow(
      /query must be at most 200 characters/,
    );
  });

  it('rejects non-object input for every tool', () => {
    for (const definition of createWebMcpTools(createContext())) {
      expect(() => definition.execute(null)).toThrow(/input must be an object/);
      expect(() => definition.execute('nope')).toThrow(/input must be an object/);
      expect(() => definition.execute([])).toThrow(/input must be an object/);
    }
  });
});

describe('conversation id helpers', () => {
  it('recognises the three conversation id families and the primary tabs', () => {
    expect(isSupportedConversationId('single:hum_a:hum_b')).toBe(true);
    expect(isSupportedConversationId('draft-single:hum_b')).toBe(true);
    expect(isSupportedConversationId('group:grp_1')).toBe(true);
    expect(isSupportedConversationId('hum_b')).toBe(false);
    expect(isSupportedConversationId('https://evil.test')).toBe(false);

    expect(isWebMcpTab('messages')).toBe(true);
    expect(isWebMcpTab('me')).toBe(true);
    expect(isWebMcpTab('admin')).toBe(false);
  });

  it('builds a single-chat request by inferring the peer from conversation id', () => {
    expect(
      buildSendMessageRequest({
        conversationId: 'single:hum_a:hum_b',
        currentUserId: 'hum_a',
        content: 'hello',
        clientMsgId: 'client-1',
      }),
    ).toEqual({
      receiverId: 'hum_b',
      chatType: 'single',
      clientMsgId: 'client-1',
      contentType: 'text',
      content: 'hello',
    });

    expect(
      buildSendMessageRequest({
        conversationId: 'draft-single:hum_b',
        currentUserId: 'hum_a',
        content: 'hello',
      }),
    ).toMatchObject({ receiverId: 'hum_b', chatType: 'single' });
  });

  it('builds a group request from a group conversation id', () => {
    expect(
      buildSendMessageRequest({
        conversationId: 'group:grp_1',
        currentUserId: 'hum_a',
        content: 'hello',
        clientMsgId: 'client-2',
      }),
    ).toEqual({
      groupId: 'grp_1',
      chatType: 'group',
      clientMsgId: 'client-2',
      contentType: 'text',
      content: 'hello',
    });
  });

  it('generates a webmcp-prefixed client message id by default', () => {
    const request = buildSendMessageRequest({
      conversationId: 'single:hum_a:hum_b',
      currentUserId: 'hum_a',
      content: 'hello',
    });
    expect(request.clientMsgId).toMatch(/^webmcp-\d+-[a-z0-9]+$/);
  });

  it('rejects unsupported ids, empty content and unidentifiable peers', () => {
    expect(() =>
      buildSendMessageRequest({
        conversationId: 'hum_b',
        currentUserId: 'hum_a',
        content: 'hello',
      }),
    ).toThrow(/must start with/);
    expect(() =>
      buildSendMessageRequest({
        conversationId: 'single:hum_a:hum_b',
        currentUserId: 'hum_a',
        content: '   ',
      }),
    ).toThrow(/content must not be empty/);
    expect(() =>
      buildSendMessageRequest({
        conversationId: 'single:hum_a',
        currentUserId: 'hum_a',
        content: 'hello',
      }),
    ).toThrow(/does not identify a peer/);
    expect(() =>
      buildSendMessageRequest({
        conversationId: 'group:',
        currentUserId: 'hum_a',
        content: 'hello',
      }),
    ).toThrow(/does not contain a group id/);
  });
});

describe('contactMatchesQuery', () => {
  const profile = {
    user_id: 'hum_b',
    display_name: 'Bob Chen',
    email: 'bob@example.test',
  };

  it('matches display name, email and public id case-insensitively', () => {
    expect(contactMatchesQuery(profile, 'bob')).toBe(true);
    expect(contactMatchesQuery(profile, 'CHEN')).toBe(true);
    expect(contactMatchesQuery(profile, 'EXAMPLE.TEST')).toBe(true);
    expect(contactMatchesQuery(profile, 'hum_b')).toBe(true);
    expect(contactMatchesQuery(profile, 'alice')).toBe(false);
  });

  it('never matches an empty or whitespace-only query', () => {
    expect(contactMatchesQuery(profile, '')).toBe(false);
    expect(contactMatchesQuery(profile, '   ')).toBe(false);
  });
});
