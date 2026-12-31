import { act, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {} from 'vitest/jsdom';
import App from './App';
import { AUTH_STORAGE_KEY, type AuthSession } from './auth/session';
import type { WebMcpModelContext, WebMcpToolDefinition } from './types/webmcp';

type FakeModelContext = {
  modelContext: WebMcpModelContext;
  registered: Map<string, WebMcpToolDefinition>;
  registerTool: ReturnType<typeof vi.fn>;
  unregisterTool: ReturnType<typeof vi.fn>;
};

function createFakeModelContext(): FakeModelContext {
  const registered = new Map<string, WebMcpToolDefinition>();
  const registerTool = vi.fn((tool: WebMcpToolDefinition) => {
    registered.set(tool.name, tool);
    return Promise.resolve();
  });
  const unregisterTool = vi.fn((name: string) => {
    registered.delete(name);
  });
  return {
    modelContext: { registerTool, unregisterTool },
    registered,
    registerTool,
    unregisterTool,
  };
}

function installDocumentModelContext(modelContext: WebMcpModelContext) {
  Object.defineProperty(document, 'modelContext', { configurable: true, value: modelContext });
}

function storeSession() {
  const session: AuthSession = {
    token: 'test-token',
    user: {
      userId: '1001',
      email: 'alice@example.test',
      displayName: 'Alice Chen',
      gender: 'female',
      birth_date: '1996-05-02',
      region: 'Shanghai',
    },
  };
  localStorage.setItem(AUTH_STORAGE_KEY, JSON.stringify(session));
}

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function ok(data: unknown) {
  return jsonResponse({ code: 'OK', message: 'ok', data });
}

function pathOf(input: RequestInfo | URL) {
  if (typeof input === 'string') return input;
  if (input instanceof URL) return `${input.pathname}${input.search}`;
  return input.url;
}

function toolNamed(fake: FakeModelContext, name: string): WebMcpToolDefinition {
  const tool = fake.registered.get(name);
  expect(tool).toBeDefined();
  return tool!;
}

function createFetchMock() {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = pathOf(input);
    const method = init?.method ?? 'GET';
    if (path.startsWith('/c/messages/conversations/seqs')) {
      return ok({
        states: [
          {
            conversationId: 'single:1001:2002',
            maxSeq: 3,
            hasReadSeq: 3,
            unreadCount: 0,
            maxSeqTime: 1777464300000,
          },
        ],
      });
    }
    if (method === 'GET' && path.startsWith('/c/messages/conversations/')) {
      return ok({
        conversationId: 'single:1001:2002',
        messages: [],
        hasMore: false,
        nextSeq: 3,
      });
    }
    if (path === '/c/social/friends') {
      return ok({
        friends: [
          {
            user_id: '1001',
            friend_id: '2002',
            status: 'accepted',
            is_friend: true,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
            friend: {
              user_id: '2002',
              display_name: 'Bob Chen',
              email: 'bob@example.test',
              account_type: 'user',
            },
          },
          {
            user_id: '1001',
            friend_id: '3003',
            status: 'pending',
            is_friend: false,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
            friend: { user_id: '3003', display_name: 'Pending Person' },
          },
        ],
      });
    }
    if (method === 'POST' && path === '/c/messages') {
      return ok({
        message: {
          serverMsgId: 'srv-webmcp-1',
          clientMsgId: 'webmcp-test',
          conversationId: 'single:1001:2002',
          seq: 4,
          senderId: '1001',
          receiverId: '2002',
          groupId: '',
          chatType: 'single',
          contentType: 'text',
          content: 'hello from webmcp',
          sendTime: 1777464400000,
          createdAt: 1777464400000,
        },
        deduplicated: false,
      });
    }
    return ok({});
  });
}

let fetchMock: ReturnType<typeof createFetchMock>;

beforeEach(() => {
  localStorage.clear();
  storeSession();
  fetchMock = createFetchMock();
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  localStorage.clear();
  Reflect.deleteProperty(document, 'modelContext');
  jsdom.reconfigure({ url: 'http://localhost:3000/' });
});

describe('App WebMCP wiring', () => {
  it('does not register tools by default', async () => {
    const fake = createFakeModelContext();
    installDocumentModelContext(fake.modelContext);

    render(<App webSocketUrl="" />);

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(fake.registerTool).not.toHaveBeenCalled();
  });

  it('registers for ?webmcp=test, serves live state and cleans up on unmount', async () => {
    jsdom.reconfigure({ url: 'http://localhost:3000/?webmcp=test' });
    const fake = createFakeModelContext();
    installDocumentModelContext(fake.modelContext);

    const view = render(<App webSocketUrl="" />);

    await waitFor(() => expect(fake.registerTool).toHaveBeenCalledTimes(5));
    expect([...fake.registered.keys()]).toEqual([
      'app.get_state',
      'app.switch_tab',
      'app.open_conversation',
      'app.send_message',
      'app.search_contacts',
    ]);

    const getState = toolNamed(fake, 'app.get_state');
    expect(getState.execute({})).toEqual({
      tab: 'messages',
      user_id: '1001',
      conversation_id: null,
    });

    const switchTab = toolNamed(fake, 'app.switch_tab');
    await act(async () => {
      await switchTab.execute({ tab: 'contacts' });
    });
    expect(getState.execute({})).toMatchObject({ tab: 'contacts' });

    // Wait for the messages list to load before opening an existing chat.
    await screen.findByText('暂无消息');
    const openConversation = toolNamed(fake, 'app.open_conversation');
    await act(async () => {
      await openConversation.execute({ conversation_id: 'single:1001:2002' });
    });
    await waitFor(() => {
      expect(getState.execute({})).toMatchObject({ conversation_id: 'single:1001:2002' });
    });
    expect(await screen.findByRole('textbox', { name: '输入消息' })).toBeInTheDocument();

    const sendMessage = toolNamed(fake, 'app.send_message');
    await act(async () => {
      await sendMessage.execute({
        conversation_id: 'single:1001:2002',
        content: 'hello from webmcp',
      });
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/c/messages',
      expect.objectContaining({
        method: 'POST',
        body: expect.stringContaining('hello from webmcp'),
      }),
    );

    const searchContacts = toolNamed(fake, 'app.search_contacts');
    await expect(searchContacts.execute({ query: 'bob' })).resolves.toMatchObject({
      query: 'bob',
      count: 1,
      matches: [
        {
          user_id: '2002',
          display_name: 'Bob Chen',
          email: 'bob@example.test',
          account_type: 'user',
        },
      ],
    });

    view.unmount();
    expect(fake.unregisterTool).toHaveBeenCalledTimes(5);
    expect(fake.registered.size).toBe(0);
  });

  it('registers when VITE_WEBMCP_ENABLED=true', async () => {
    vi.stubEnv('VITE_WEBMCP_ENABLED', 'true');
    const fake = createFakeModelContext();
    installDocumentModelContext(fake.modelContext);

    render(<App webSocketUrl="" />);

    await waitFor(() => expect(fake.registerTool).toHaveBeenCalledTimes(5));
  });
});
