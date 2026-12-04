import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '../auth/AuthContext';
import { AgentAuthPage } from './AgentAuthPage';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

describe('AgentAuthPage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    localStorage.clear();
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.history.replaceState({}, '', '/agent/register');
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    window.history.replaceState({}, '', '/');
  });

  it('registers an agent and shows the one-time client secret', async () => {
    const user = userEvent.setup();
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          user_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
          email: 'agent@example.com',
          account_type: 'agent',
          client_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
          client_secret: 'agts_one_time_secret',
          scopes: 'mcp:message.read',
          email_verified: false,
          expire_minutes: 10,
        },
      }),
    );

    render(
      <AuthProvider>
        <AgentAuthPage />
      </AuthProvider>,
    );

    expect(screen.getByRole('heading', { name: '注册 Agent' })).toBeInTheDocument();
    await user.type(screen.getByLabelText('Agent 邮箱'), 'agent@example.com');
    await user.type(screen.getByLabelText('Agent 名称'), 'Research Agent');
    await user.type(screen.getByLabelText('密码'), 'test-password');
    await user.click(screen.getByRole('button', { name: '注册 Agent' }));

    expect(await screen.findByText('agts_one_time_secret')).toBeInTheDocument();
    expect(screen.getByText('客户端凭证（secret 只显示这一次）')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '验证 Agent 邮箱' })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/agent/auth/register',
      expect.objectContaining({
        method: 'POST',
        body: expect.stringContaining('"display_name":"Research Agent"'),
      }),
    );
  });
});
