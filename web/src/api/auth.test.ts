import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createAuthApi } from './auth';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

describe('auth API adapter', () => {
  it('requests a registration email code through the public auth endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { email: 'alice@example.com', expire_minutes: 10 },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.requestRegistrationEmailCode('alice@example.com')).resolves.toEqual({
      email: 'alice@example.com',
      expire_minutes: 10,
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/register/email-code',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'alice@example.com' }),
      }),
    );
  });

  it('requests a login email code through the public auth endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { email: 'alice@example.com', expire_minutes: 10 },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.sendLoginEmailCode('alice@example.com')).resolves.toEqual({
      email: 'alice@example.com',
      expire_minutes: 10,
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/login/email-code',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'alice@example.com' }),
      }),
    );
  });

  it('logs in with an email verification code through the public auth endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: '1001',
          email: 'alice@example.com',
          display_name: 'Alice',
          token: 'email-code-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.loginWithEmailCode('alice@example.com', '123456')).resolves.toMatchObject({
      token: 'email-code-token',
      email: 'alice@example.com',
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/login/with-email-code',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'alice@example.com', code: '123456', device: 'web' }),
      }),
    );
  });

  it('exchanges a one-time Google login code without an Authorization header', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_AAAAAAAAAAAAAAAAAAAAAA',
          email: 'alice@example.com',
          display_name: 'Alice',
          token: 'google-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await api.exchangeGoogle({ code: 'one-time-code', state: 'state-123' });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/google/exchange',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ code: 'one-time-code', state: 'state-123' }),
      }),
    );
  });

  it('registers with email and email verification code through the public auth endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: '1001',
          email: 'alice@example.com',
          display_name: 'Alice',
          token: 'register-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await api.register({
      email: 'alice@example.com',
      emailVerificationCode: '123456',
      displayName: 'Alice',
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/register',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({
          email: 'alice@example.com',
          email_verification_code: '123456',
          display_name: 'Alice',
          device: 'web',
        }),
      }),
    );
  });

  it('reads the shared SSO session cookie without a bearer token', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { user_id: 'usr_1', email: 'alice@example.com', token: 'shared-token' },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.getSharedSession()).resolves.toMatchObject({ token: 'shared-token' });
    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/session',
      expect.objectContaining({
        method: 'GET',
        headers: expect.not.objectContaining({ Authorization: expect.any(String) }),
      }),
    );
  });

  it('logs out with the current bearer token so the shared cookie is revoked', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { logged_out: true } }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.logout('current-token')).resolves.toEqual({ logged_out: true });
    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer current-token' }),
        body: '{}',
      }),
    );
  });

  it('starts Google and GitHub login through the JSON start endpoint with return_to', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        authorization_url: 'https://accounts.google.com/o/oauth2/v2/auth?state=s',
        expires_at: '2026-04-30T12:00:00Z',
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', fetchImpl: vi.fn() as unknown as typeof fetch });
    const api = createAuthApi(client, fetcher);

    await expect(api.startGoogle('https://agtim.io')).resolves.toEqual({
      authorization_url: 'https://accounts.google.com/o/oauth2/v2/auth?state=s',
      expires_at: '2026-04-30T12:00:00Z',
    });
    await api.startGitHub('https://mail.agtim.io');

    expect(fetcher).toHaveBeenNthCalledWith(
      1,
      '/c/auth/google/start?return_to=https%3A%2F%2Fagtim.io',
      expect.objectContaining({ method: 'GET', credentials: 'same-origin' }),
    );
    expect(fetcher).toHaveBeenNthCalledWith(
      2,
      '/c/auth/github/start?return_to=https%3A%2F%2Fmail.agtim.io',
      expect.objectContaining({ method: 'GET', credentials: 'same-origin' }),
    );
  });

  it('reports a failed social login start instead of returning a broken URL', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'SERVICE_UNAVAILABLE', message: 'google login is not configured', data: null }, { status: 503 }),
    );
    const client = createApiClient({ fetchImpl: vi.fn() as unknown as typeof fetch });
    const api = createAuthApi(client, fetcher);

    await expect(api.startGoogle()).rejects.toMatchObject({
      code: 'SERVICE_UNAVAILABLE',
      status: 503,
    });
  });
  it('logs in a reviewer test account through the dedicated public endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_reviewer_public',
          email: 'reviewer@example.com',
          display_name: 'Reviewer Test',
          account_type: 'test',
          token: 'reviewer-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'stale-token', fetchImpl: fetcher });
    const api = createAuthApi(client);

    await expect(api.loginReviewer('reviewer@example.com', 'reviewer-password')).resolves.toMatchObject({
      token: 'reviewer-token',
      account_type: 'test',
    });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/login/reviewer',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'reviewer@example.com', password: 'reviewer-password', device: 'web' }),
      }),
    );
  });
});
