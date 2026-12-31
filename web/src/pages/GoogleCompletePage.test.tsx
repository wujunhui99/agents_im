import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { GoogleCompletePage, googleLoginErrorMessage } from './GoogleCompletePage';

const returnToMocks = vi.hoisted(() => ({ navigateBackAfterLogin: vi.fn(), navigateToReturnOrigin: vi.fn() }));
vi.mock('../auth/returnTo', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../auth/returnTo')>();
  return {
    ...actual,
    navigateBackAfterLogin: returnToMocks.navigateBackAfterLogin,
    navigateToReturnOrigin: returnToMocks.navigateToReturnOrigin,
  };
});

const VALID_CODE = 'provider-code-from-google';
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
      email: 'alice@example.com',
      display_name: 'Alice',
      account_type: 'user',
      token: 'google-token',
      expires_at: '2026-04-30T12:00:00Z',
      ...extra,
    },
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
  returnToMocks.navigateToReturnOrigin.mockReset();
  window.history.replaceState({}, '', '/c/auth/google/complete');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.removeItem(AUTH_STORAGE_KEY);
});

describe('GoogleCompletePage', () => {
  it('exchanges code and state once, clears the query, stores the session, and stays on the current origin', async () => {
    const fetcher = vi.fn<typeof fetch>(async () => authEnvelope());
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    renderPage();

    await waitFor(() => expect(readStoredSession()).not.toBeNull());
    const session = readStoredSession();
    expect(session?.token).toBe('google-token');
    expect(session?.user.displayName).toBe('Alice');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/google/exchange',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ code: VALID_CODE, state: VALID_STATE }),
      }),
    );
    // The session must be created by the UAT (current) origin, never by a
    // hard-coded production API host.
    for (const [input] of fetcher.mock.calls) {
      expect(String(input)).toMatch(/^\/(?!\/)/);
      expect(String(input)).not.toContain('agtim.xyz');
    }
    await waitFor(() => expect(window.location.pathname).toBe('/'));
    expect(window.location.search).toBe('');
  });

  it('returns to the OAuth authorize target after a login started by /c/auth/oauth/authorize', async () => {
    returnToMocks.navigateBackAfterLogin.mockReturnValue('/c/auth/oauth/authorize?client_id=mcp_1&state=s1');
    const fetcher = vi.fn<typeof fetch>(async () => authEnvelope());
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    renderPage();

    await waitFor(() => expect(returnToMocks.navigateBackAfterLogin).toHaveBeenCalledTimes(1));
    expect(readStoredSession()?.token).toBe('google-token');
  });

  it('returns to a different allowlisted return_origin (mail.agtim.io) after exchanging', async () => {
    // The exchange response carries return_origin=https://mail.agtim.io.
    returnToMocks.navigateBackAfterLogin.mockReturnValue(null);
    const fetcher = vi.fn<typeof fetch>(async () => authEnvelope({ return_origin: 'https://mail.agtim.io' }));
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    renderPage();

    await waitFor(() =>
      expect(returnToMocks.navigateToReturnOrigin).toHaveBeenCalledWith('https://mail.agtim.io/'),
    );
    expect(returnToMocks.navigateBackAfterLogin).not.toHaveBeenCalled();
    expect(readStoredSession()?.token).toBe('google-token');
  });

  it('shows a readable error from the callback without calling the exchange endpoint when state is missing', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/c/auth/google/complete?error=email_unverified');

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('该 Google 邮箱未经验证');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('posts the provider error with code/state to the exchange endpoint and shows the mapped error', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'INVALID_ARGUMENT', message: 'access_denied', data: null }, { status: 400 }),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}&error=access_denied`);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('已取消 Google 授权');
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/google/exchange',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ code: VALID_CODE, state: VALID_STATE, error: 'access_denied' }),
      }),
    );
    expect(readStoredSession()).toBeNull();
    expect(window.location.search).toBe('');
  });

  it('shows a readable error when the code or state is missing and clears the query', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?state=${VALID_STATE}`);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('缺少登录凭证，请重新使用 Google 登录');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
    expect(window.location.search).toBe('');
  });

  it('rejects an overlong code locally without calling the exchange endpoint', async () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState(
      {},
      '',
      `/c/auth/google/complete?code=${'x'.repeat(513)}&state=${VALID_STATE}`,
    );

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效，请重新使用 Google 登录');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).not.toHaveBeenCalled();
    expect(readStoredSession()).toBeNull();
  });

  it('shows the exchange failure for an expired or replayed code', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'UNAUTHENTICATED', message: 'login state is invalid or expired', data: null },
        { status: 401 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证已过期');
    expect(screen.getByRole('link', { name: '返回登录页' })).toHaveAttribute('href', '/');
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(readStoredSession()).toBeNull();
    expect(window.location.pathname).toBe('/c/auth/google/complete');
    expect(window.location.search).toBe('');
  });
});

describe('googleLoginErrorMessage', () => {
  it('maps known callback error codes and falls back for unknown ones', () => {
    expect(googleLoginErrorMessage('account_conflict')).toContain('已绑定其他 Google 账号');
    expect(googleLoginErrorMessage('unknown_code')).toBe('Google 登录失败，请重试');
    expect(googleLoginErrorMessage(null)).toBe('');
  });
});
