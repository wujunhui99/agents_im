import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient } from '../api/client';
import { AuthProvider, KICKED_SESSION_MESSAGE, LOGOUT_FAILED_MESSAGE, useAuth } from './AuthContext';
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

function FailureProbe() {
  const { authPrompt, session, handleAuthFailure, loginWithEmailCode } = useAuth();
  return (
    <div>
      <span>{session ? session.user.email || session.user.userId : 'anonymous'}</span>
      <span data-testid="prompt">{authPrompt}</span>
      <button type="button" onClick={() => handleAuthFailure({ token: null })}>
        fail-null
      </button>
      <button type="button" onClick={() => handleAuthFailure({ token: 'local-token' })}>
        fail-local
      </button>
      <button type="button" onClick={() => handleAuthFailure({ token: 'stale-token' })}>
        fail-stale
      </button>
      <button type="button" onClick={() => void loginWithEmailCode('new@example.com', '123456')}>
        login
      </button>
    </div>
  );
}

function TokenlessApiProbe() {
  const { session, handleAuthFailure, loginWithEmailCode } = useAuth();
  return (
    <div>
      <span>{session ? session.user.email || session.user.userId : 'anonymous'}</span>
      <button
        type="button"
        onClick={() => {
          const client = createApiClient({
            getToken: () => session?.token,
            onAuthFailure: handleAuthFailure,
          });
          void client.get('/c/protected').catch(() => undefined);
        }}
      >
        call-api
      </button>
      <button type="button" onClick={() => void loginWithEmailCode('new@example.com', '123456')}>
        login
      </button>
    </div>
  );
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

function seedLocalSession(token = 'local-token', email = 'local@example.com') {
  localStorage.setItem(
    AUTH_STORAGE_KEY,
    JSON.stringify({
      token,
      user: { userId: '1001', email, displayName: 'Local' },
    }),
  );
}

function loginResponse(token: string, email = 'new@example.com') {
  return jsonResponse({
    code: 'OK',
    message: 'ok',
    data: {
      user_id: 'hum_new',
      email,
      display_name: 'New User',
      account_type: 'user',
      token,
      expires_at: '2099-01-01T00:00:00Z',
    },
  });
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

  it('ignores auth failures whose failed token does not match the current session, including null', async () => {
    const user = userEvent.setup();
    seedLocalSession();
    const fetcher = vi.fn<typeof fetch>(async () => jsonResponse({ code: 'OK', message: 'ok', data: {} }));
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <FailureProbe />
      </AuthProvider>,
    );

    await user.click(screen.getByRole('button', { name: 'fail-null' }));
    await user.click(screen.getByRole('button', { name: 'fail-stale' }));
    expect(screen.getByText('local@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('local-token');
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('resyncs the shared cookie instead of clearing on a stale local-token failure', async () => {
    const user = userEvent.setup();
    seedLocalSession();
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/auth/session') {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { ...SHARED_AUTH, token: 'new-shared-token', email: 'shared@example.com' },
        });
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <FailureProbe />
      </AuthProvider>,
    );
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    await user.click(screen.getByRole('button', { name: 'fail-local' }));

    expect(await screen.findByText('shared@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('new-shared-token');
    expect(fetcher).toHaveBeenCalledWith('/c/auth/session', expect.objectContaining({ method: 'GET' }));
  });

  it('clears the local session only when the shared session probe also rejects', async () => {
    const user = userEvent.setup();
    seedLocalSession();
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/auth/session') {
        return new Response(
          JSON.stringify({ code: 'UNAUTHENTICATED', message: 'token session is not active', data: null }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <FailureProbe />
      </AuthProvider>,
    );
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    await user.click(screen.getByRole('button', { name: 'fail-local' }));

    expect(await screen.findByText('anonymous')).toBeInTheDocument();
    expect(screen.getByTestId('prompt')).toHaveTextContent(KICKED_SESSION_MESSAGE);
    expect(readStoredSession()).toBeNull();
  });

  it('ignores a delayed tokenless API 401 after a newer local login', async () => {
    const user = userEvent.setup();
    const protectedResponse = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/protected') {
        return protectedResponse.promise;
      }
      if (String(input) === '/c/auth/login/with-email-code') {
        return loginResponse('local-login-token');
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    vi.stubGlobal('fetch', fetcher);

    render(
      <AuthProvider>
        <TokenlessApiProbe />
      </AuthProvider>,
    );
    await user.click(screen.getByRole('button', { name: 'call-api' }));
    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    protectedResponse.resolve(
      new Response(
        JSON.stringify({ code: 'UNAUTHENTICATED', message: 'invalid or missing bearer token', data: null }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('local-login-token');
  });

  it('ignores a stale shared-session 200 that arrives after a local login', async () => {
    const user = userEvent.setup();
    seedLocalSession();
    const sessionResponse = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/auth/session') {
        return sessionResponse.promise;
      }
      if (String(input) === '/c/auth/login/with-email-code') {
        return loginResponse('local-login-token');
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    vi.stubGlobal('fetch', fetcher);
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;

    render(
      <AuthProvider>
        <FailureProbe />
      </AuthProvider>,
    );
    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith('/c/auth/session', expect.anything()),
    );
    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    sessionResponse.resolve(
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { ...SHARED_AUTH, token: 'stale-shared-token', email: 'stale@example.com' },
      }),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('local-login-token');
  });

  it('ignores a stale shared-session 401 that arrives after a local login', async () => {
    const user = userEvent.setup();
    seedLocalSession();
    const sessionResponse = deferred<Response>();
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      if (String(input) === '/c/auth/session') {
        return sessionResponse.promise;
      }
      if (String(input) === '/c/auth/login/with-email-code') {
        return loginResponse('local-login-token');
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });
    vi.stubGlobal('fetch', fetcher);
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;

    render(
      <AuthProvider>
        <FailureProbe />
      </AuthProvider>,
    );
    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith('/c/auth/session', expect.anything()),
    );
    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    sessionResponse.resolve(
      new Response(
        JSON.stringify({ code: 'UNAUTHENTICATED', message: 'token session is not active', data: null }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession()?.token).toBe('local-login-token');
  });
});
