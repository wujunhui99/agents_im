import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../App';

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

function mockResetFlow() {
  fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), 'http://localhost').pathname;
    const method = init?.method ?? 'GET';
    if (path === '/auth/login/email-code' && method === 'POST') {
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { email: 'alice@example.test', expire_minutes: 10 },
      });
    }
    if (path === '/auth/login/with-email-code' && method === 'POST') {
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: '1001',
          email: 'alice@example.test',
          display_name: 'Alice',
          token: 'reset-token',
          expires_at: '2026-12-31T00:00:00Z',
        },
      });
    }
    if (path === '/auth/password' && method === 'POST') {
      return jsonResponse({ code: 'OK', message: 'ok', data: null });
    }
    if (path === '/conversations/seqs') {
      return jsonResponse({ code: 'OK', message: 'ok', data: { states: [] } });
    }
    if (path === '/features') {
      return jsonResponse({ passkey_enabled: false, payments_enabled: false });
    }
    return jsonResponse({ code: 'OK', message: 'ok', data: {} });
  });
}

describe('forgot password reset flow', () => {
  it('verifies the email code, then resets the password with the Bearer token', async () => {
    const user = userEvent.setup();
    mockResetFlow();
    render(<App />);

    await user.click(await screen.findByRole('button', { name: '忘记密码？' }));
    expect(screen.getByRole('heading', { name: '重置密码' })).toBeInTheDocument();

    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.click(screen.getByRole('button', { name: '发送登录验证码' }));

    expect(await screen.findByText('验证码已发送至 a***e@example.test，10 分钟内有效')).toBeInTheDocument();

    await user.type(screen.getByLabelText('邮箱验证码'), '123456');
    await user.type(screen.getByLabelText('新密码'), 'new-password-1');
    await user.type(screen.getByLabelText('确认新密码'), 'new-password-1');
    await user.click(screen.getByRole('button', { name: '重置密码' }));

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/auth/password',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ password: 'new-password-1' }),
          headers: expect.objectContaining({ Authorization: 'Bearer reset-token' }),
        }),
      ),
    );
    // The reset signs the user in with the token returned by the code exchange.
    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
  });

  it('blocks mismatched passwords and focuses the confirm field', async () => {
    const user = userEvent.setup();
    mockResetFlow();
    render(<App />);

    await user.click(await screen.findByRole('button', { name: '忘记密码？' }));
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.type(screen.getByLabelText('邮箱验证码'), '123456');
    await user.type(screen.getByLabelText('新密码'), 'new-password-1');
    await user.type(screen.getByLabelText('确认新密码'), 'different-password');
    await user.click(screen.getByRole('button', { name: '重置密码' }));

    expect(await screen.findByText('两次输入的密码不一致')).toBeInTheDocument();
    expect(screen.getByLabelText('确认新密码')).toHaveFocus();
    expect(fetchMock).not.toHaveBeenCalledWith('/auth/password', expect.anything());
  });

  it('shows a clear error when the reset endpoint is unavailable instead of faking success', async () => {
    const user = userEvent.setup();
    mockResetFlow();
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), 'http://localhost').pathname;
      if (path === '/auth/password') {
        return jsonResponse(
          { code: 'NOT_FOUND', message: 'password endpoint unavailable', data: null },
          { status: 404 },
        );
      }
      return jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          email: 'alice@example.test',
          expire_minutes: 10,
          user_id: '1001',
          display_name: 'Alice',
          token: 'reset-token',
        },
      });
    });

    render(<App />);
    await user.click(await screen.findByRole('button', { name: '忘记密码？' }));
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.type(screen.getByLabelText('邮箱验证码'), '123456');
    await user.type(screen.getByLabelText('新密码'), 'new-password-1');
    await user.type(screen.getByLabelText('确认新密码'), 'new-password-1');
    await user.click(screen.getByRole('button', { name: '重置密码' }));

    expect(screen.queryByText('密码已重置，已为你登录')).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toBeInTheDocument();
    expect(localStorage.getItem('agents_im.auth.v1')).toBeNull();
  });
});
