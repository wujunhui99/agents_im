import { describe, expect, it, vi } from 'vitest';
import { createMailApi } from './agents';
import { createApiClient } from './client';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function fetchPath(input: RequestInfo | URL) {
  if (typeof input === 'string') {
    return input;
  }
  if (input instanceof URL) {
    return `${input.pathname}${input.search}`;
  }
  return input.url;
}

describe('mail API adapter', () => {
  it('reads the human summary without listing or selecting an Agent', async () => {
    const requested: string[] = [];
    const auth: Array<string | null> = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requested.push(fetchPath(input));
      auth.push(new Headers(init?.headers).get('Authorization'));
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { mailboxes: [], quota: { available_quantity: 3 } },
      });
    });
    const api = createMailApi(createApiClient({ baseUrl: '', getToken: () => 'console-token', fetchImpl }));

    await expect(api.getSummary()).resolves.toMatchObject({
      mailboxes: [],
      quota: { available_quantity: 3 },
    });

    expect(requested).toEqual(['/c/mailbox/summary']);
    expect(auth).toEqual(['Bearer console-token']);
  });

  it('lists mailbox messages with pagination query and reads one message with the console token', async () => {
    const requested: string[] = [];
    const auth: Array<string | null> = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requested.push(fetchPath(input));
      auth.push(new Headers(init?.headers).get('Authorization'));
      if (fetchPath(input).includes('/messages/msg_1')) {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { message: { id: 'msg_1', from: 'sender@example.test', subject: 'Hi' } },
        });
      }
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { messages: [{ id: 'msg_1', from: 'sender@example.test', subject: 'Hi' }], next_cursor: 'cursor_2' },
      });
    });
    const api = createMailApi(createApiClient({ baseUrl: '', getToken: () => 'console-token', fetchImpl }));

    await expect(
      api.listMessages('mbx_1', { limit: 20, cursor: 'cursor_1', unreadOnly: true }),
    ).resolves.toMatchObject({ next_cursor: 'cursor_2' });
    await expect(api.readMessage('mbx_1', 'msg_1')).resolves.toMatchObject({
      message: { id: 'msg_1' },
    });

    expect(requested).toEqual([
      '/c/mailbox/mailboxes/mbx_1/messages?limit=20&cursor=cursor_1&unread_only=true',
      '/c/mailbox/mailboxes/mbx_1/messages/msg_1',
    ]);
    expect(auth).toEqual(['Bearer console-token', 'Bearer console-token']);
  });

  it('defaults the page size and encodes identifiers', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      requested.push(fetchPath(input));
      return jsonResponse({ code: 'OK', message: 'ok', data: { messages: [] } });
    });
    const api = createMailApi(createApiClient({ baseUrl: '', getToken: () => 'console-token', fetchImpl }));

    await api.listMessages('mbx/1', {});
    await api.readMessage('mbx/1', 'msg/1');

    expect(requested).toEqual([
      '/c/mailbox/mailboxes/mbx%2F1/messages?limit=20',
      '/c/mailbox/mailboxes/mbx%2F1/messages/msg%2F1',
    ]);
  });
});
