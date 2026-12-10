import { describe, expect, it } from 'vitest';
import { createApiClient } from './client';
import { createMomentsApi } from './moments';

type RecordedFetchCall = {
  input: RequestInfo | URL;
  init?: RequestInit;
};

function createFetchRecorder(data: unknown = {}) {
  const calls: RecordedFetchCall[] = [];
  const fetcher = (async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ input, init });
    return new Response(JSON.stringify({ code: 'OK', message: 'ok', data }), {
      headers: { 'Content-Type': 'application/json' },
    });
  }) as typeof fetch;

  return { calls, fetcher };
}

function headersFor(call: RecordedFetchCall) {
  return new Headers(call.init?.headers);
}

describe('moments API adapter', () => {
  it('uses the moments contract paths, verbs and bearer token', async () => {
    const { calls, fetcher } = createFetchRecorder({ moments: [] });
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => '***', fetchImpl: fetcher });
    const api = createMomentsApi(client);

    await api.listMoments({ cursor: 'cur', limit: 20 });
    await api.createMoment({ content: 'hi', visibility: 'friends', media_ids: ['med_1'] });
    await api.getMoment('mom_1');
    await api.deleteMoment('mom_1');
    await api.likeMoment('mom_1');
    await api.unlikeMoment('mom_1');
    await api.createComment('mom_1', 'nice');

    expect(calls.map((call) => [String(call.input), call.init?.method ?? 'GET'])).toEqual([
      ['http://api.test/api/moments?cursor=cur&limit=20', 'GET'],
      ['http://api.test/api/moments', 'POST'],
      ['http://api.test/api/moments/mom_1', 'GET'],
      ['http://api.test/api/moments/mom_1', 'DELETE'],
      ['http://api.test/api/moments/mom_1/likes', 'POST'],
      ['http://api.test/api/moments/mom_1/likes', 'DELETE'],
      ['http://api.test/api/moments/mom_1/comments', 'POST'],
    ]);
    expect(headersFor(calls[0]).get('Authorization')).toBe('Bearer ***');
    expect(JSON.parse(String(calls[1].init?.body))).toEqual({
      content: 'hi',
      visibility: 'friends',
      media_ids: ['med_1'],
    });
    expect(JSON.parse(String(calls[6].init?.body))).toEqual({ content: 'nice' });
  });
});
