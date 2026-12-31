import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App';
import { CONSOLE_AUTH_STORAGE_KEY } from './auth/session';
import { setLocale } from './i18n';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: init?.status ?? 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function fetchPath(input: RequestInfo | URL): string {
  if (typeof input === 'string') {
    return input;
  }
  if (input instanceof URL) {
    return input.pathname;
  }
  return input.url;
}

function adminSession(overrides: Record<string, unknown> = {}) {
  return {
    token: 'admin-token',
    expiresAt: '2099-01-01T00:00:00Z',
    user: {
      userId: 'hum_admin',
      email: 'admin@agenticim.xyz',
      displayName: 'Admin',
      accountType: 'admin',
    },
    ...overrides,
  };
}

function dashboardResponse() {
  return jsonResponse({
    code: 'OK',
    message: 'ok',
    data: {
      totals: { users: 1, conversations: 0, messages: 0 },
      dailyNewHumanUsers: [],
      recentConversations: [],
    },
  });
}

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  setLocale('zh-CN');
  localStorage.clear();
  document.cookie = 'agents_im_sso=; Max-Age=0; path=/';
  fetchMock = vi.fn(async () => jsonResponse({ code: 'OK', message: 'ok', data: {} }));
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  setLocale('zh-CN');
});

describe('standalone admin console login', () => {
  it('offers administrator password login with email-code fallback and no OAuth, registration, or passkey', () => {
    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('密码')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: '密码登录' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: '验证码登录' })).toHaveAttribute('aria-selected', 'false');
    expect(screen.getByRole('button', { name: '登录' })).toBeInTheDocument();
    expect(screen.queryByLabelText('验证码')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '发送验证码' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(screen.queryByText(/Google|GitHub/)).not.toBeInTheDocument();
    expect(screen.queryByText(/注册/)).not.toBeInTheDocument();
    expect(screen.queryByText(/通行密钥|Passkey/i)).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('signs in an administrator with email and password', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/auth/login/admin-password') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: 'hum_admin',
              email: 'admin@agenticim.xyz',
              display_name: 'Admin',
              account_type: 'admin',
              token: 'admin-token',
              expires_at: '2099-01-01T00:00:00Z',
            },
          }),
        );
      }
      if (path === '/api/admin/dashboard') {
        return Promise.resolve(dashboardResponse());
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);
    await user.type(screen.getByLabelText('邮箱'), 'admin@agenticim.xyz');
    await user.type(screen.getByLabelText('密码'), 'correct-horse');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('heading', { name: 'Agents IM Admin', level: 1 })).toBeInTheDocument();
    expect(screen.getByText('admin@agenticim.xyz')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/login/admin-password',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'admin@agenticim.xyz', password: 'correct-horse', device: 'web' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/admin/dashboard',
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: 'Bearer admin-token' }),
      }),
    );
    expect(JSON.parse(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'admin-token',
      user: { email: 'admin@agenticim.xyz', accountType: 'admin' },
    });
    expect(localStorage.getItem('agents_im.auth.v1')).toBeNull();
  });

  it('sends an email code and signs in an administrator into the admin console', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/auth/login/email-code') {
        return Promise.resolve(
          jsonResponse({ code: 'OK', message: 'ok', data: { email: 'admin@agenticim.xyz', expire_minutes: 10 } }),
        );
      }
      if (path === '/api/auth/login/with-email-code') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: 'hum_admin',
              email: 'admin@agenticim.xyz',
              display_name: 'Admin',
              account_type: 'admin',
              token: 'admin-token',
              expires_at: '2099-01-01T00:00:00Z',
            },
          }),
        );
      }
      if (path === '/api/admin/dashboard') {
        return Promise.resolve(dashboardResponse());
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);
    await user.type(screen.getByLabelText('邮箱'), 'admin@agenticim.xyz');
    await user.click(screen.getByRole('tab', { name: '验证码登录' }));
    await user.click(screen.getByRole('button', { name: '发送验证码' }));
    expect(await screen.findByText(/验证码已发送至/)).toBeInTheDocument();
    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('heading', { name: 'Agents IM Admin', level: 1 })).toBeInTheDocument();
    expect(screen.getByText('admin@agenticim.xyz')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/login/with-email-code',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'admin@agenticim.xyz', code: '123456', device: 'web' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/admin/dashboard',
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: 'Bearer admin-token' }),
      }),
    );
    expect(JSON.parse(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'admin-token',
      user: { email: 'admin@agenticim.xyz', accountType: 'admin' },
    });
    expect(localStorage.getItem('agents_im.auth.v1')).toBeNull();
  });

  it('rejects a non-admin account without storing a session or calling admin APIs', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/auth/login/admin-password') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: 'hum_user',
              email: 'alice@example.test',
              display_name: 'Alice',
              account_type: 'user',
              token: 'user-token',
            },
          }),
        );
      }
      if (path === '/api/auth/logout') {
        return Promise.resolve(jsonResponse({ code: 'OK', message: 'ok', data: { logged_out: true } }));
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.type(screen.getByLabelText('密码'), 'correct-horse');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText('该账号不是管理员账号，无法登录管理后台。')).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/logout',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer user-token' }),
      }),
    );
    expect(fetchMock).not.toHaveBeenCalledWith('/api/admin/dashboard', expect.anything());
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin', level: 1 })).not.toBeInTheDocument();
  });

  it('does not auto-adopt the main-web localStorage session or the shared SSO cookie', () => {
    localStorage.setItem(
      'agents_im.auth.v1',
      JSON.stringify({
        token: 'main-web-token',
        user: {
          userId: 'hum_admin',
          email: 'admin@agenticim.xyz',
          displayName: 'Admin',
          accountType: 'admin',
        },
      }),
    );
    document.cookie = 'agents_im_sso=1; path=/';

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin', level: 1 })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(localStorage.getItem('agents_im.auth.v1')).not.toBeNull();
  });

  it('restores an explicit console session from console storage only', async () => {
    localStorage.setItem(CONSOLE_AUTH_STORAGE_KEY, JSON.stringify(adminSession()));
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/admin/dashboard') {
        return Promise.resolve(dashboardResponse());
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    expect(await screen.findByRole('heading', { name: 'Agents IM Admin', level: 1 })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/admin/dashboard',
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: 'Bearer admin-token' }),
      }),
    );
    expect(fetchMock).not.toHaveBeenCalledWith('/api/auth/session', expect.anything());
  });

  it('clears only the console session and revokes the token on logout', async () => {
    const user = userEvent.setup();
    localStorage.setItem(CONSOLE_AUTH_STORAGE_KEY, JSON.stringify(adminSession()));
    localStorage.setItem('agents_im.auth.v1', JSON.stringify({ token: 'main-token' }));
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/admin/dashboard') {
        return Promise.resolve(dashboardResponse());
      }
      if (path === '/api/auth/logout') {
        return Promise.resolve(jsonResponse({ code: 'OK', message: 'ok', data: { logged_out: true } }));
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);
    await screen.findByRole('heading', { name: 'Agents IM Admin', level: 1 });
    await user.click(screen.getByRole('button', { name: '退出登录' }));

    expect(await screen.findByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
    expect(localStorage.getItem('agents_im.auth.v1')).not.toBeNull();
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/auth/logout',
        expect.objectContaining({
          method: 'POST',
          headers: expect.objectContaining({ Authorization: 'Bearer admin-token' }),
        }),
      );
    });
  });

  it('returns to login with a notice when the console session is rejected by the API', async () => {
    localStorage.setItem(CONSOLE_AUTH_STORAGE_KEY, JSON.stringify(adminSession()));
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/api/admin/dashboard') {
        return Promise.resolve(
          jsonResponse({ code: 'UNAUTHENTICATED', message: 'token expired', data: null }, { status: 401 }),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    expect(await screen.findByText('登录已过期，请重新登录。')).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
  });

  it('discards a stored non-admin console session', () => {
    localStorage.setItem(
      CONSOLE_AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'user-token',
        user: { userId: 'hum_user', email: 'alice@example.test', displayName: 'Alice', accountType: 'user' },
      }),
    );

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
