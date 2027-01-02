import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { MAIL_AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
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

const EMPTY_MAILBOX_COPY = translate('zh-CN', EMPTY_MAILBOX_COPY_KEY);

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
    expect(
      screen.getByRole('heading', { level: 1, name: /每个 Agent，都该拥有一个真正的收件箱/ }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe('/');
  });

  it('shows public pricing, support email and legal links before login', () => {
    renderAppAt('/');

    expect(screen.getByRole('heading', { name: '公开定价' })).toBeInTheDocument();
    expect(screen.getByText('每账号共 3 个免费邮箱（每个免费后缀 1 个）')).toBeInTheDocument();
    expect(screen.getByText('@agtim.io 邮箱不免费')).toBeInTheDocument();
    expect(screen.getByText('额外邮箱 $0.20 / 个 / 年')).toBeInTheDocument();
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

  it('removes password login and register UI and offers Google, GitHub, email code and Passkey', () => {
    renderAppAt('/');

    expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('设置密码')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '密码登录' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '立即注册' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: '注册' })).not.toBeInTheDocument();
    expect(screen.getByLabelText('邮箱验证码')).toBeInTheDocument();

    const origin = window.location.origin;
    const returnTo = encodeURIComponent(`${origin}/`);
    expect(screen.getByRole('button', { name: '使用 Google 登录' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '使用 GitHub 登录' })).toBeInTheDocument();
    expect(returnTo).toBeTruthy();
    expect(screen.getByRole('link', { name: '使用 Passkey 登录（agtim.io 共享登录）' })).toHaveAttribute(
      'href',
      `https://agtim.io/login?return_to=${returnTo}`,
    );
    expect(screen.getByRole('link', { name: '前往 agtim.io 注册' })).toHaveAttribute(
      'href',
      'https://agtim.io/register?signup_origin=mail.agtim.io',
    );
  });

  it('starts Google login through the JSON start endpoint and follows authorization_url', async () => {
    const user = userEvent.setup();
    const origin = window.location.origin;
    const returnTo = encodeURIComponent(`${origin}/`);
    const fetchMock = installFetch(
      routes({
        [`GET /c/auth/google/start?return_to=${returnTo}`]: {
          status: 200,
          body: {
            authorization_url: 'https://accounts.google.com/o/oauth2/v2/auth?state=s',
            expires_at: '2099-01-01T00:00:00Z',
          },
        },
      }),
    );
    renderAppAt('/');
    await user.click(screen.getByRole('button', { name: '使用 Google 登录' }));
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        `/c/auth/google/start?return_to=${returnTo}`,
        expect.objectContaining({ method: 'GET', credentials: 'same-origin' }),
      ),
    );
  });

  it('validates required fields before calling the API', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(routes({}));
    renderAppAt('/login');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByText('请输入邮箱地址。')).toBeInTheDocument();
    expect(screen.getByText('请输入邮箱验证码。')).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('requests an email code, then logs in with the code and shared device slot', async () => {
    const user = userEvent.setup();
    const fetchMock = installFetch(
      routes({
        'POST /c/auth/login/email-code': ok({ email: 'owner@example.com', expire_minutes: 10 }),
        'POST /c/auth/login/with-email-code': ok(AUTH_USER),
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );
    renderAppAt('/login');

    await user.type(screen.getByLabelText('邮箱地址'), 'owner@example.com');
    await user.click(screen.getByRole('button', { name: '获取验证码' }));
    expect(await screen.findByText(/验证码已发送至 owner@example.com/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /\d+:\d{2}/ })).toBeDisabled();

    await user.type(screen.getByLabelText('邮箱验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();
    const codeCall = fetchMock.mock.calls.find(
      ([url]) => String(url) === '/c/auth/login/with-email-code',
    );
    expect(JSON.parse(String(codeCall?.[1]?.body))).toEqual({
      email: 'owner@example.com',
      code: '123456',
      device: 'web',
    });
    expect(window.location.pathname).toBe('/');
    expect(readStoredSession(window.localStorage)?.token).toBe('tok_new');
    expect(JSON.parse(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'tok_new',
      user: { userId: 'usr_1', email: 'owner@example.com', displayName: 'Junhui' },
    });
    // Never reuse the Agents IM session key; SSO travels through the cookie.
    expect(window.localStorage.getItem('agents_im.auth.v1')).toBeNull();
  });

  it('shows a friendly error and stays on the login screen when the code is rejected', async () => {
    const user = userEvent.setup();
    installFetch(
      routes({
        'POST /c/auth/login/with-email-code': fail(401, 'UNAUTHENTICATED', 'invalid code'),
      }),
    );
    renderAppAt('/login');

    await user.type(screen.getByLabelText('邮箱地址'), 'owner@example.com');
    await user.type(screen.getByLabelText('邮箱验证码'), '000000');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText('验证码不正确或已过期，请重新获取。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '登录' })).toBeEnabled();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
    expect(window.location.pathname).toBe('/login');
  });
});
