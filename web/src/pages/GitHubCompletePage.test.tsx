import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { GitHubCompletePage, githubLoginErrorMessage } from './GitHubCompletePage';

const VALID_CODE = 'provider-code-from-github';
const VALID_STATE = 'state-abc123';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function authEnvelope(extra: Record<string, unknown> = {}) {
  return jsonResponse({
    code: 'OK',
    message: 'ok',
    data: {
      user_id: 'hum_AAAAAAAAAAAAAAAAAAAAAA',
      email: 'octocat@example.com',
      display_name: 'The Octocat',
      account_type: 'user',
      token: 'github-token',
      expires_at: '2026-04-30T12:00:00Z',
      ...extra,
    },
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
  window.history.replaceState({}, '', '/c/auth/github/complete');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.removeItem(AUTH_STORAGE_KEY);
});

describe('GitHubCompletePage', () => {
  it('exchanges code and state once, clears the query, and stores the session', async () => {
    const fetcher = vi.fn<typeof fetch>(async () => authEnvelope());
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/github/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    renderPage();

    await waitFor(() => expect(readStoredSession()).not.toBeNull());
    const session = readStoredSession();
    expect(session?.token).toBe('github-token');
    expect(session?.user.displayName).toBe('The Octocat');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/github/exchange',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ code: VALID_CODE, state: VALID_STATE }),
      }),
    );
    await waitFor(() => expect(window.location.pathname).toBe('/'));
    expect(window.location.search).toBe('');
  });

  it('shows a readable error from the callback without calling the exchange endpoint when state is missing', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/c/auth/github/complete?error=email_unverified');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('该 GitHub 账号没有已验证的主邮箱');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('shows the exchange failure and offers a way back', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'UNAUTHENTICATED', message: 'login state is invalid or expired', data: null },
        { status: 401 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/github/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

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

  it('rejects an overlong code locally without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState(
      {},
      '',
      `/c/auth/github/complete?code=${'x'.repeat(513)}&state=${VALID_STATE}`,
    );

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
