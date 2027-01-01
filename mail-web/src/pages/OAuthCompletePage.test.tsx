import { screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { readStoredSession } from '../auth/session';
import { EMPTY_MAILBOX_COPY_KEY } from '../components/EmptyMailboxState';
import { translate } from '../i18n';
import { fail, installFetch, ok, renderAppAt, resetTestEnvironment, routes } from '../test/utils';

const EMPTY_MAILBOX_COPY = translate('zh-CN', EMPTY_MAILBOX_COPY_KEY);

const VALID_CODE = 'provider-code-from-google';
const VALID_STATE = 'state-abc123';

const AUTH_USER = {
  user_id: 'usr_oauth',
  email: 'oauth@example.com',
  display_name: 'OAuth User',
  account_type: 'user',
  token: 'tok_oauth',
  expires_at: '2099-01-01T00:00:00Z',
};

beforeEach(resetTestEnvironment);

describe('OAuth complete page', () => {
  it('exchanges a Google code and state on the same origin and enters the dashboard', async () => {
    const fetchMock = installFetch(
      routes({
        'POST /c/auth/google/exchange': ok(AUTH_USER),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt(`/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_oauth');
    expect(window.location.pathname).toBe('/');
    expect(window.location.search).toBe('');
    const exchange = fetchMock.mock.calls.find(([url]) => String(url) === '/c/auth/google/exchange');
    expect(exchange).toBeTruthy();
    expect(exchange?.[1]?.method).toBe('POST');
    expect(JSON.parse(String(exchange?.[1]?.body))).toEqual({ code: VALID_CODE, state: VALID_STATE });
    expect(exchange?.[1]?.headers).not.toHaveProperty('Authorization');
  });

  it('exchanges a GitHub code and state and stores the session', async () => {
    installFetch(
      routes({
        'POST /c/auth/github/exchange': ok({ ...AUTH_USER, token: 'tok_github' }),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt(`/c/auth/github/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_github');
    expect(window.location.pathname).toBe('/');
  });

  it('shows a readable callback error without calling exchange when state is missing', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/c/auth/google/complete?error=access_denied');

    expect(await screen.findByRole('alert')).toHaveTextContent('已取消授权登录。');
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('posts the provider error with code/state and shows the mapped error', async () => {
    const fetchMock = installFetch(
      routes({
        'POST /c/auth/google/exchange': fail(400, 'INVALID_ARGUMENT', 'access_denied'),
      }),
    );
    renderAppAt(`/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}&error=access_denied`);

    expect(await screen.findByRole('alert')).toHaveTextContent('已取消授权登录。');
    const exchange = fetchMock.mock.calls.find(([url]) => String(url) === '/c/auth/google/exchange');
    expect(JSON.parse(String(exchange?.[1]?.body))).toEqual({
      code: VALID_CODE,
      state: VALID_STATE,
      error: 'access_denied',
    });
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(window.location.search).toBe('');
  });

  it('rejects a missing code or state locally', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/c/auth/github/complete');
    expect(await screen.findByRole('alert')).toHaveTextContent('缺少登录凭证，请重新使用 GitHub 登录。');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('rejects an overlong code locally', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt(`/c/auth/github/complete?code=${'x'.repeat(513)}&state=${VALID_STATE}`);
    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效，请重新登录。');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('shows an expired or replayed state error from the exchange endpoint', async () => {
    installFetch(
      routes({
        'POST /c/auth/google/exchange': fail(401, 'UNAUTHENTICATED', 'login state is invalid or expired'),
      }),
    );
    renderAppAt(`/c/auth/google/complete?code=${VALID_CODE}&state=${VALID_STATE}`);

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效或已过期，请重新登录。');
    await waitFor(() => expect(window.location.pathname).toBe('/c/auth/google/complete'));
    expect(window.location.search).toBe('');
  });
});
