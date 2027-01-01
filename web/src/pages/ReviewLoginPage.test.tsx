import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../App';
import { AuthProvider } from '../auth/AuthContext';
import { AUTH_STORAGE_KEY, readStoredSession } from '../auth/session';
import { ReviewLoginPage, reviewerRedirectTarget } from './ReviewLoginPage';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function testAccountResponse(overrides: Record<string, unknown> = {}) {
  return {
    code: 'OK',
    message: 'ok',
    data: {
      user_id: 'hum_reviewer_public',
      email: 'reviewer@example.test',
      display_name: 'Reviewer Test',
      account_type: 'test',
      token: 'reviewer-token',
      expires_at: '2099-01-01T00:00:00Z',
      ...overrides,
    },
  };
}

function renderPage(navigate = vi.fn()) {
  render(
    <AuthProvider>
      <ReviewLoginPage navigate={navigate} />
    </AuthProvider>,
  );
  return navigate;
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  window.history.replaceState({}, '', '/review-login');
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  sessionStorage.clear();
});

describe('ReviewLoginPage', () => {
  it('renders accessible email and password labels', () => {
    renderPage();
    expect(screen.getByRole('heading', { name: '评审账号登录' })).toBeInTheDocument();
    expect(screen.getByLabelText('邮箱')).toHaveAttribute('type', 'email');
    expect(screen.getByLabelText('密码')).toHaveAttribute('type', 'password');
    expect(screen.getByRole('button', { name: '登录' })).toBeInTheDocument();
  });

  it('submits to /c/auth/login/reviewer, stores the session, and redirects to a safe return_to', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>(async () => jsonResponse(testAccountResponse()));
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', '/review-login?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1%26state%3Ds1');
    const navigate = renderPage();

    await user.type(screen.getByLabelText('邮箱'), '  reviewer@example.test ');
    await user.type(screen.getByLabelText('密码'), 'reviewer-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() => expect(navigate).toHaveBeenCalledWith('/c/auth/oauth/authorize?client_id=mcp_1&state=s1'));
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith(
      '/c/auth/login/reviewer',
      expect.objectContaining({
        method: 'POST',
        headers: expect.not.objectContaining({ Authorization: expect.any(String) }),
        body: JSON.stringify({ email: 'reviewer@example.test', password: 'reviewer-password', device: 'web' }),
      }),
    );
    const session = readStoredSession();
    expect(session?.token).toBe('reviewer-token');
    expect(session?.user.email).toBe('reviewer@example.test');
    expect(session?.user.accountType).toBe('test');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).not.toContain('reviewer-password');
  });

  it('falls back to / when return_to is unsafe or absent', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>(async () => jsonResponse(testAccountResponse()));
    vi.stubGlobal('fetch', fetcher);
    window.history.replaceState({}, '', `/review-login?return_to=${encodeURIComponent('https://evil.example/oauth/authorize')}`);
    const navigate = renderPage();

    await user.type(screen.getByLabelText('邮箱'), 'reviewer@example.test');
    await user.type(screen.getByLabelText('密码'), 'reviewer-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() => expect(navigate).toHaveBeenCalledWith('/'));
    expect(readStoredSession()?.token).toBe('reviewer-token');
    expect(reviewerRedirectTarget('', 'https://agtim.io')).toBe('/');
    expect(reviewerRedirectTarget('?return_to=%2Fadmin', 'https://agtim.io')).toBe('/');
  });

  it('shows a generic error on rejected credentials without storing a session', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'UNAUTHENTICATED', message: 'invalid email or password', data: null },
        { status: 401 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    const navigate = renderPage();

    await user.type(screen.getByLabelText('邮箱'), 'reviewer@example.test');
    await user.type(screen.getByLabelText('密码'), 'wrong-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('邮箱或密码错误');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
  });

  it('shows a generic error when a non-test/admin account is returned and never stores it', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(testAccountResponse({ account_type: 'admin', token: 'admin-token' })),
    );
    vi.stubGlobal('fetch', fetcher);
    const navigate = renderPage();

    await user.type(screen.getByLabelText('邮箱'), 'reviewer@example.test');
    await user.type(screen.getByLabelText('密码'), 'reviewer-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('邮箱或密码错误');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
  });

  it('shows a readable rate-limit error without storing a session', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        { code: 'RATE_LIMITED', message: 'too many login attempts, please try again later', data: null },
        { status: 429 },
      ),
    );
    vi.stubGlobal('fetch', fetcher);
    renderPage();

    await user.type(screen.getByLabelText('邮箱'), 'reviewer@example.test');
    await user.type(screen.getByLabelText('密码'), 'reviewer-password');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('尝试次数过多，请稍后再试');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });

  it('validates required fields without calling the API', async () => {
    const user = userEvent.setup();
    const fetcher = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetcher);
    renderPage();

    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('请输入邮箱');
    await user.type(screen.getByLabelText('邮箱'), 'reviewer@example.test');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('请输入密码');
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('is reachable at /review-login without exposing the normal login page', () => {
    window.history.replaceState({}, '', '/review-login');
    render(<App />);
    expect(screen.getByRole('heading', { name: '评审账号登录' })).toBeInTheDocument();
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('密码')).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: '登录 Agents IM' })).not.toBeInTheDocument();
  });
});
