import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider, LOGOUT_FAILED_MESSAGE, useAuth } from './AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from './session';
import { hasSsoHint, SSO_HINT_COOKIE } from './sso';

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

function Probe() {
  const { authPrompt, session, logout } = useAuth();
  return (
    <div>
      <span>{session ? session.user.email || session.user.userId : 'anonymous'}</span>
      <span data-testid="prompt">{authPrompt}</span>
      <button type="button" onClick={logout}>
        sign out
      </button>
    </div>
  );
}

const SHARED_AUTH = {
  user_id: 'hum_shared',
  email: 'shared@example.com',
  display_name: 'Shared User',
  account_type: 'user',
  token: 'shared-token',
  expires_at: '2099-01-01T00:00:00Z',
};

beforeEach(() => {
  localStorage.clear();
  document.cookie = `${SSO_HINT_COOKIE}=; Max-Age=0; path=/`;
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  document.cookie = `${SSO_HINT_COOKIE}=; Max-Age=0; path=/`;
});

describe('web shared SSO session', () => {
  it('detects the exact hint cookie only', () => {
    expect(hasSsoHint('agents_im_sso=1')).toBe(true);
    expect(hasSsoHint('agents_im_sso=0')).toBe(false);
    expect(hasSsoHint('xagents_im_sso=1')).toBe(false);
  });

  it('adopts a session created on mail.agtim.io from the shared cookie', async () => {
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: SHARED_AUTH }),
    );
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );

    expect(await screen.findByText('shared@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('shared-token');
    expect(fetcher).toHaveBeenCalledWith('/c/auth/session', expect.objectContaining({ method: 'GET' }));
    for (const [input] of fetcher.mock.calls) {
      expect(String(input)).toBe('/c/auth/session');
    }
  });

  it('does not probe the shared session without the hint cookie', () => {
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    localStorage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'local-token',
        user: { userId: '1001', email: 'local@example.com', displayName: 'Local' },
      }),
    );

    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );

    expect(screen.getByText('local@example.com')).toBeInTheDocument();
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('clears the local session when the shared hint disappears', async () => {
    localStorage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'local-token',
        user: { userId: '1001', email: 'local@example.com', displayName: 'Local' },
      }),
    );
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { ...SHARED_AUTH, token: 'local-token', email: 'local@example.com' } }),
    );
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );
    expect(screen.getByText('local@example.com')).toBeInTheDocument();

    document.cookie = `${SSO_HINT_COOKIE}=; Max-Age=0; path=/`;
    window.dispatchEvent(new Event('focus'));

    expect(await screen.findByText('anonymous')).toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });

  it('logout clears local state and posts to /auth/logout with the current token', async () => {
    const user = userEvent.setup();
    localStorage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'local-token',
        user: { userId: '1001', email: 'local@example.com', displayName: 'Local' },
      }),
    );
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({ code: 'OK', message: 'ok', data: { logged_out: true } }),
    );
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );
    await user.click(screen.getByRole('button', { name: 'sign out' }));

    expect(screen.getByText('anonymous')).toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer local-token' }),
      }),
    );
  });

  it('clears local state and reports failure when the server logout request fails', async () => {
    const user = userEvent.setup();
    localStorage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'local-token',
        user: { userId: '1001', email: 'local@example.com', displayName: 'Local' },
      }),
    );
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/auth/session') {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { ...SHARED_AUTH, token: 'local-token', email: 'local@example.com' },
        });
      }
      return new Response(
        JSON.stringify({ code: 'FORBIDDEN', message: 'cross-origin logout is not allowed', data: null }),
        { status: 403, headers: { 'Content-Type': 'application/json' } },
      );
    });
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );
    await user.click(screen.getByRole('button', { name: 'sign out' }));

    expect(screen.getByText('anonymous')).toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
    await waitFor(() => expect(screen.getByTestId('prompt')).toHaveTextContent(LOGOUT_FAILED_MESSAGE));
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer local-token' }),
      }),
    );

    // A stale shared cookie must not silently re-adopt the session after the
    // user explicitly signed out.
    window.dispatchEvent(new Event('focus'));
    await waitFor(() =>
      expect(fetcher.mock.calls.filter(([input]) => String(input) === '/c/auth/session')).toHaveLength(1),
    );
    expect(screen.getByText('anonymous')).toBeInTheDocument();
  });
});
