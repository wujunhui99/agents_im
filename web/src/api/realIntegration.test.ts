import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createContactsApi } from './contacts';
import { createGroupsApi } from './groups';
import { createMessageApi } from './messages';
import { createUserApi } from './user';

function jsonResponse(data: unknown) {
  return new Response(JSON.stringify({ code: 'OK', message: 'ok', data }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('frontend real API integration adapters', () => {
  it('routes every service through the shared client with one bearer token source', async () => {
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/c/auth/me')) {
        return jsonResponse({ user_id: '1001', email: 'alice@example.test', display_name: 'Alice' });
      }
      if (url.endsWith('/c/auth/users/bob%40example.test')) {
        return jsonResponse({ user_id: '2002', email: 'bob@example.test', display_name: 'Bob' });
      }
      if (url.endsWith('/c/social/friends')) {
        return jsonResponse({ friends: [] });
      }
      if (url.endsWith('/c/social/groups/grp_000001')) {
        return jsonResponse({ group_id: 'grp_000001', name: 'Frontend Demo' });
      }
      if (url.endsWith('/c/messages/conversations/seqs?conversationIds=single%3A1001%3A2002')) {
        return jsonResponse({ conversations: [] });
      }
      return jsonResponse({});
    });
    const token = vi.fn(() => 'shared-session-token');
    const client = createApiClient({ getToken: token, fetchImpl: fetcher });

    await createUserApi(client).getCurrentUser();
    await createUserApi(client).getPublicProfileByEmail('bob@example.test');
    await createContactsApi(client).listFriends();
    await createGroupsApi(client).getGroup('grp_000001');
    await createMessageApi(client).getConversationSeqs(['single:1001:2002']);

    expect(fetcher.mock.calls.map(([input]) => String(input))).toEqual([
      '/c/auth/me',
      '/c/auth/users/bob%40example.test',
      '/c/social/friends',
      '/c/social/groups/grp_000001',
      '/c/messages/conversations/seqs?conversationIds=single%3A1001%3A2002',
    ]);
    expect(fetcher.mock.calls[0]?.[1]?.headers).toEqual(
      expect.objectContaining({ Authorization: 'Bearer shared-session-token' }),
    );
    expect(fetcher.mock.calls[1]?.[1]?.headers).not.toEqual(
      expect.objectContaining({ Authorization: 'Bearer shared-session-token' }),
    );
    expect(fetcher.mock.calls[2]?.[1]?.headers).toEqual(
      expect.objectContaining({ Authorization: 'Bearer shared-session-token' }),
    );
    expect(fetcher.mock.calls[3]?.[1]?.headers).toEqual(
      expect.objectContaining({ Authorization: 'Bearer shared-session-token' }),
    );
    expect(fetcher.mock.calls[4]?.[1]?.headers).toEqual(
      expect.objectContaining({ Authorization: 'Bearer shared-session-token' }),
    );
    expect(token).toHaveBeenCalledTimes(4);
  });
});
