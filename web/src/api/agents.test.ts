import { describe, expect, it, vi } from 'vitest';
import {
  createAgentMessageApi,
  createMailApi,
  createPairedAgentApi,
  agentDisplayName,
  selectPairedAgent,
} from './agents';
import { createApiClient } from './client';

function okEnvelope(data: unknown) {
  return new Response(JSON.stringify({ code: 'OK', message: 'ok', data }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

function createFetchRecorder() {
  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    calls.push({
      url,
      method: init?.method ?? 'GET',
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined,
    });
    return okEnvelope({});
  });
  return { calls, fetchImpl };
}

describe('paired Agent API', () => {
  it('main-site paired Agent lookup uses GET /c/messages/paired-agent', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createPairedAgentApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await api.getPairedAgent();

    expect(calls).toEqual([{ url: '/c/messages/paired-agent', method: 'GET', body: undefined }]);
  });

  it('main-site paired Agent lookup unwraps a paired agent and maps null when unpaired', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce(
        okEnvelope({ agent: { agent_id: ' agt_1 ', email: 'a@example.test', display_name: 'Alice Agent' } }),
      )
      .mockResolvedValueOnce(okEnvelope({ agent: null }));
    const api = createPairedAgentApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await expect(api.getPairedAgent()).resolves.toEqual({
      agent_id: 'agt_1',
      email: 'a@example.test',
      display_name: 'Alice Agent',
    });
    await expect(api.getPairedAgent()).resolves.toBeNull();
  });

  it('mail API uses the same-origin /c/mailbox base by default', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createMailApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await api.listAgents();

    expect(calls).toEqual([{ url: '/c/mailbox/agents', method: 'GET', body: undefined }]);
  });

  it('lists paired Agents through GET /c/mailbox/agents', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createMailApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await api.listAgents();

    expect(calls).toEqual([{ url: '/c/mailbox/agents', method: 'GET', body: undefined }]);
  });

  it('loads a paired Agent mailbox summary through GET /c/mailbox/agents/:id/summary', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createMailApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await api.getAgentSummary('agt_admin');

    expect(calls).toEqual([{ url: '/c/mailbox/agents/agt_admin/summary', method: 'GET', body: undefined }]);
  });

  it('selects a deterministic paired Agent, preferring a primary entry', () => {
    expect(selectPairedAgent([])).toBeNull();
    expect(selectPairedAgent(undefined)).toBeNull();
    expect(selectPairedAgent(null)).toBeNull();
    expect(selectPairedAgent('not-an-array' as unknown as never)).toBeNull();
    expect(selectPairedAgent([{ agent_id: '   ' }])).toBeNull();

    const first = { agent_id: 'agt_first', email: 'first@example.test' };
    const second = { agent_id: 'agt_second', email: 'second@example.test' };
    expect(selectPairedAgent([first, second])?.agent_id).toBe('agt_first');
    expect(selectPairedAgent([first, { ...second, is_primary: true }])?.agent_id).toBe('agt_second');
    expect(selectPairedAgent([{ ...first, primary: true }, { ...second, is_primary: true }])?.agent_id).toBe('agt_first');
  });

  it('derives a readable display name from paired Agent fields', () => {
    expect(agentDisplayName({ agent_id: 'agt_1', display_name: 'Alice Agent', email: 'a@example.test' })).toBe('Alice Agent');
    expect(agentDisplayName({ agent_id: 'agt_1', email: 'a@example.test' })).toBe('a@example.test');
    expect(agentDisplayName({ agent_id: 'agt_1' })).toBe('agt_1');
  });
});

describe('agent-mode message API', () => {
  it('maps every conversation/message operation onto the /agent endpoints', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createAgentMessageApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));
    const conversationId = 'single:agt_1:hum_2';

    await api.getConversationSeqs([]);
    await api.pullMessages(conversationId, { fromSeq: 1, limit: 50, order: 'asc' });
    await api.sendMessage({
      receiverId: 'hum_2',
      chatType: 'single',
      clientMsgId: 'client-1',
      contentType: 'text',
      content: 'hello',
    });
    await api.markRead(conversationId, { hasReadSeq: 3 });

    expect(calls).toEqual([
      { url: '/agent/messages/conversations/seqs', method: 'GET', body: undefined },
      {
        url: `/agent/messages/conversations/${encodeURIComponent(conversationId)}/messages?fromSeq=1&limit=50&order=asc`,
        method: 'GET',
        body: undefined,
      },
      {
        url: '/agent/messages',
        method: 'POST',
        body: {
          receiverId: 'hum_2',
          chatType: 'single',
          clientMsgId: 'client-1',
          contentType: 'text',
          content: 'hello',
        },
      },
      {
        url: `/agent/messages/conversations/${encodeURIComponent(conversationId)}/read`,
        method: 'POST',
        body: { hasReadSeq: 3 },
      },
    ]);
  });

  it('passes requested conversation ids when provided', async () => {
    const { calls, fetchImpl } = createFetchRecorder();
    const api = createAgentMessageApi(createApiClient({ fetchImpl: fetchImpl as typeof fetch }));

    await api.getConversationSeqs(['single:a:b', 'group:g1']);

    expect(calls[0].url).toBe('/agent/messages/conversations/seqs?conversationIds=single%3Aa%3Ab%2Cgroup%3Ag1');
  });
});
