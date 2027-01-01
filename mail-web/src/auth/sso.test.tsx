import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { EMPTY_MAILBOX_COPY_KEY } from '../components/EmptyMailboxState';
import { translate } from '../i18n';
import {
  fail,
  installFetch,
  ok,
  renderAppAt,
  resetTestEnvironment,
  routes,
  seedSession,
  TEST_SESSION,
} from '../test/utils';
import { MAIL_AUTH_STORAGE_KEY, readStoredSession } from './session';
import { hasSsoHint, safeReturnOrigin, SSO_HINT_COOKIE } from './sso';

const EMPTY_MAILBOX_COPY = translate('zh-CN', EMPTY_MAILBOX_COPY_KEY);

const SHARED_USER = {
  user_id: 'usr_1',
  email: 'owner@example.com',
  display_name: 'Junhui',
  account_type: 'user',
  token: TEST_SESSION.token,
  expires_at: TEST_SESSION.expiresAt,
};

function setSsoHint(): void {
  document.cookie = `${SSO_HINT_COOKIE}=1; path=/`;
}

function clearSsoHint(): void {
  document.cookie = `${SSO_HINT_COOKIE}=; Max-Age=0; path=/`;
}

beforeEach(resetTestEnvironment);

describe('shared SSO session', () => {
  it('detects only the exact non-secret SSO hint cookie', () => {
    expect(hasSsoHint('a=1; agents_im_sso=1; b=2')).toBe(true);
    expect(hasSsoHint('agents_im_sso=1')).toBe(true);
    expect(hasSsoHint('agents_im_sso=0')).toBe(false);
    expect(hasSsoHint('xagents_im_sso=1')).toBe(false);
    expect(hasSsoHint('')).toBe(false);
  });

  it('bootstraps the mail-web session from the shared agtim.io cookie', async () => {
    setSsoHint();
    const fetchMock = installFetch(
      routes({
        'GET /c/auth/session': ok(SHARED_USER),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt('/');

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe(TEST_SESSION.token);
    const sessionCall = fetchMock.mock.calls.find(([url]) => String(url) === '/c/auth/session');
    expect(sessionCall?.[1]?.headers).not.toHaveProperty('Authorization');
  });

  it('does not probe the shared session without the hint cookie', () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/');
    expect(screen.getByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('clears the local session when the shared hint cookie disappears', async () => {
    seedSession();
    setSsoHint();
    installFetch(
      routes({
        'GET /c/auth/session': ok(SHARED_USER),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt('/');
    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();

    clearSsoHint();
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
  });

  it('logout revokes the shared session on the server and clears local state', async () => {
    const user = userEvent.setup();
    seedSession();
    const fetchMock = installFetch(
      routes({
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
        'POST /c/auth/logout': ok({ logged_out: true }),
      }),
    );
    renderAppAt('/');
    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '退出登录' }));

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([url]) => String(url) === '/c/auth/logout')).toBe(true);
    });
    const logoutCall = fetchMock.mock.calls.find(([url]) => String(url) === '/c/auth/logout');
    expect(logoutCall?.[1]?.method).toBe('POST');
    expect(logoutCall?.[1]?.headers).toMatchObject({ Authorization: `Bearer ${TEST_SESSION.token}` });
  });

  it('replaces a stale local token when the shared session re-logged in elsewhere', async () => {
    seedSession({ ...TEST_SESSION, token: 'old-token' });
    setSsoHint();
    installFetch(
      routes({
        'GET /c/auth/session': ok({ ...SHARED_USER, token: 'new-shared-token' }),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt('/');

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    await waitFor(() => {
      expect(readStoredSession(window.localStorage)?.token).toBe('new-shared-token');
    });
  });

  it('ignores a delayed 401 from an old token after adopting the new shared session', async () => {
    seedSession({ ...TEST_SESSION, token: 'old-token' });
    setSsoHint();
    const handler = (_method: string, url: string, init?: RequestInit) => {
      if (url === '/c/auth/session') {
        return ok({ ...SHARED_USER, token: 'new-shared-token' });
      }
      if (url === '/c/mailbox/summary') {
        const auth = (init?.headers as Record<string, string> | undefined)?.Authorization;
        if (auth === 'Bearer old-token') {
          return new Promise<ReturnType<typeof fail>>((resolve) => {
            setTimeout(() => resolve(fail(401, 'UNAUTHENTICATED', 'token session is not active')), 20);
          });
        }
        if (auth === 'Bearer new-shared-token') {
          return ok({ mailboxes: [], quota: null });
        }
      }
      return undefined;
    };
    installFetch(handler);
    renderAppAt('/');

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    await waitFor(() => {
      expect(readStoredSession(window.localStorage)?.token).toBe('new-shared-token');
    });
    // Give the delayed old-token response time to arrive and be ignored.
    await new Promise((resolve) => setTimeout(resolve, 40));
    expect(screen.queryByRole('heading', { name: '欢迎回来' })).not.toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('new-shared-token');
  });

  it('clears the local session when both the local token and shared cookie are stale', async () => {
    seedSession({ ...TEST_SESSION, token: 'old-token' });
    setSsoHint();
    installFetch(
      routes({
        'GET /c/auth/session': fail(401, 'UNAUTHENTICATED', 'token session is not active'),
        'GET /c/mailbox/summary': fail(401, 'UNAUTHENTICATED', 'token session is not active'),
      }),
    );
    renderAppAt('/');

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    await waitFor(() => {
      expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
    });
  });

  it('re-enables shared SSO sync and shows a notice when logout fails', async () => {
    const user = userEvent.setup();
    seedSession();
    setSsoHint();
    installFetch(
      routes({
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
        'GET /c/auth/session': ok({ ...SHARED_USER, token: 'shared-new-token' }),
        'POST /c/auth/logout': fail(503, 'SERVICE_UNAVAILABLE', 'service unavailable'),
      }),
    );
    renderAppAt('/');
    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '退出登录' }));

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(await screen.findByText(translate('zh-CN', 'auth.notice.logoutFailed'))).toBeInTheDocument();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();

    // Sync was suppressed only while the revoke request was in flight; a focus
    // probe must still run and adopt the still-valid shared cookie.
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
  });
});

describe('social login return_origin safety', () => {
  it('accepts allowlisted cross-origin returns and ignores the current origin', () => {
    expect(safeReturnOrigin('https://mail.agtim.io', 'https://agtim.io')).toBe('https://mail.agtim.io/');
    expect(safeReturnOrigin('https://agtim.io', 'https://mail.agtim.io')).toBe('https://agtim.io/');
    expect(safeReturnOrigin('https://agtim.io', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('https://evil.example', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('https://mail.agtim.io/mailboxes', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('javascript:alert(1)', 'https://agtim.io')).toBeNull();
  });
});
