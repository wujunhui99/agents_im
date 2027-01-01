import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { AuthProvider, useAuth } from './AuthContext';
import { RouterProvider } from '../router';
import { I18nProvider } from '../i18n';
import { readStoredSession } from './session';
import { SSO_HINT_COOKIE } from './sso';
import {
  fail,
  installFetch,
  ok,
  resetTestEnvironment,
  seedSession,
  TEST_SESSION,
} from '../test/utils';

const LOGIN_AUTH = {
  user_id: 'usr_1',
  email: 'new@example.com',
  display_name: 'New User',
  account_type: 'user',
  token: 'local-login-token',
  expires_at: '2099-01-01T00:00:00Z',
};

function Probe() {
  const { session, api, codeLogin } = useAuth();
  return (
    <div>
      <span>{session ? session.user.email : 'anonymous'}</span>
      <button
        type="button"
        onClick={() => {
          void api.client.get('/c/protected').catch(() => undefined);
        }}
      >
        call-api
      </button>
      <button type="button" onClick={() => void codeLogin('new@example.com', '123456')}>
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

function renderProvider() {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <RouterProvider>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </RouterProvider>
    </I18nProvider>,
  );
}

beforeEach(resetTestEnvironment);

describe('mail-web AuthContext failure and sync guards', () => {
  it('ignores a delayed tokenless 401 after a newer local login', async () => {
    const user = userEvent.setup();
    const protectedResponse = deferred<ReturnType<typeof fail>>();
    installFetch((_method, url) => {
      if (url === '/c/protected') {
        return protectedResponse.promise;
      }
      if (url === '/c/auth/login/with-email-code') {
        return ok(LOGIN_AUTH);
      }
      return fail(404, 'UNMOCKED', url);
    });
    renderProvider();

    await user.click(screen.getByRole('button', { name: 'call-api' }));
    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    protectedResponse.resolve(fail(401, 'UNAUTHENTICATED', 'invalid or missing bearer token'));
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('local-login-token');
  });

  it('ignores a stale shared-session 200 after a local login', async () => {
    const user = userEvent.setup();
    seedSession({ ...TEST_SESSION, token: 'old-token' });
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    const sessionResponse = deferred<ReturnType<typeof ok>>();
    installFetch((_method, url) => {
      if (url === '/c/auth/session') {
        return sessionResponse.promise;
      }
      if (url === '/c/auth/login/with-email-code') {
        return ok(LOGIN_AUTH);
      }
      return fail(404, 'UNMOCKED', url);
    });
    renderProvider();
    await waitFor(() => expect(fetch).toHaveBeenCalled());

    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    sessionResponse.resolve(
      ok({
        user_id: 'usr_1',
        email: 'stale@example.com',
        display_name: 'Stale',
        account_type: 'user',
        token: 'stale-shared-token',
        expires_at: '2099-01-01T00:00:00Z',
      }),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('local-login-token');
  });

  it('ignores a stale shared-session 401 after a local login', async () => {
    const user = userEvent.setup();
    seedSession({ ...TEST_SESSION, token: 'old-token' });
    document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
    const sessionResponse = deferred<ReturnType<typeof fail>>();
    installFetch((_method, url) => {
      if (url === '/c/auth/session') {
        return sessionResponse.promise;
      }
      if (url === '/c/auth/login/with-email-code') {
        return ok(LOGIN_AUTH);
      }
      return fail(404, 'UNMOCKED', url);
    });
    renderProvider();
    await waitFor(() => expect(fetch).toHaveBeenCalled());

    await user.click(screen.getByRole('button', { name: 'login' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();

    sessionResponse.resolve(fail(401, 'UNAUTHENTICATED', 'token session is not active'));
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(screen.getByText('new@example.com')).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('local-login-token');
  });
});
