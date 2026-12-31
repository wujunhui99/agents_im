import { describe, expect, it, vi } from 'vitest';
import { createConsoleAuthApi } from './auth';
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
    return input.pathname;
  }
  return input.url;
}

describe('console auth API', () => {
  it('exposes admin password/email-code login and logout (no OAuth or shared SSO)', () => {
    const api = createConsoleAuthApi(createApiClient({ fetchImpl: vi.fn() }));
    expect(Object.keys(api).sort()).toEqual(['loginWithEmailCode', 'loginWithPassword', 'logout', 'requestLoginCode']);
  });

  it('requests and verifies the administrator email code or password', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: fetchPath(input), init });
      if (fetchPath(input).endsWith('/auth/login/email-code')) {
        return jsonResponse({ code: 'OK', message: 'ok', data: { email: 'admin@agenticim.xyz', expire_minutes: 10 } });
      }
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_admin',
          email: 'admin@agenticim.xyz',
          display_name: 'Admin',
          account_type: 'admin',
          token: 'admin-token',
        },
      });
    });
    const api = createConsoleAuthApi(createApiClient({ fetchImpl }));

    await expect(api.requestLoginCode('admin@agenticim.xyz')).resolves.toMatchObject({
      expire_minutes: 10,
    });
    await expect(api.loginWithEmailCode('admin@agenticim.xyz', '123456')).resolves.toMatchObject({
      token: 'admin-token',
      account_type: 'admin',
    });
    await expect(api.loginWithPassword('admin@agenticim.xyz', 'correct-horse')).resolves.toMatchObject({
      token: 'admin-token',
      account_type: 'admin',
    });

    expect(calls.map((call) => call.url)).toEqual([
      '/api/auth/login/email-code',
      '/api/auth/login/with-email-code',
      '/api/auth/login/admin-password',
    ]);
    expect(calls[0].init?.method).toBe('POST');
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ email: 'admin@agenticim.xyz' });
    expect(JSON.parse(String(calls[1].init?.body))).toEqual({
      email: 'admin@agenticim.xyz',
      code: '123456',
      device: 'web',
    });
    expect(new Headers(calls[1].init?.headers).get('Authorization')).toBeNull();
    expect(JSON.parse(String(calls[2].init?.body))).toEqual({
      email: 'admin@agenticim.xyz',
      password: 'correct-horse',
      device: 'web',
    });
    expect(new Headers(calls[2].init?.headers).get('Authorization')).toBeNull();
  });

  it('revokes the console session with the bearer token on logout', async () => {
    const fetchImpl = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      expect(init?.method).toBe('POST');
      expect(new Headers(init?.headers).get('Authorization')).toBe('Bearer admin-token');
      return jsonResponse({ code: 'OK', message: 'ok', data: { logged_out: true } });
    });
    const api = createConsoleAuthApi(createApiClient({ fetchImpl }));

    await api.logout('admin-token');
    expect(fetchPath(fetchImpl.mock.calls[0][0] as RequestInfo)).toBe('/api/auth/logout');
  });
});
