import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createDevicesApi } from './devices';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

describe('devices API adapter', () => {
  it('lists the active sessions with the stored JWT', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { total: 1, devices: [{ id: 'jti_1', device_name: 'macOS · Chrome', current: true }] },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'jwt', fetchImpl: fetcher });
    const api = createDevicesApi(client);

    await expect(api.list()).resolves.toEqual({
      total: 1,
      devices: [{ id: 'jti_1', device_name: 'macOS · Chrome', current: true }],
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/auth/devices',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer jwt' }),
      }),
    );
  });

  it('revokes one session by id', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { id: 'jti/1', revoked: true } }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'jwt', fetchImpl: fetcher });
    const api = createDevicesApi(client);

    await expect(api.revoke('jti/1')).resolves.toEqual({ id: 'jti/1', revoked: true });
    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/auth/devices/jti%2F1',
      expect.objectContaining({ method: 'DELETE', headers: expect.objectContaining({ Authorization: 'Bearer jwt' }) }),
    );
  });

  it('signs out everywhere by default and can keep the current session', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { revoked_count: 2, kept_current: false } }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'jwt', fetchImpl: fetcher });
    const api = createDevicesApi(client);

    await expect(api.logoutAll()).resolves.toEqual({ revoked_count: 2, kept_current: false });
    expect(fetcher).toHaveBeenLastCalledWith(
      'http://api.test/auth/logout-all',
      expect.objectContaining({ method: 'POST', body: JSON.stringify({ keep_current: false }) }),
    );

    await api.logoutAll(true);
    expect(fetcher).toHaveBeenLastCalledWith(
      'http://api.test/auth/logout-all',
      expect.objectContaining({ body: JSON.stringify({ keep_current: true }) }),
    );
  });
});
