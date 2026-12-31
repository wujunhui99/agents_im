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
      'http://api.test/auth/register/email-code',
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
      'http://api.test/auth/login/email-code',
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
      'http://api.test/auth/login/with-email-code',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'alice@example.com', code: '123456' }),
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

    await api.exchangeGoogle('one-time-code');

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/auth/google/exchange',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ code: 'one-time-code' }),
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
      'http://api.test/auth/register',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({
          email: 'alice@example.com',
          email_verification_code: '123456',
          display_name: 'Alice',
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
      'http://api.test/auth/session',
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
      'http://api.test/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer current-token' }),
        body: '{}',
      }),
    );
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
      'http://api.test/auth/login/reviewer',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({
          Authorization: expect.any(String),
        }),
        body: JSON.stringify({ email: 'reviewer@example.com', password: 'reviewer-password' }),
      }),
    );
  });
});
