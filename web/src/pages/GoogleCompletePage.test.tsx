import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { GoogleCompletePage, googleLoginErrorMessage } from './GoogleCompletePage';

const returnToMocks = vi.hoisted(() => ({ navigateBackAfterLogin: vi.fn() }));
vi.mock('../auth/returnTo', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../auth/returnTo')>();
  return { ...actual, navigateBackAfterLogin: returnToMocks.navigateBackAfterLogin };
});

// The callback issues a 256-bit base64url one-time code (43 characters today).
const VALID_CODE = 'A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8S9t0UvW';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function renderPage() {
  return render(
    <AuthProvider>
      <GoogleCompletePage />
    </AuthProvider>,
  );
}

beforeEach(() => {
  localStorage.removeItem(AUTH_STORAGE_KEY);
  returnToMocks.navigateBackAfterLogin.mockReset();
  window.history.replaceState({}, '', '/auth/google/complete');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.removeItem(AUTH_STORAGE_KEY);
});

describe('GoogleCompletePage', () => {
  it('exchanges the code once, stores the session, and stays on the current origin', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_AAAAAAAAAAAAAAAAAAAAAA',
          email: 'alice@example.com',
          display_name: 'Alice',
          account_type: 'user',
          token: 'google-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/auth/google/complete?code=${VALID_CODE}`);

    renderPage();

    await waitFor(() => expect(readStoredSession()).not.toBeNull());
    const session = readStoredSession();
    expect(session?.token).toBe('google-token');
    expect(session?.user.displayName).toBe('Alice');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/auth/google/exchange',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ code: VALID_CODE }),
      }),
    );
    // The session must be created by the UAT (current) origin, never by a
    // hard-coded production API host.
    for (const [input] of fetcher.mock.calls) {
      expect(String(input)).toMatch(/^\/(?!\/)/);
      expect(String(input)).not.toContain('agtim.xyz');
    }
    await waitFor(() => expect(window.location.pathname).toBe('/'));
  });

  it('returns to the OAuth authorize target after a login started by /oauth/authorize', async () => {
    returnToMocks.navigateBackAfterLogin.mockReturnValue('/oauth/authorize?client_id=mcp_1&state=s1');
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_AAAAAAAAAAAAAAAAAAAAAA',
          email: 'alice@example.com',
          display_name: 'Alice',
          account_type: 'user',
          token: 'google-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/auth/google/complete?code=${VALID_CODE}`);

    renderPage();

    await waitFor(() => expect(returnToMocks.navigateBackAfterLogin).toHaveBeenCalledTimes(1));
    expect(readStoredSession()?.token).toBe('google-token');
  });

  it('shows a readable error from the callback without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/google/complete?error=email_unverified');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('该 Google 邮箱未经验证');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('shows a readable error when the code is missing', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/google/complete');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('缺少登录凭证，请重新使用 Google 登录');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('rejects a malformed code locally without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/google/complete?code=not-a-real-code');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效，请重新使用 Google 登录');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('shows the exchange failure for an expired or replayed code', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'UNAUTHENTICATED', message: 'login code is invalid or expired', data: null },
        { status: 401 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/auth/google/complete?code=${'B'.repeat(43)}`);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证已过期');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(readStoredSession()).toBeNull();
  });
});

describe('googleLoginErrorMessage', () => {
  it('maps known callback error codes and falls back for unknown ones', () => {
    expect(googleLoginErrorMessage('account_conflict')).toContain('已绑定其他 Google 账号');
    expect(googleLoginErrorMessage('unknown_code')).toBe('Google 登录失败，请重试');
    expect(googleLoginErrorMessage(null)).toBe('');
  });
});
