import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { MAIL_AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { EMPTY_AGENT_COPY } from '../components/EmptyAgentState';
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

const AUTH_USER = {
  user_id: 'usr_1',
  email: 'owner@example.com',
  display_name: 'Junhui',
  account_type: 'user',
  token: 'tok_new',
  expires_at: '2099-01-01T00:00:00Z',
};

beforeEach(resetTestEnvironment);

describe('auth screen', () => {
  it('renders the login screen by default when no session exists', () => {
    renderAppAt('/');
    expect(screen.getByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '登录' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: /Every agent gets/ })).toBeInTheDocument();
    expect(window.location.pathname).toBe('/');
  });

  it('shows public pricing, support email and legal links before login', () => {
    renderAppAt('/');

    expect(screen.getByRole('heading', { name: '公开定价' })).toBeInTheDocument();
    expect(screen.getByText('2 个免费邮箱 / Agent')).toBeInTheDocument();
    expect(screen.getByText('额外 $0.20 / 个 / 年')).toBeInTheDocument();
    expect(screen.getByText('最低 20 个 = $4.00 / 年')).toBeInTheDocument();
    expect(screen.getByText('一次性年付，不自动续费')).toBeInTheDocument();

    const support = screen.getByRole('link', { name: 'support@agtim.io' });
    expect(support).toHaveAttribute('href', 'mailto:support@agtim.io');

    const pricing = screen.getByRole('link', { name: '定价 Pricing' });
    const privacy = screen.getByRole('link', { name: '隐私政策 Privacy Policy' });
    const terms = screen.getByRole('link', { name: '服务条款 Terms of Service' });
    expect(pricing).toHaveAttribute('href', '/pricing.html');
    expect(privacy).toHaveAttribute('href', '/privacy.html');
    expect(terms).toHaveAttribute('href', '/terms.html');
    expect(screen.getByRole('link', { name: '查看完整定价' })).toHaveAttribute('href', '/pricing.html');
  });

  it('ignores an expired stored session and clears it', () => {
    seedSession({ ...TEST_SESSION, expiresAt: '2000-01-01T00:00:00Z' });
    renderAppAt('/');
    expect(screen.getByRole('heading', { name: '欢迎回来' })).toBeInTheDocument();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
  });

  it('logs in with email/password, sends device=mail-web, stores its own session and lands on the dashboard', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(
      routes({
        'POST /api/auth/login': ok(AUTH_USER),
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt('/login');

    await user.type(screen.getByLabelText('邮箱地址'), 'owner@example.com');
    await user.type(screen.getByLabelText('密码'), 'correct-horse');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([url]) => String(url) === '/api/auth/login')).toBe(true);
    });
    const loginCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/auth/login');
    const init = loginCall?.[1];
    expect(init?.method).toBe('POST');
    expect(JSON.parse(String(init?.body))).toEqual({
      email: 'owner@example.com',
      password: 'correct-horse',
      device: 'mail-web',
    });

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    expect(window.location.pathname).toBe('/');
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_new');
    expect(JSON.parse(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'tok_new',
      user: { userId: 'usr_1', email: 'owner@example.com', displayName: 'Junhui' },
    });
    // Never reuse the Agents IM session key.
    expect(window.localStorage.getItem('agents_im.auth.v1')).toBeNull();
  });

  it('shows a friendly error and stays on the login screen when credentials are rejected', async () => {
    const user = userEvent.setup();
    installFetch(
      routes({
        'POST /api/auth/login': fail(401, 'UNAUTHENTICATED', 'invalid credentials'),
      }),
    );
    renderAppAt('/login');

    await user.type(screen.getByLabelText('邮箱地址'), 'owner@example.com');
    await user.type(screen.getByLabelText('密码'), 'wrong-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText('邮箱或密码不正确，请检查后重试。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '登录' })).toBeEnabled();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
    expect(window.location.pathname).toBe('/login');
  });

  it('validates required fields before calling the API', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(routes({}));
    renderAppAt('/login');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByText('请输入邮箱地址。')).toBeInTheDocument();
    expect(screen.getByText('请输入密码。')).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('requests an email code, then logs in with the code', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(
      routes({
        'POST /api/auth/login/email-code': ok({ email: 'owner@example.com', expire_minutes: 10 }),
        'POST /api/auth/login/with-email-code': ok(AUTH_USER),
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt('/login');

    await user.click(screen.getByRole('button', { name: '验证码登录' }));
    await user.type(screen.getByLabelText('邮箱地址'), 'owner@example.com');
    await user.click(screen.getByRole('button', { name: '获取验证码' }));
    expect(await screen.findByText(/验证码已发送至 owner@example.com/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /\d+:\d{2}/ })).toBeDisabled();

    await user.type(screen.getByLabelText('邮箱验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    const codeCall = fetchMock.mock.calls.find(
      ([url]) => String(url) === '/api/auth/login/with-email-code',
    );
    expect(JSON.parse(String(codeCall?.[1]?.body))).toEqual({
      email: 'owner@example.com',
      code: '123456',
      device: 'mail-web',
    });
  });

  it('registers with display name, email code and password', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(
      routes({
        'POST /api/auth/register/email-code': ok({ email: 'new@example.com', expire_minutes: 5 }),
        'POST /api/auth/register': ok({ ...AUTH_USER, email: 'new@example.com' }),
        'GET /api/mail/agents': ok({ agents: [] }),
      }),
    );
    renderAppAt('/register');

    expect(screen.getByRole('heading', { name: '创建你的账号' })).toBeInTheDocument();
    await user.type(screen.getByLabelText('显示名称'), 'New User');
    await user.type(screen.getByLabelText('邮箱地址'), 'new@example.com');
    await user.click(screen.getByRole('button', { name: '获取验证码' }));
    expect(await screen.findByText(/验证码已发送至 new@example.com/)).toBeInTheDocument();
    await user.type(screen.getByLabelText('邮箱验证码'), '654321');
    await user.type(screen.getByLabelText('设置密码'), 'secret-pass');
    await user.click(screen.getByRole('button', { name: '创建账号' }));

    expect(await screen.findByText(EMPTY_AGENT_COPY)).toBeInTheDocument();
    const registerCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/auth/register');
    expect(JSON.parse(String(registerCall?.[1]?.body))).toEqual({
      email: 'new@example.com',
      email_verification_code: '654321',
      password: 'secret-pass',
      display_name: 'New User',
      device: 'mail-web',
    });
    expect(window.location.pathname).toBe('/');
  });
});
