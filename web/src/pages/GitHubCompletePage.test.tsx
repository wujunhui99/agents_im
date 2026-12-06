import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { GitHubCompletePage, githubLoginErrorMessage } from './GitHubCompletePage';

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
      <GitHubCompletePage />
    </AuthProvider>,
  );
}

beforeEach(() => {
  localStorage.removeItem(AUTH_STORAGE_KEY);
  window.history.replaceState({}, '', '/auth/github/complete');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.removeItem(AUTH_STORAGE_KEY);
});

describe('GitHubCompletePage', () => {
  it('exchanges the code once and stores the session', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'hum_AAAAAAAAAAAAAAAAAAAAAA',
          email: 'octocat@example.com',
          display_name: 'The Octocat',
          account_type: 'user',
          token: 'github-token',
          expires_at: '2026-04-30T12:00:00Z',
        },
      }),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/auth/github/complete?code=${VALID_CODE}`);

    renderPage();

    await waitFor(() => expect(readStoredSession()).not.toBeNull());
    const session = readStoredSession();
    expect(session?.token).toBe('github-token');
    expect(session?.user.displayName).toBe('The Octocat');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/auth/github/exchange',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ code: VALID_CODE }),
      }),
    );
    await waitFor(() => expect(window.location.pathname).toBe('/'));
  });

  it('shows a readable error from the callback without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/github/complete?error=email_unverified');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('该 GitHub 账号没有已验证的主邮箱');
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
    window.history.replaceState({}, '', `/auth/github/complete?code=${'B'.repeat(43)}`);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证已过期');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(readStoredSession()).toBeNull();
  });

  it('reports a missing one-time code', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('缺少登录凭证，请重新使用 GitHub 登录');
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('rejects a malformed code locally without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/auth/github/complete?code=not-a-real-code');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效，请重新使用 GitHub 登录');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });
});

describe('githubLoginErrorMessage', () => {
  it('maps known callback error codes and falls back for unknown ones', () => {
    expect(githubLoginErrorMessage('account_conflict')).toContain('已绑定其他 GitHub 账号');
    expect(githubLoginErrorMessage('github_unavailable')).toContain('GitHub 登录暂时不可用');
    expect(githubLoginErrorMessage('unknown_code')).toBe('GitHub 登录失败，请重试');
    expect(githubLoginErrorMessage(null)).toBe('');
  });
});
