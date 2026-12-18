import { describe, expect, it, vi } from 'vitest';
import { createAdminApi } from './admin';
import { ApiError, createApiClient } from './client';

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

describe('admin API adapter', () => {
  it('fetches feedback from the non-conflicting JSON API route', async () => {
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      expect(fetchPath(input)).toBe('/admin/feedback?status=new&limit=25');
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { items: [] },
      });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await expect(api.listFeedback({ status: 'new', limit: 25 })).resolves.toEqual({ items: [] });
    expect(fetchImpl).toHaveBeenCalledTimes(1);
  });

  it('passes email or hum_ public id through user search', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      requested.push(fetchPath(input));
      return jsonResponse({ code: 'OK', message: 'ok', data: { users: [] } });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.searchUsers('alice@test.local');
    await api.searchUsers('hum_AAAAAAAAAAAAAAAAAAAAAA');

    expect(requested).toEqual([
      '/admin/users?query=alice%40test.local&limit=20',
      '/admin/users?query=hum_AAAAAAAAAAAAAAAAAAAAAA&limit=20',
    ]);
  });

  it('addresses user detail and friends by public id', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      requested.push(fetchPath(input));
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.getUserDetail('hum_AAAAAAAAAAAAAAAAAAAAAA');
    await api.getUserFriends('hum_AAAAAAAAAAAAAAAAAAAAAA');
    await api.getUserConversations('hum_AAAAAAAAAAAAAAAAAAAAAA');

    expect(requested).toEqual([
      '/admin/users/hum_AAAAAAAAAAAAAAAAAAAAAA',
      '/admin/users/hum_AAAAAAAAAAAAAAAAAAAAAA/friends',
      '/admin/users/hum_AAAAAAAAAAAAAAAAAAAAAA/conversations',
    ]);
  });

  it('encodes group:grp_... conversation ids', async () => {
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      expect(fetchPath(input)).toBe(
        '/admin/conversations/group%3Agrp_CCCCCCCCCCCCCCCCCCCCCC/messages?fromSeq=1&limit=200&order=asc',
      );
      return jsonResponse({ code: 'OK', message: 'ok', data: { messages: [] } });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.getConversationMessages('group:grp_CCCCCCCCCCCCCCCCCCCCCC');
    expect(fetchImpl).toHaveBeenCalledTimes(1);
  });

  it('creates test accounts by email', async () => {
    const fetchImpl = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      expect(init?.method).toBe('POST');
      expect(JSON.parse(String(init?.body))).toEqual({
        email: 'test_user1@test.local',
        displayName: '测试账户',
      });
      return jsonResponse({ code: 'OK', message: 'ok', data: { password: 'pw' } });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.createTestAccount({ email: 'test_user1@test.local', displayName: '测试账户' });
    expect(fetchImpl).toHaveBeenCalledTimes(1);
  });

  it('fetches the read-only configuration resources', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      requested.push(fetchPath(input));
      return jsonResponse({ code: 'OK', message: 'ok', data: { items: [] } });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.listConfigMaps();
    await api.getConfigMap('agents-im config');
    await api.listSecrets();
    await api.getSecret('agents-im-secrets');

    expect(requested).toEqual([
      '/admin/config/configmaps',
      '/admin/config/configmaps/agents-im%20config',
      '/admin/config/secrets',
      '/admin/config/secrets/agents-im-secrets',
    ]);
  });

  it('manages LLM providers and token stats through admin routes', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requested.push(`${init?.method ?? 'GET'} ${fetchPath(input)}`);
      return jsonResponse({ code: 'OK', message: 'ok', data: { items: [] } });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.listLLMProviders();
    await api.listLLMModels({ apiKey: 'sk-secret-abcd', baseUrl: 'https://api.deepseek.com' });
    await api.createLLMProvider({
      id: 'deepseek',
      baseUrl: 'https://api.deepseek.com',
      model: 'deepseek-chat',
      enabled: true,
      isDefault: true,
      apiKey: 'sk-secret-abcd',
    });
    await api.updateLLMProvider('deepseek', {
      id: 'deepseek',
      baseUrl: 'https://api.deepseek.com',
      model: 'deepseek-chat',
      enabled: false,
      isDefault: false,
    });
    await api.getLLMTokenStats({ from: '2026-12-09', to: '2026-12-09', groupBy: 'model' });

    expect(requested).toEqual([
      'GET /admin/llm/providers',
      'POST /admin/llm/providers/models',
      'POST /admin/llm/providers',
      'PUT /admin/llm/providers/deepseek',
      'GET /admin/llm/token-stats?from=2026-12-09&to=2026-12-09&groupBy=model',
    ]);
    const body = JSON.parse(String(fetchImpl.mock.calls[2]?.[1]?.body));
    expect(body.apiKey).toBe('sk-secret-abcd');
  });

  it('surfaces the server error message from the envelope', async () => {
    const fetchImpl = vi.fn(async () =>
      jsonResponse({ code: 'UNAUTHENTICATED', message: 'token expired', data: null }, { status: 401 }),
    );
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await expect(api.getDashboard()).rejects.toMatchObject({
      code: 'UNAUTHENTICATED',
      message: 'token expired',
      status: 401,
    });
    await expect(api.getDashboard()).rejects.toBeInstanceOf(ApiError);
  });

  it('reads and updates the payment router through admin routes', async () => {
    const requested: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requested.push(`${init?.method ?? 'GET'} ${fetchPath(input)}`);
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          provider: 'creem',
          strategy: 'single',
          configMap: 'agents-im-payment-router-uat',
          configured: true,
          availableProviders: ['creem', 'waffo'],
        },
      });
    });
    const api = createAdminApi(createApiClient({ fetchImpl }));

    await api.getPaymentRouter();
    await api.updatePaymentRouter({ provider: 'waffo' });

    expect(requested).toEqual([
      'GET /admin/payment/router',
      'PUT /admin/payment/router',
    ]);
    expect(JSON.parse(String(fetchImpl.mock.calls[1]?.[1]?.body))).toEqual({ provider: 'waffo' });
  });
});
