import { screen } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { readStoredSession } from '../auth/session';
import { EMPTY_AGENT_COPY } from '../components/EmptyAgentState';
import { fail, installFetch, ok, renderAppAt, resetTestEnvironment, routes } from '../test/utils';

const VALID_CODE = 'A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8S9t0UvW';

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
  it('exchanges a Google login code on the same origin and enters the dashboard', async () => {
    const fetchMock = installFetch(
      routes({
        'POST /auth/google/exchange': ok(AUTH_USER),
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt(`/auth/google/complete?code=${VALID_CODE}`);

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_oauth');
    expect(window.location.pathname).toBe('/');
    const exchange = fetchMock.mock.calls.find(([url]) => String(url) === '/auth/google/exchange');
    expect(exchange).toBeTruthy();
    expect(exchange?.[1]?.method).toBe('POST');
    expect(JSON.parse(String(exchange?.[1]?.body))).toEqual({ code: VALID_CODE });
    expect(exchange?.[1]?.headers).not.toHaveProperty('Authorization');
    expect(fetchMock.mock.calls.some(([url]) => String(url) === '/api/auth/google/exchange')).toBe(false);
  });

  it('exchanges a GitHub login code and stores the session', async () => {
    installFetch(
      routes({
        'POST /auth/github/exchange': ok({ ...AUTH_USER, token: 'tok_github' }),
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt(`/auth/github/complete?code=${VALID_CODE}`);

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_github');
    expect(window.location.pathname).toBe('/');
  });

  it('shows a readable callback error without calling exchange', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/auth/google/complete?error=access_denied');

    expect(await screen.findByRole('alert')).toHaveTextContent('已取消授权登录。');
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('rejects a missing code locally', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/auth/github/complete');
    expect(await screen.findByRole('alert')).toHaveTextContent('缺少登录凭证，请重新使用 GitHub 登录。');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('rejects a malformed code locally', async () => {
    const fetchMock = installFetch(routes({}));
    renderAppAt('/auth/github/complete?code=not-a-real-code');
    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效，请重新登录。');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('shows an expired or replayed code error from the exchange endpoint', async () => {
    installFetch(
      routes({
        'POST /auth/google/exchange': fail(401, 'UNAUTHENTICATED', 'login code is invalid or expired'),
      }),
    );
    renderAppAt(`/auth/google/complete?code=${VALID_CODE}`);

    expect(await screen.findByRole('alert')).toHaveTextContent('登录凭证无效或已过期，请重新登录。');
    expect(window.location.pathname).toBe('/auth/google/complete');
  });
});
