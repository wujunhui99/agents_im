import { describe, expect, it, vi } from 'vitest';
import {
  ApiError,
  buildRequestUrl,
  createApiClient,
  isAuthFailureError,
} from './client';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('api client', () => {
  it('unwraps the {code,message,data} envelope and sends the bearer token', async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ code: 'OK', message: 'ok', data: { agents: [] } }));
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      getToken: () => 'tok_123',
    });

    const data = await client.get<{ agents: unknown[] }>('/mail/agents');

    expect(data).toEqual({ agents: [] });
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    const call = fetchImpl.mock.calls[0] as unknown as [string, RequestInit];
    expect(call[0]).toBe('/api/mail/agents');
    expect(call[1].headers).toMatchObject({
      Accept: 'application/json',
      Authorization: 'Bearer tok_123',
    });
  });

  it('throws an ApiError with code/status/message from a non-2xx envelope', async () => {
    const onAuthFailure = vi.fn();
    const fetchImpl = vi.fn(async () =>
      jsonResponse({ code: 'UNAUTHENTICATED', message: 'session expired' }, 401),
    );
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      getToken: () => 'tok_123',
      onAuthFailure,
    });

    await expect(client.get('/mail/agents')).rejects.toMatchObject({
      name: 'ApiError',
      code: 'UNAUTHENTICATED',
      status: 401,
      message: 'session expired',
    });
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(onAuthFailure).toHaveBeenCalledTimes(1);
    expect(onAuthFailure.mock.calls[0]?.[0]).toBeInstanceOf(ApiError);
  });

  it('does not clear auth for public endpoints that return 401', async () => {
    const onAuthFailure = vi.fn();
    const fetchImpl = vi.fn(async () => jsonResponse({ code: 'UNAUTHENTICATED', message: 'no' }, 401));
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      getToken: () => 'tok_123',
      onAuthFailure,
    });

    await expect(client.post('/auth/login', { email: 'a@b.c' }, { auth: false })).rejects.toBeInstanceOf(
      ApiError,
    );
    expect(onAuthFailure).not.toHaveBeenCalled();
    const call = fetchImpl.mock.calls[0] as unknown as [string, RequestInit];
    expect(call[1].headers).not.toHaveProperty('Authorization');
  });

  it('treats a non-OK code on an HTTP 200 response as an error', async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ code: 'QUOTA_EXCEEDED', message: 'no quota', data: null }));
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: fetchImpl as unknown as typeof fetch,
    });
    await expect(client.get('/mail/agents')).rejects.toMatchObject({ code: 'QUOTA_EXCEEDED', status: 200 });
  });

  it('wraps malformed responses and network failures', async () => {
    const malformed = vi.fn(async () => new Response('<html>bad gateway</html>', { status: 502 }));
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: malformed as unknown as typeof fetch,
    });
    await expect(client.get('/mail/agents')).rejects.toMatchObject({ code: 'HTTP_502', status: 502 });

    const offline = vi.fn(async () => {
      throw new TypeError('Failed to fetch');
    });
    const offlineClient = createApiClient({
      baseUrl: '/api',
      fetchImpl: offline as unknown as typeof fetch,
    });
    await expect(offlineClient.get('/mail/agents')).rejects.toMatchObject({
      code: 'NETWORK_ERROR',
      status: 0,
    });
  });

  it('sends JSON bodies with the right method and headers', async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ code: 'OK', message: 'ok', data: { order: { id: 'ord_1' } } }));
    const client = createApiClient({
      baseUrl: '/api',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      getToken: () => 'tok_123',
    });
    await client.post('/mail/agents/agt_1/orders', { quantity: 20, provider: 'waffo' });
    const call = fetchImpl.mock.calls[0] as unknown as [string, RequestInit];
    expect(call[0]).toBe('/api/mail/agents/agt_1/orders');
    expect(call[1].method).toBe('POST');
    expect(call[1].headers).toMatchObject({ 'Content-Type': 'application/json' });
    expect(JSON.parse(String(call[1].body))).toEqual({ quantity: 20, provider: 'waffo' });
  });

  it('builds urls from base, path and query while skipping empty query values', () => {
    expect(
      buildRequestUrl('/api', '/mail/agents/a/messages', {
        limit: 20,
        cursor: '',
        unread_only: undefined,
      }),
    ).toBe('/api/mail/agents/a/messages?limit=20');
    expect(buildRequestUrl('https://mcp.example/api/', 'mail/plans')).toBe(
      'https://mcp.example/api/mail/plans',
    );
    expect(buildRequestUrl('', '/auth/login')).toBe('/auth/login');
  });

  it('identifies auth failures by status or code', () => {
    expect(isAuthFailureError(new ApiError({ code: 'ANY', message: 'x', status: 401 }))).toBe(true);
    expect(isAuthFailureError(new ApiError({ code: 'TOKEN_EXPIRED', message: 'x', status: 403 }))).toBe(true);
    expect(isAuthFailureError(new ApiError({ code: 'ALREADY_EXISTS', message: 'x', status: 409 }))).toBe(false);
    expect(isAuthFailureError(new Error('x'))).toBe(false);
  });
});
