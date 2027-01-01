import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../App';
import { AUTH_STORAGE_KEY } from '../auth/session';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

const fetchMock = vi.fn();

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  fetchMock.mockReset();
  vi.stubGlobal('fetch', fetchMock);
});

function mockLoginFlow() {
  fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), 'http://localhost').pathname;
    const method = init?.method ?? 'GET';
    if (path === '/c/auth/login/email-code' && method === 'POST') {
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { email: 'alice@example.test', expire_minutes: 10 },
      });
    }
    if (path === '/c/auth/login/with-email-code' && method === 'POST') {
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: '1001',
          email: 'alice@example.test',
          display_name: 'Alice',
          token: 'login-token',
          expires_at: '2026-12-31T00:00:00Z',
        },
      });
    }
    if (path === '/features') {
      return jsonResponse({ passkey_enabled: false, payments_enabled: false });
    }
    return jsonResponse({ code: 'OK', message: 'ok', data: { states: [] } });
  });
}

describe('email-code login flow', () => {
  it('sends a login code and signs in with the email verification code', async () => {
    const user = userEvent.setup();
    mockLoginFlow();
    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.click(screen.getByRole('button', { name: '发送验证码' }));

    expect(await screen.findByText('如果该邮箱已注册，验证码已发送至 a***e@example.test，10 分钟内有效')).toBeInTheDocument();

    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/c/auth/login/with-email-code',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ email: 'alice@example.test', code: '123456', device: 'web' }),
        }),
      ),
    );
    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    expect(JSON.parse(localStorage.getItem(AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({ token: 'login-token' });
    const requestedPaths = fetchMock.mock.calls.map(([input]) => new URL(String(input), 'http://localhost').pathname);
    expect(requestedPaths).not.toContain('/c/auth/login');
    expect(requestedPaths).not.toContain('/c/auth/password');
  });

  it('shows a localized error for an invalid email code without storing a session', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), 'http://localhost').pathname;
      if (path === '/c/auth/login/with-email-code') {
        return jsonResponse(
          { code: 'UNAUTHENTICATED', message: 'email verification code is invalid or expired', data: null },
          { status: 401 },
        );
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: {} });
    });

    render(<App />);
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.type(screen.getByLabelText('验证码'), '000000');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('邮箱或验证码错误');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });
});
