import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { GoogleCompletePage, googleLoginErrorMessage } from './GoogleCompletePage';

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
  window.history.replaceState({}, '', '/auth/google/complete');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.removeItem(AUTH_STORAGE_KEY);
});

describe('GoogleCompletePage', () => {
  it('exchanges the code once and stores the session', async () => {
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
    window.history.replaceState({}, '', '/auth/google/complete?code=one-time-code');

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
        body: JSON.stringify({ code: 'one-time-code' }),
      }),
    );
    await waitFor(() => expect(window.location.pathname).toBe('/'));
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

  it('shows the exchange failure and offers a way back', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'UNAUTHENTICATED', message: 'login code is invalid or expired', data: null },
        { status: 401 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/google/complete?code=stale-code');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证已过期');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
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
