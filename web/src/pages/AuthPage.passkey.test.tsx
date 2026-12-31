import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AuthPage } from '../App';
import { AuthProvider, useAuth } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY } from '../auth/session';
import { I18nProvider, setLocale } from '../i18n';

const passkeyMocks = vi.hoisted(() => ({
  supported: true,
  enabled: true,
  login: vi.fn(),
  isCancelled: vi.fn(),
}));

vi.mock('../utils/passkey', () => ({
  isPasskeySupported: () => passkeyMocks.supported,
  isPasskeyCancelled: (error: unknown) => passkeyMocks.isCancelled(error),
  runPasskeyLogin: (...args: unknown[]) => passkeyMocks.login(...args),
  runPasskeyRegistration: vi.fn(),
}));

vi.mock('../api/features', () => ({
  fetchFeatureFlags: vi.fn(async () => ({
    get payments_enabled() {
      return false;
    },
    get passkey_enabled() {
      return passkeyMocks.enabled;
    },
  })),
}));

// AuthContext 仍会构造 passkey API client；这里只需要它不发起真实请求。
vi.mock('../api/passkey', () => ({
  createPasskeyApi: () => ({
    beginLogin: vi.fn(),
    finishLogin: vi.fn(),
    beginRegistration: vi.fn(),
    finishRegistration: vi.fn(),
    list: vi.fn(),
    rename: vi.fn(),
    revoke: vi.fn(),
  }),
}));

function renderPage() {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <AuthProvider>
        <AuthPage />
      </AuthProvider>
    </I18nProvider>,
  );
}

const authResponse = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice',
  account_type: 'user',
  token: 'passkey-token',
  expires_at: '2026-04-30T12:00:00Z',
};

describe('AuthPage passkey login', () => {
  beforeEach(() => {
    localStorage.clear();
    setLocale('zh-CN');
    passkeyMocks.supported = true;
    passkeyMocks.enabled = true;
    passkeyMocks.login.mockReset();
    passkeyMocks.isCancelled.mockReset().mockReturnValue(false);
  });

  afterEach(() => {
    localStorage.clear();
  });

  it('shows the passkey entry only when supported and enabled', async () => {
    renderPage();
    expect(await screen.findByRole('button', { name: '使用通行密钥登录' })).toBeInTheDocument();
  });

  it('hides the entry when the browser does not support WebAuthn', async () => {
    passkeyMocks.supported = false;
    renderPage();
    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '使用通行密钥登录' })).not.toBeInTheDocument();
  });

  it('hides the entry when the server disables passkeys', async () => {
    passkeyMocks.enabled = false;
    renderPage();
    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    await Promise.resolve();
    expect(screen.queryByRole('button', { name: '使用通行密钥登录' })).not.toBeInTheDocument();
  });

  it('logs in with a passkey and keeps the email-code fallback available', async () => {
    const user = userEvent.setup();
    passkeyMocks.login.mockResolvedValue(authResponse);
    renderPage();

    await user.click(await screen.findByRole('button', { name: '使用通行密钥登录' }));

    expect(passkeyMocks.login).toHaveBeenCalledTimes(1);
    const stored = localStorage.getItem(AUTH_STORAGE_KEY);
    expect(stored).toContain('passkey-token');
    // 邮箱验证码表单仍在，下一次仍可用另一条路径登录。
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('验证码')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '发送验证码' })).toBeInTheDocument();
  });

  it('shows a cancellation message and keeps email-code fallback', async () => {
    const user = userEvent.setup();
    const cancelled = new Error('cancelled');
    cancelled.name = 'NotAllowedError';
    passkeyMocks.login.mockRejectedValue(cancelled);
    passkeyMocks.isCancelled.mockReturnValue(true);
    renderPage();

    await user.click(await screen.findByRole('button', { name: '使用通行密钥登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('已取消通行密钥登录，仍可使用邮箱验证码登录');
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });

  it('shows a failure message without submitting the email-code form', async () => {
    const user = userEvent.setup();
    passkeyMocks.login.mockRejectedValue(new Error('verification failed'));
    renderPage();
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');

    await user.click(await screen.findByRole('button', { name: '使用通行密钥登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('通行密钥登录失败，请使用邮箱验证码登录');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });
});

// 保证 AuthProvider 的 value 在测试里确实包含 passkey 方法（类型层面的回归）。
function Probe() {
  const { loginWithPasskey } = useAuth();
  return <span>{typeof loginWithPasskey}</span>;
}

describe('AuthProvider passkey surface', () => {
  it('exposes loginWithPasskey', () => {
    render(
      <I18nProvider>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </I18nProvider>,
    );
    expect(screen.getByText('function')).toBeInTheDocument();
  });
});
