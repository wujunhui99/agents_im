import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { vi } from 'vitest';
import type {} from 'vitest/jsdom';
import App from './App';
import type { UserProfile, UserProfilePatch } from './api/user';
import type { WebSocketFactory, WebSocketLike } from './api/websocketClient';
import { AUTH_STORAGE_KEY, type AuthSession } from './auth/session';
import { PENDING_LOGIN_RETURN_KEY, navigateBackAfterLogin } from './auth/returnTo';
import { I18nProvider, setLocale } from './i18n';

vi.mock('./auth/returnTo', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./auth/returnTo')>();
  return { ...actual, navigateBackAfterLogin: vi.fn() };
});

afterEach(() => {
  setLocale('zh-CN');
});

function resolveImports(css: string, baseDir: string): string {
  return css.replace(/@import\s+"([^"]+)";/g, (_match, path) => {
    const resolved = `${baseDir}/${path.replace(/^\.\//, '')}`;
    try {
      return resolveImports(readFileSync(resolved, 'utf8'), resolved.replace(/\/[^/]+$/, ''));
    } catch {
      return '';
    }
  });
}

const stylesCss = resolveImports(readFileSync('src/styles.css', 'utf8'), 'src');

const initialProfile: UserProfile = {
  user_id: '1001',
  email: 'alice@example.test',
  display_name: 'Alice',
  name: 'Alice',
  gender: 'female',
  birth_date: '1996-05-02',
  region: 'Shanghai',
  account_type: 'user',
  created_at: '2026-04-29T12:00:00Z',
  updated_at: '2026-04-29T12:00:00Z',
};

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

function storeSession(overrides?: Partial<AuthSession>) {
  const session: AuthSession = {
    token: 'test-token',
    user: {
      userId: '1001',
      email: 'alice@example.test',
      displayName: 'Alice Chen',
      gender: 'female',
      birth_date: '1996-05-02',
      region: 'Shanghai',
    },
    ...overrides,
  };

  localStorage.setItem(AUTH_STORAGE_KEY, JSON.stringify(session));
  return session;
}

function emptySeqsResponse() {
  return jsonResponse({ code: 'OK', message: 'ok', data: { states: [] } });
}

function emptyFriendRequestsResponse() {
  return jsonResponse({ code: 'OK', message: 'ok', data: { incoming: [], outgoing: [] } });
}

function pendingResponse() {
  return new Promise<Response>(() => {});
}

class FakeWebSocket implements WebSocketLike {
  readyState = 1;
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent<string | ArrayBuffer>) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  sent: string[] = [];

  send(data: string | ArrayBuffer) {
    if (typeof data !== 'string') {
      throw new Error('JSON test socket received a binary frame');
    }
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
  }

  emitClose(code: number, reason: string) {
    this.readyState = 3;
    this.onclose?.({ code, reason } as CloseEvent);
  }
}

function createFakeWebSocketFactory() {
  const sockets: FakeWebSocket[] = [];
  const factory: WebSocketFactory = () => {
    const socket = new FakeWebSocket();
    sockets.push(socket);
    return socket;
  };
  return { sockets, factory };
}

function fetchPath(input: RequestInfo | URL) {
  if (typeof input === 'string') {
    return input;
  }
  if (input instanceof URL) {
    return `${input.pathname}${input.search}`;
  }
  return input.url;
}

function fetchMethod(init: RequestInit | undefined) {
  return init?.method ?? 'GET';
}

function countFetchCalls(mock: { mock: { calls: unknown[][] } }, path: string, method = 'GET') {
  return mock.mock.calls.filter(
    ([input, init]) => fetchPath(input as RequestInfo | URL) === path && fetchMethod(init as RequestInit | undefined) === method,
  ).length;
}

function installAppStyles(extraCss = '') {
  const style = document.createElement('style');
  style.dataset.testStyle = 'app-shell';
  style.textContent = `${stylesCss}\n${extraCss}`;
  document.head.append(style);
  return style;
}

function removeInstalledStyles() {
  document.head.querySelectorAll('style[data-test-style="app-shell"]').forEach((style) => style.remove());
}

function setTestLocation(url: string) {
  jsdom.reconfigure({ url });
}

function resetTestLocation() {
  setTestLocation('http://localhost:3000/');
}

function getTabPanel(label: string) {
  const panel = screen
    .getAllByRole('tabpanel', { hidden: true })
    .find((candidate) => candidate.getAttribute('aria-label') === label);

  expect(panel).toBeDefined();
  return panel as HTMLElement;
}

describe('Auth flow', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    fetchMock.mockReset();
    vi.mocked(navigateBackAfterLogin).mockReset();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    sessionStorage.clear();
    removeInstalledStyles();
    resetTestLocation();
  });

  it('shows a WeChat-style login page before authentication and saves the login token', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/login/email-code' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: { email: 'alice@example.test', expire_minutes: 10 },
          }),
        );
      }
      if (path === '/auth/login/with-email-code' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: '1001',
              email: 'alice@example.test',
              display_name: 'Alice Chen',
              avatar_media_id: 'med_avatar_1',
              avatar_url: '/media/avatars/med_avatar_1',
              token: 'login-token',
              expires_at: '2026-04-30T12:00:00Z',
            },
          }),
        );
      }
      return Promise.resolve(emptySeqsResponse());
    });

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /消息/i })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: '使用 Google 登录' })).toHaveAttribute('href', '/auth/google/start');
    expect(screen.getByRole('link', { name: '使用 GitHub 登录' })).toHaveAttribute('href', '/auth/github/start');
    expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();

    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.click(screen.getByRole('button', { name: '发送验证码' }));
    expect(await screen.findByText('如果该邮箱已注册，验证码已发送至 a***e@example.test，10 分钟内有效')).toBeInTheDocument();
    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    // 登录前不再探测账号是否存在：避免向客户端泄露“邮箱已注册”。
    expect(fetchMock).not.toHaveBeenCalledWith(expect.stringContaining('/users/exists'), expect.anything());
    expect(fetchMock).toHaveBeenCalledWith(
      '/auth/login/with-email-code',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'alice@example.test', code: '123456' }),
      }),
    );
    expect(JSON.parse(localStorage.getItem(AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'login-token',
      user: {
        email: 'alice@example.test',
        displayName: 'Alice Chen',
        avatarMediaId: 'med_avatar_1',
        avatarUrl: '/media/avatars/med_avatar_1',
      },
    });

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(await screen.findByRole('img', { name: 'Alice Chen 头像' })).toHaveAttribute('src', '/media/avatars/med_avatar_1');
  });

  it('returns to the OAuth authorize page after a login started by /oauth/authorize', async () => {
    const user = userEvent.setup();
    setTestLocation(
      'https://agenticim.xyz/login?return_to=%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1%26state%3Ds1',
    );
    vi.mocked(navigateBackAfterLogin).mockReturnValue('/oauth/authorize?client_id=mcp_1&state=s1');
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/login/with-email-code' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: '1001',
              email: 'alice@example.test',
              display_name: 'Alice Chen',
              token: 'login-token',
              expires_at: '2026-04-30T12:00:00Z',
            },
          }),
        );
      }
      return Promise.resolve(emptySeqsResponse());
    });

    render(<App />);

    await user.type(screen.getByLabelText('邮箱'), 'alice@example.test');
    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() => expect(navigateBackAfterLogin).toHaveBeenCalledTimes(1));
    expect(JSON.parse(localStorage.getItem(AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'login-token',
    });
  });

  it('returns an already signed-in browser from /login to the OAuth authorize page', async () => {
    const authorize = 'https://agtim.io/oauth/authorize?client_id=mcp_1&state=s1';
    setTestLocation(`https://agtim.io/login?return_to=${encodeURIComponent(authorize)}`);
    storeSession();
    vi.mocked(navigateBackAfterLogin).mockReturnValue('/oauth/authorize?client_id=mcp_1&state=s1');

    render(<App />);

    await waitFor(() => expect(navigateBackAfterLogin).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('tab', { name: /消息/i })).not.toBeInTheDocument();
  });

  it('remembers the OAuth authorize target before starting Google/GitHub login', async () => {
    const user = userEvent.setup();
    const authorize = 'https://agtim.io/oauth/authorize?client_id=mcp_1&state=s1';
    setTestLocation(`https://agtim.io/login?return_to=${encodeURIComponent(authorize)}`);

    render(<App />);

    const google = screen.getByRole('link', { name: '使用 Google 登录' });
    expect(google).toHaveAttribute('href', '/auth/google/start');
    google.addEventListener('click', (event) => event.preventDefault());
    await user.click(google);
    expect(sessionStorage.getItem(PENDING_LOGIN_RETURN_KEY)).toBe(
      '/oauth/authorize?client_id=mcp_1&state=s1',
    );
  });

  it('shows a uniform login error without probing whether the email exists', async () => {
    const user = userEvent.setup();
    setTestLocation('https://agenticim.xyz/');
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/login/with-email-code' && method === 'POST') {
        return Promise.resolve(
          new Response(
            JSON.stringify({ code: 'UNAUTHENTICATED', message: 'email verification code is invalid or expired', data: null }),
            { status: 401, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin' })).not.toBeInTheDocument();

    await user.type(screen.getByLabelText('邮箱'), 'missing@example.test');
    await user.type(screen.getByLabelText('验证码'), '000000');
    await user.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByText('邮箱或验证码错误')).toBeInTheDocument();
    expect(screen.queryByText('email verification code is invalid or expired')).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalledWith(expect.stringContaining('/users/exists'), expect.anything());
  });

  it('registers a new account and enters the four-tab shell', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/register/email-code' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: { email: 'new_user@example.com', expire_minutes: 10 },
          }),
        );
      }
      if (path === '/auth/register' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              user_id: '2002',
              email: 'new_user@example.com',
              token: 'register-token',
              expires_at: '2026-04-30T12:00:00Z',
            },
          }),
        );
      }
      if (path === '/conversations/seqs?conversationIds=') {
        return Promise.resolve(emptySeqsResponse());
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    await user.click(screen.getByRole('button', { name: '注册账号' }));
    expect(screen.getByRole('heading', { name: '注册 Agents IM' })).toBeInTheDocument();
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('验证码')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '发送验证码' })).toBeInTheDocument();

    await user.type(screen.getByLabelText('邮箱'), 'new_user@example.com');
    await user.type(screen.getByLabelText('昵称'), 'New User');
    await user.click(screen.getByRole('button', { name: '发送验证码' }));
    expect(await screen.findByText('验证码已发送至 n***r@example.com，10 分钟内有效')).toBeInTheDocument();
    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: '注册并登录' }));

    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /我的/i })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/auth/register/email-code',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'new_user@example.com' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/auth/register',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({
          email: 'new_user@example.com',
          email_verification_code: '123456',
          display_name: 'New User',
        }),
      }),
    );
    expect(JSON.parse(localStorage.getItem(AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      token: 'register-token',
      user: { email: 'new_user@example.com', displayName: 'New User' },
    });
  });

  it('offers email-code/OAuth login without any password or reset entry', () => {
    render(<App />);

    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('验证码')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '发送验证码' })).toBeInTheDocument();
    expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: '使用 Google 登录' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '使用 GitHub 登录' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '忘记密码？' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: '重置密码' })).not.toBeInTheDocument();
  });

  it('renders the isolated admin console for an authenticated admin route', async () => {
    window.history.pushState({}, '', '/admin');
    storeSession({
      user: {
        userId: '9001',
        email: 'admin@example.test',
        displayName: 'Admin',
        accountType: 'admin',
      },
    });
    fetchMock.mockResolvedValue(
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: {
          totals: {
            users: 1,
            conversations: 0,
            messages: 0,
          },
          recentConversations: [],
        },
      }),
    );

    render(<App />);

    expect(await screen.findByRole('heading', { name: 'Agents IM Admin' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /消息/i })).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/admin/dashboard',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer test-token' }),
      }),
    );
    window.history.pushState({}, '', '/');
  });

  it('requires login at the management system host root before loading admin APIs', async () => {
    setTestLocation('https://console.agtim.io/');

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '注册账号' })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalledWith('/admin/dashboard', expect.anything());
  });

  it('shows Google/GitHub admin login with console return_to and keeps the admin gate', () => {
    setTestLocation('https://console.agtim.io/');

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    const returnTo = encodeURIComponent('https://console.agtim.io');
    expect(screen.getByRole('link', { name: '使用 Google 登录' })).toHaveAttribute(
      'href',
      `/auth/google/start?return_to=${returnTo}`,
    );
    expect(screen.getByRole('link', { name: '使用 GitHub 登录' })).toHaveAttribute(
      'href',
      `/auth/github/start?return_to=${returnTo}`,
    );
    expect(screen.queryByRole('button', { name: '注册账号' })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalledWith('/admin/dashboard', expect.anything());
  });

  it('keeps the admin-only gate for non-admin sessions on the console host', () => {
    setTestLocation('https://console.agtim.io/');
    storeSession({
      user: {
        userId: '1001',
        email: 'alice@example.test',
        displayName: 'Alice',
        accountType: 'user',
      },
    });

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM Admin' })).toBeInTheDocument();
    expect(screen.getByText('请使用管理员账号登录管理后台')).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin' })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalledWith('/admin/dashboard', expect.anything());
  });

  it.each([
    'ms.agenticim.xyz',
    'ms.agtim.xyz',
    'admin.agtim.xyz',
    'admin.agenticim.xyz',
  ])('does not use the retired host %s as an in-app admin route', (host) => {
    setTestLocation(`https://${host}/`);

    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin' })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('renders the isolated admin console for the management system host root', async () => {
    setTestLocation('https://console.agtim.io/');
    storeSession({
      user: {
        userId: '9001',
        email: 'admin@example.test',
        displayName: 'Admin',
        accountType: 'admin',
      },
    });
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/admin/dashboard') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              totals: {
                users: 1,
                conversations: 0,
                messages: 0,
              },
              recentConversations: [],
            },
          }),
        );
      }
      if (path === '/conversations/seqs?conversationIds=') {
        return Promise.resolve(emptySeqsResponse());
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    expect(await screen.findByRole('heading', { name: 'Agents IM Admin' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /消息/i })).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/admin/dashboard',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer test-token' }),
      }),
    );
  });

  it('labels management system user result columns with headers', async () => {
    // 管理台导航/标题已 i18n；该用例断言英文文案，显式固定 en-US。
    setLocale('en-US');
    const user = userEvent.setup();
    setTestLocation('https://console.agtim.io/');
    storeSession({
      user: {
        userId: '9001',
        email: 'admin@example.test',
        displayName: 'Admin',
        accountType: 'admin',
      },
    });
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/admin/dashboard') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              totals: {
                users: 1,
                conversations: 0,
                messages: 0,
              },
              recentConversations: [],
            },
          }),
        );
      }
      if (path === '/admin/users?query=&limit=20') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              users: [
                {
                  userId: '1001',
                  email: 'alice@example.test',
                  displayName: 'Alice',
                  name: 'Alice',
                  gender: 'female',
                  birthDate: '1996-05-02',
                  region: 'Shanghai',
                  accountType: 'user',
                  createdAt: '2026-04-29T12:00:00Z',
                  updatedAt: '2026-04-30T12:00:00Z',
                },
              ],
            },
          }),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);
    await screen.findByRole('heading', { name: 'Agents IM Admin' });
    await user.click(screen.getByRole('button', { name: 'Users' }));

    expect(await screen.findByRole('columnheader', { name: 'Display name' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Email' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Type' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Profile' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Created / Updated' })).toBeInTheDocument();
  });

  it('keeps the primary domain root on the normal authenticated app shell', async () => {
    setTestLocation('https://agenticim.xyz/');
    storeSession();
    fetchMock.mockResolvedValue(emptySeqsResponse());

    render(<App />);

    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /消息/i })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Agents IM Admin' })).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith('/conversations/seqs?conversationIds=', expect.anything());
  });

  it('blocks registration submit until email and verification code are present', async () => {
    const user = userEvent.setup();

    render(<App />);

    await user.click(screen.getByRole('button', { name: '注册账号' }));
    const submitButton = screen.getByRole('button', { name: '注册并登录' });

    expect(submitButton).toBeDisabled();

    await user.type(screen.getByLabelText('昵称'), 'New User');

    expect(submitButton).toBeDisabled();

    await user.type(screen.getByLabelText('邮箱'), 'new_user@example.com');

    expect(submitButton).toBeDisabled();

    await user.type(screen.getByLabelText('验证码'), '123456');
    await user.click(screen.getByRole('checkbox'));

    expect(submitButton).toBeEnabled();
  });

  it('shows Chinese validation, loading, and success states when sending a registration email code', async () => {
    const user = userEvent.setup();
    let resolveEmailCodeRequest: ((response: Response) => void) | undefined;
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/register/email-code' && method === 'POST') {
        return new Promise<Response>((resolve) => {
          resolveEmailCodeRequest = resolve;
        });
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    await user.click(screen.getByRole('button', { name: '注册账号' }));
    await user.click(screen.getByRole('button', { name: '发送验证码' }));

    expect(screen.getByRole('alert')).toHaveTextContent('请输入邮箱后再发送验证码');
    expect(fetchMock).not.toHaveBeenCalled();

    await user.type(screen.getByLabelText('邮箱'), 'new_user@example.com');
    await user.click(screen.getByRole('button', { name: '发送验证码' }));

    expect(screen.getByRole('button', { name: '发送中' })).toBeDisabled();

    act(() => {
      resolveEmailCodeRequest?.(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { email: 'new_user@example.com', expire_minutes: 10 },
        }),
      );
    });

    expect(await screen.findByText('验证码已发送至 n***r@example.com，10 分钟内有效')).toBeInTheDocument();
  });

  it('shows Chinese errors for send-code and registration failures', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/auth/register/email-code' && method === 'POST') {
        return Promise.resolve(
          jsonResponse(
            {
              code: 'INVALID_ARGUMENT',
              message: '邮箱格式不正确',
              data: null,
            },
            { status: 400 },
          ),
        );
      }
      if (path === '/auth/register' && method === 'POST') {
        return Promise.resolve(
          jsonResponse(
            {
              code: 'INVALID_ARGUMENT',
              message: '验证码错误或已过期',
              data: null,
            },
            { status: 400 },
          ),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    await user.click(screen.getByRole('button', { name: '注册账号' }));
    await user.type(screen.getByLabelText('邮箱'), 'bad-email');
    await user.click(screen.getByRole('button', { name: '发送验证码' }));

    // 本地先做邮箱格式校验，不发无意义的验证码请求。
    expect(await screen.findByRole('alert')).toHaveTextContent('邮箱格式不正确');

    await user.clear(screen.getByLabelText('邮箱'));
    await user.type(screen.getByLabelText('邮箱'), 'new_user@example.com');
    await user.type(screen.getByLabelText('昵称'), 'New User');
    await user.type(screen.getByLabelText('验证码'), '999999');
    await user.click(screen.getByRole('checkbox'));
    await user.click(screen.getByRole('button', { name: '注册并登录' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('提交的信息有误，请检查后重试');
  });

  it('logs out and returns to the login page', async () => {
    const user = userEvent.setup();
    storeSession();
    fetchMock.mockResolvedValue(emptySeqsResponse());

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(screen.getAllByText('Alice Chen').length).toBeGreaterThan(0);

    await user.click(screen.getByRole('button', { name: '退出登录' }));
    const dialog = await screen.findByRole('alertdialog', { name: '退出登录？' });
    await user.click(within(dialog).getByRole('button', { name: '确认退出' }));

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });

  it('redirects a kicked session to login with a business prompt after a protected API auth failure', async () => {
    storeSession({ token: 'old-device-token' });
    fetchMock.mockResolvedValueOnce(
      jsonResponse(
        {
          code: 'UNAUTHENTICATED',
          message: 'invalid or missing bearer token',
          data: null,
        },
        { status: 401 },
      ),
    );

    render(<App />);

    expect(await screen.findByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('账号已在其他设备登录，请重新登录');
    expect(screen.queryByText('invalid or missing bearer token')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /消息/i })).not.toBeInTheDocument();
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });

  it('redirects a kicked session to login when the WebSocket is closed as session replaced', async () => {
    storeSession({ token: 'old-device-token' });
    fetchMock.mockResolvedValue(emptySeqsResponse());
    const { sockets, factory } = createFakeWebSocketFactory();

    render(<App webSocketToken="old-device-token" webSocketUrl="ws://127.0.0.1/ws" webSocketFactory={factory} />);

    await waitFor(() => expect(sockets).toHaveLength(1));
    act(() => {
      sockets[0].emitClose(4001, 'session replaced');
    });

    expect(await screen.findByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('账号已在其他设备登录，请重新登录');
    expect(localStorage.getItem(AUTH_STORAGE_KEY)).toBeNull();
  });
});

describe('WeChat-inspired app shell', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    localStorage.clear();
    storeSession();
    fetchMock.mockReset();
    fetchMock.mockResolvedValue(emptySeqsResponse());
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    removeInstalledStyles();
    resetTestLocation();
  });

  it('renders the three primary tabs', async () => {
    render(<App />);

    expect(screen.getByRole('tab', { name: /消息/i })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /联系人/i })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /我的/i })).toBeInTheDocument();
    expect(screen.getAllByRole('tab')).toHaveLength(3);
    expect(screen.queryByRole('tab', { name: /组织/i })).not.toBeInTheDocument();
    await waitFor(() => expect(fetchMock).toHaveBeenCalledWith('/conversations/seqs?conversationIds=', expect.anything()));
  });

  it('reflects the active tab and interface language in document.title', async () => {
    const user = userEvent.setup();
    render(
      <I18nProvider initialLocale="zh-CN">
        <App />
      </I18nProvider>,
    );

    expect(await screen.findByText('暂无会话')).toBeInTheDocument();
    expect(document.title).toBe('消息 · Agents IM');

    await user.click(screen.getByRole('tab', { name: '联系人' }));
    await waitFor(() => expect(document.title).toBe('联系人 · Agents IM'));

    await user.click(screen.getByRole('tab', { name: '我的' }));
    await waitFor(() => expect(document.title).toBe('我的 · Agents IM'));
  });

  it('defines a desktop shell breakpoint that expands beyond the mobile phone frame', () => {
    expect(stylesCss).toContain('@media (min-width: 900px)');
    expect(stylesCss).toMatch(/@media \(min-width: 900px\)[\s\S]*\.app-shell\s*{[\s\S]*place-items:\s*stretch/);
    expect(stylesCss).toMatch(/@media \(min-width: 900px\)[\s\S]*\.phone-frame\s*{[\s\S]*width:\s*100%/);
    expect(stylesCss).toMatch(/@media \(min-width: 900px\)[\s\S]*\.content-area\s*{[\s\S]*max-width:\s*none/);
  });

  it('renders the desktop rail plus a two-pane messages layout at >=1024px', async () => {
    vi.stubGlobal(
      'matchMedia',
      vi.fn((query: string) => ({
        matches: query.includes('min-width: 768px') || query.includes('min-width: 1024px'),
        media: query,
        onchange: null,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        addListener: vi.fn(),
        removeListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    );

    render(<App />);

    expect(await screen.findByRole('complementary', { name: '主导航' })).toBeInTheDocument();
    const rail = screen.getByRole('complementary', { name: '主导航' });
    expect(within(rail).getByRole('button', { name: '消息' })).toBeInTheDocument();
    expect(within(rail).getByRole('button', { name: '联系人' })).toBeInTheDocument();
    expect(within(rail).getByRole('button', { name: '我的' })).toBeInTheDocument();

    // The conversation list and the detail pane coexist on desktop.
    expect(document.querySelector('.messages-list-pane')).not.toBeNull();
    expect(document.querySelector('.messages-detail-pane')).not.toBeNull();
    expect(document.querySelector('.messages-detail-empty')).not.toBeNull();

    expect(stylesCss).toMatch(/@media \(min-width: 1024px\)[\s\S]*\.app-frame\s*{[\s\S]*grid-template-columns:/);
    expect(stylesCss).toMatch(/@media \(min-width: 1024px\)[\s\S]*\.md-navigation-bar\s*{[\s\S]*display:\s*none/);
  });

  it('keeps stacked page cards at their intrinsic height inside the scrollable mobile viewport', () => {
    expect(stylesCss).toMatch(/\.page-stack\s*>\s*\.md-card\s*{[\s\S]*flex-shrink:\s*0/);
  });

  it('defaults to the real messages page and switches pages from the bottom navigation', async () => {
    const user = userEvent.setup();
    render(<App />);

    expect(screen.getByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    expect(await screen.findByText('暂无会话')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    expect(screen.getByRole('tabpanel', { name: '联系人' })).toBeInTheDocument();
    expect(screen.getByText('新的朋友')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(screen.getByRole('tabpanel', { name: '我的' })).toBeInTheDocument();
    expect(screen.getAllByText(/alice@example.test/).length).toBeGreaterThan(0);
  });

  it('hides inactive kept-alive tab panels so previous page content cannot remain visible', async () => {
    const user = userEvent.setup();
    installAppStyles(`
      .tab-panel[hidden] {
        display: flex !important;
      }
    `);
    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    expect(screen.getByRole('tabpanel', { name: '联系人' })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(screen.getByRole('tabpanel', { name: '我的' })).toBeInTheDocument();

    const messagesPanel = getTabPanel('消息');
    const contactsPanel = getTabPanel('联系人');
    const mePanel = getTabPanel('我的');
    const inactivePanels = [messagesPanel, contactsPanel];

    expect(mePanel).toHaveAttribute('data-active', 'true');
    expect(mePanel).not.toHaveAttribute('hidden');
    expect(mePanel).not.toHaveAttribute('aria-hidden');
    expect(mePanel).not.toHaveAttribute('inert');
    expect(getComputedStyle(mePanel).visibility).toBe('visible');
    expect(within(mePanel).getAllByText(/alice@example.test/).length).toBeGreaterThan(0);

    for (const panel of inactivePanels) {
      expect(panel).toHaveAttribute('data-active', 'false');
      expect(panel).toHaveAttribute('hidden');
      expect(panel).toHaveAttribute('aria-hidden', 'true');
      expect(panel).toHaveAttribute('inert');
      expect(getComputedStyle(panel).position).toBe('absolute');
      expect(getComputedStyle(panel).visibility).toBe('hidden');
      expect(getComputedStyle(panel).pointerEvents).toBe('none');
      expect(getComputedStyle(panel).overflow).toBe('hidden');
    }
    expect(stylesCss).toMatch(/\.tab-panel\[hidden\]\s*{[\s\S]*display:\s*none\s*!important/);
    expect(stylesCss).toMatch(/\.tab-panel\[data-active="false"\][\s\S]*visibility:\s*hidden/);
    expect(stylesCss).toMatch(/\.tab-panel\[data-active="false"\][\s\S]*pointer-events:\s*none/);
  });

  it('keeps the loaded contacts tab state when switching away and back without refetching friends or requests', async () => {
    const user = userEvent.setup();
    const blockedRefetch = pendingResponse();
    fetchMock.mockReset();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      if (path === '/conversations/seqs?conversationIds=') {
        return Promise.resolve(emptySeqsResponse());
      }
      if (path === '/friends' && fetchMethod(init) === 'GET') {
        if (countFetchCalls(fetchMock, '/friends') === 1) {
          return Promise.resolve(
            jsonResponse({
              code: 'OK',
              message: 'ok',
              data: {
                friends: [
                  {
                    user_id: '1001',
                    friend_id: '2002',
                    status: 'accepted',
                    is_friend: true,
                    friend: {
                      user_id: '2002',
                      email: 'bob@example.test',
                      display_name: 'Bob Lin',
                      name: 'Bob Lin',
                      gender: '',
                      birth_date: '',
                      region: 'Hangzhou',
                    },
                    created_at: '2026-04-29T12:00:00Z',
                    updated_at: '2026-04-29T12:00:00Z',
                  },
                ],
              },
            }),
          );
        }
        return blockedRefetch;
      }
      if (path === '/friends/requests' && fetchMethod(init) === 'GET') {
        if (countFetchCalls(fetchMock, '/friends/requests') === 1) {
          return Promise.resolve(
            jsonResponse({
              code: 'OK',
              message: 'ok',
              data: {
                incoming: [
                  {
                    user_id: '2003',
                    friend_id: '1001',
                    status: 'pending',
                    is_friend: false,
                    profile: {
                      user_id: '2003',
                      email: 'carol@example.test',
                      display_name: 'Carol Wu',
                      name: 'Carol Wu',
                      gender: '',
                      birth_date: '',
                      region: '',
                    },
                    created_at: '2026-04-29T12:10:00Z',
                    updated_at: '2026-04-29T12:10:00Z',
                  },
                ],
                outgoing: [],
              },
            }),
          );
        }
        return blockedRefetch;
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    const friendsRegion = screen.getByRole('region', { name: '好友列表' });
    expect(await within(friendsRegion).findByRole('button', { name: '和 Bob Lin 聊天' })).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: '同意 Carol Wu' })).toBeInTheDocument();
    await user.type(screen.getByLabelText('按邮箱搜索用户'), 'cached@example.test');

    await user.click(screen.getByRole('tab', { name: /消息/i }));
    await user.click(screen.getByRole('tab', { name: /联系人/i }));

    expect(within(screen.getByRole('region', { name: '好友列表' })).getByRole('button', { name: '和 Bob Lin 聊天' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '同意 Carol Wu' })).toBeInTheDocument();
    expect(screen.getByLabelText('按邮箱搜索用户')).toHaveValue('cached@example.test');
    expect(countFetchCalls(fetchMock, '/friends')).toBe(1);
    expect(countFetchCalls(fetchMock, '/friends/requests')).toBe(1);
  });

  it('keeps the loaded messages tab state when switching away and back without refetching conversation seqs', async () => {
    const user = userEvent.setup();
    const blockedRefetch = pendingResponse();
    fetchMock.mockReset();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      if (path === '/conversations/seqs?conversationIds=' && fetchMethod(init) === 'GET') {
        if (countFetchCalls(fetchMock, '/conversations/seqs?conversationIds=') === 1) {
          return Promise.resolve(
            jsonResponse({
              code: 'OK',
              message: 'ok',
              data: {
                states: [
                  {
                    conversationId: 'single:1001:2002',
                    maxSeq: 1,
                    hasReadSeq: 1,
                    unreadCount: 0,
                    maxSeqTime: 1777464300000,
                    lastMessage: {
                      serverMsgId: 'srv-cache-1',
                      clientMsgId: 'client-cache-1',
                      conversationId: 'single:1001:2002',
                      seq: 1,
                      senderId: '2002',
                      receiverId: '1001',
                      groupId: '',
                      chatType: 'single',
                      contentType: 'text',
                      content: 'cached conversation preview',
                      sendTime: 1777464300000,
                      createdAt: 1777464300000,
                    },
                  },
                ],
              },
            }),
          );
        }
        return blockedRefetch;
      }
      if (path === '/conversations/single%3A1001%3A2002/messages?fromSeq=1&limit=50&order=asc' && fetchMethod(init) === 'GET') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              conversationId: 'single:1001:2002',
              messages: [
                {
                  serverMsgId: 'srv-cache-1',
                  clientMsgId: 'client-cache-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  groupId: '',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'cached conversation preview',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              ],
            },
          }),
        );
      }
      if (path === '/friends' && fetchMethod(init) === 'GET') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              friends: [
                {
                  user_id: '1001',
                  friend_id: '2002',
                  status: 'accepted',
                  is_friend: true,
                  friend: {
                    user_id: '2002',
                    email: 'bob@example.test',
                    display_name: 'Bob Lin',
                    name: 'Bob Lin',
                  },
                  created_at: '2026-04-29T12:00:00Z',
                  updated_at: '2026-04-29T12:00:00Z',
                },
              ],
            },
          }),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${path}`));
    });

    render(<App />);

    const row = await screen.findByRole('button', { name: /Bob Lin/ });
    expect(within(row).getByText('cached conversation preview')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.click(screen.getByRole('tab', { name: /消息/i }));

    expect(within(screen.getByRole('button', { name: /Bob Lin/ })).getByText('cached conversation preview')).toBeInTheDocument();
    expect(countFetchCalls(fetchMock, '/conversations/seqs?conversationIds=')).toBe(1);
  });

  it('keeps the production three-tab shell without retired placeholder entries', async () => {
    render(<App />);

    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['消息', '联系人', '我的']);
  });

  it('falls retired non-product deep links back to the messages tab', async () => {
    window.history.pushState({}, '', '/legacy-retired-route');
    render(<App />);

    expect(await screen.findByRole('tabpanel', { name: '消息' })).toBeInTheDocument();
  });

  it('edits mutable profile fields from the me page through the user API adapter', async () => {
    const user = userEvent.setup();
    const patchCurrentUser = vi.fn(async (payload: UserProfilePatch) => ({
      ...initialProfile,
      ...payload,
      updated_at: '2026-04-29T12:30:00Z',
    }));
    const userApi = {
      getCurrentUser: vi.fn(async () => initialProfile),
      emailExists: vi.fn(async (email: string) => ({ email, exists: true })),
      getPublicProfileByEmail: vi.fn(async () => initialProfile),
      patchCurrentUser,
      patchCurrentUserAvatar: vi.fn(async () => initialProfile),
    };

    render(<App initialUser={initialProfile} userApi={userApi} />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));

    expect(screen.queryByText('user_id')).not.toBeInTheDocument();
    expect(screen.queryByText('1001')).not.toBeInTheDocument();
    expect(screen.getByText('邮箱：alice@example.test')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: '个人资料详情' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '编辑个人资料' }));
    await user.clear(screen.getByLabelText('昵称'));
    await user.type(screen.getByLabelText('昵称'), 'Alice Chen');
    await user.click(screen.getByRole('combobox', { name: '国家或地区' }));
    await user.type(screen.getByLabelText('搜索国家或地区'), '中国');
    await user.click(screen.getByRole('option', { name: '中国' }));
    await user.clear(screen.getByLabelText('生日'));
    await user.type(screen.getByLabelText('生日'), '1995-05-02');
    await user.click(screen.getByRole('button', { name: '保存' }));

    expect(patchCurrentUser).toHaveBeenCalledWith({
      display_name: 'Alice Chen',
      gender: 'female',
      birth_date: '1995-05-02',
      region: 'CN',
    });
    expect((await screen.findAllByText('Alice Chen')).length).toBeGreaterThan(0);
    expect(screen.getByText('国家或地区：中国')).toBeInTheDocument();
  });

  it('keeps an uploaded avatar visible after remounting from the persisted session', async () => {
    const user = userEvent.setup();
    const uploadedProfile: UserProfile = {
      ...initialProfile,
      display_name: 'Alice Chen',
      name: 'Alice Chen',
      avatar_media_id: 'med_avatar_2',
      avatar_url: '/media/avatars/med_avatar_2',
    };
    const patchCurrentUserAvatar = vi.fn(async () => uploadedProfile);
    const userApi = {
      getCurrentUser: vi.fn(async () => uploadedProfile),
      emailExists: vi.fn(async (email: string) => ({ email, exists: true })),
      getPublicProfileByEmail: vi.fn(async () => uploadedProfile),
      patchCurrentUser: vi.fn(async () => uploadedProfile),
      patchCurrentUserAvatar,
    };

    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/media/uploads' && method === 'POST') {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            mediaId: 'med_avatar_2',
            objectKey: 'users/1001/media/med_avatar_2/avatar.jpg',
            uploadUrl: 'https://storage.test/upload/avatar',
            expiresAt: 1777550400000,
          },
        });
      }
      if (path === 'https://storage.test/upload/avatar' && method === 'PUT') {
        return new Response(null, { status: 200 });
      }
      if (path === '/media/uploads/med_avatar_2/complete' && method === 'POST') {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            media: {
              mediaId: 'med_avatar_2',
              ownerUserId: '1001',
              bucket: 'agents-im-media',
              objectKey: 'users/1001/media/med_avatar_2/avatar.jpg',
              sha256: '',
              contentType: 'image/jpeg',
              sizeBytes: 1024,
              originalFilename: 'avatar.jpg',
              purpose: 'avatar',
              status: 'ready',
              createdAt: '2026-05-06T10:00:00Z',
              updatedAt: '2026-05-06T10:00:00Z',
            },
          },
        });
      }
      return emptySeqsResponse();
    });

    const firstRender = render(<App userApi={userApi} />);
    await user.click(screen.getByRole('tab', { name: /我的/i }));

    await user.upload(screen.getByLabelText('上传头像'), new File([new Uint8Array(1024)], 'avatar.jpg', { type: 'image/jpeg' }));

    await waitFor(() => expect(patchCurrentUserAvatar).toHaveBeenCalledWith('med_avatar_2'));
    expect(JSON.parse(localStorage.getItem(AUTH_STORAGE_KEY) ?? '{}')).toMatchObject({
      user: {
        avatarMediaId: 'med_avatar_2',
        avatarUrl: '/media/avatars/med_avatar_2',
      },
    });

    firstRender.unmount();
    render(<App userApi={userApi} />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(await screen.findByRole('img', { name: 'Alice Chen 头像' })).toHaveAttribute('src', '/media/avatars/med_avatar_2');
  });

  it('searches users by email and sends add-friend through real APIs', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { friends: [] },
        }),
      )
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            user_id: '2002',
            email: 'bob@example.test',
            display_name: 'Bob Lin',
            name: 'Bob Lin',
            gender: '',
            birth_date: '',
            region: '',
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friendship: {
              user_id: '1001',
              friend_id: '2002',
              status: 'accepted',
              is_friend: true,
              created_at: '2026-04-29T12:00:00Z',
              updated_at: '2026-04-29T12:00:00Z',
            },
            created: true,
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                friend: {
                  user_id: '2002',
                  email: 'bob@example.test',
                  display_name: 'Bob',
                  name: 'Bob',
                  gender: '',
                  birth_date: '',
                  region: '',
                },
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      );

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.type(screen.getByLabelText('按邮箱搜索用户'), 'bob@example.test');
    await user.click(screen.getByRole('button', { name: '搜索用户' }));

    const searchRegion = screen.getByRole('region', { name: '邮箱搜索' });
    await waitFor(() => expect(screen.getAllByRole('status').map((node) => node.textContent).join(' ')).toContain('找到 Bob Lin'));
    expect(within(searchRegion).getByText('bob')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '添加好友 bob' }));

    await waitFor(() => expect(screen.getAllByRole('status').map((node) => node.textContent).join(' ')).toContain('已添加好友：Bob Lin'));
    expect(screen.getByRole('button', { name: '已添加' })).toBeDisabled();
    expect(fetchMock).toHaveBeenCalledWith('/users/bob%40example.test', expect.objectContaining({ method: 'GET' }));
    expect(fetchMock).toHaveBeenCalledWith(
      '/friends',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ user_id: '2002' }),
      }),
    );
    expect(screen.queryByText('2002')).not.toBeInTheDocument();
    expect((await screen.findAllByText('Bob Lin')).length).toBeGreaterThan(0);
  });




  it('renders direct conversation peer names from embedded friend profiles instead of unknown contacts', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            states: [
              {
                conversationId: 'single:1001:2002',
                maxSeq: 1,
                hasReadSeq: 0,
                unreadCount: 1,
                maxSeqTime: 1777464300000,
                lastMessage: {
                  serverMsgId: 'srv-existing-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'hello from Bob',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { messages: [] },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                friend: {
                  user_id: '2002',
                  email: 'bob@example.test',
                  display_name: 'Bob Lin',
                  name: 'Bob Lin',
                  gender: 'male',
                  birth_date: '',
                  region: 'Hangzhou',
                },
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      );

    render(<App />);

    expect(await screen.findByText('Bob Lin')).toBeInTheDocument();
    expect(screen.queryByText('未知联系人')).not.toBeInTheDocument();
    await user.click(screen.getByText('Bob Lin'));
    expect(await screen.findByRole('heading', { name: 'Bob Lin', level: 2 })).toBeInTheDocument();
  });

  it('keeps new friendships pending until the other user accepts', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(jsonResponse({ code: 'OK', message: 'ok', data: { friends: [] } }))
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            user_id: '2002',
            email: 'bob@example.test',
            display_name: 'Bob Lin',
            name: 'Bob Lin',
            gender: 'male',
            birth_date: '',
            region: '',
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friendship: {
              user_id: '1001',
              friend_id: '2002',
              status: 'pending',
              is_friend: false,
              created_at: '2026-04-29T12:00:00Z',
              updated_at: '2026-04-29T12:00:00Z',
            },
            created: true,
          },
        }),
      );

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.type(screen.getByLabelText('按邮箱搜索用户'), 'bob@example.test');
    await user.click(screen.getByRole('button', { name: '搜索用户' }));
    await screen.findByText('Bob Lin');

    await user.click(screen.getByRole('button', { name: '添加好友 bob' }));

    await waitFor(() => expect(screen.getAllByRole('status').map((node) => node.textContent).join(' ')).toContain('已发送好友申请'));
    expect(screen.getByRole('button', { name: '等待对方确认' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: '和 Bob Lin 聊天' })).not.toBeInTheDocument();
  });

  it('shows profile labels and gender values in Chinese on the me page', async () => {
    const user = userEvent.setup();
    render(<App initialUser={initialProfile} />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));

    expect(screen.getByText('邮箱：alice@example.test')).toBeInTheDocument();
    expect(screen.getByText('国家或地区：Shanghai')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: '个人资料详情' })).not.toBeInTheDocument();
    expect(screen.queryByText('identifier')).not.toBeInTheDocument();
    expect(screen.queryByText('display_name')).not.toBeInTheDocument();
    expect(screen.queryByText('gender')).not.toBeInTheDocument();
    expect(screen.queryByText('region')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '编辑个人资料' }));
    expect(screen.getByLabelText('昵称')).toBeInTheDocument();
    expect(screen.getByLabelText('性别')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: '国家或地区' })).toBeInTheDocument();
  });

  it('opens feedback from Me as a dedicated route and returns with browser back', async () => {
    const user = userEvent.setup();
    render(<App initialUser={initialProfile} />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    expect(screen.getByRole('tabpanel', { name: '我的' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: '意见反馈表单' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '反馈' }));

    expect(window.location.pathname).toBe('/feedback');
    expect(await screen.findByRole('heading', { name: '反馈' })).toBeInTheDocument();
    expect(await screen.findByRole('region', { name: '意见反馈表单' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /我的/i })).not.toBeInTheDocument();

    act(() => {
      window.history.back();
    });

    await waitFor(() => expect(window.location.pathname).toBe('/profile'));
    expect(await screen.findByRole('tabpanel', { name: '我的' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /我的/i })).toBeInTheDocument();
  });

  it('opens the credit ledger from Me as a dedicated route and returns with browser back', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/features') {
        // /features returns the flags directly (not the API envelope).
        return Promise.resolve(jsonResponse({ payments_enabled: true }));
      }
      if (path.startsWith('/credit/balance')) {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              account: {
                account_id: 'acc_1',
                owner_type: 'user',
                owner_id: '1001',
                currency: 'USD',
                total_amount: '20.0000',
                available_amount: '20.0000',
                permanent_available: '20.0000',
                expiring_available: '0.0000',
                frozen_amount: '0.0000',
                used_amount: '0.0000',
                version: 1,
                updated_at: '2026-12-06T01:00:00Z',
                next_expiry_at: null,
              },
            },
          }),
        );
      }
      if (path.startsWith('/credit/ledger')) {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              items: [
                {
                  tx_id: 'ctx_1',
                  biz_type: 'grant',
                  biz_id: 'grant_1',
                  direction: 1,
                  amount: '50.0000',
                  balance_after: '50.0000',
                  available_after: '50.0000',
                  reason: 'welcome',
                  created_at: '2026-12-05T10:00:00Z',
                },
              ],
              next_cursor: '',
            },
          }),
        );
      }
      return Promise.resolve(emptySeqsResponse());
    });

    render(<App initialUser={initialProfile} />);
    await user.click(screen.getByRole('tab', { name: /我的/i }));

    expect(await screen.findByText('2000 积分')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '查看积分明细' }));

    expect(window.location.pathname).toBe('/me/credit');
    expect(await screen.findByRole('heading', { name: '积分' })).toBeInTheDocument();
    expect(await screen.findByText('+5000 积分')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /我的/i })).not.toBeInTheDocument();

    act(() => {
      window.history.back();
    });

    await waitFor(() => expect(window.location.pathname).toBe('/profile'));
    expect(await screen.findByRole('tabpanel', { name: '我的' })).toBeInTheDocument();
  });

  it('opens the subscription page from Me as a dedicated route and returns with browser back', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const path = fetchPath(input);
      if (path === '/features') {
        return Promise.resolve(jsonResponse({ payments_enabled: false, passkey_enabled: false }));
      }
      if (path === '/subscription/plans') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              currency: 'USD',
              plans: [
                { code: 'starter', name: 'Starter', price_usd: '4.99', price_cents: 499, agents: 12, mailboxes: 12, available: true },
                { code: 'plus', name: 'Plus', price_usd: '9.99', price_cents: 999, agents: 27, mailboxes: 27, available: true },
                { code: 'pro', name: 'Pro', price_usd: '19.99', price_cents: 1999, agents: 60, mailboxes: 60, available: true },
                { code: 'max', name: 'Max', price_usd: '59.99', price_cents: 5999, agents: 200, mailboxes: 200, available: true },
              ],
            },
          }),
        );
      }
      if (path === '/subscription') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              subscription: {
                id: 'ssub_abc',
                owner_account_id: 'hum_alice',
                plan: 'plus',
                plan_name: 'Plus',
                status: 'active',
                pending_plan: null,
                cancel_at_period_end: false,
                current_period_start: '2026-12-01T00:00:00Z',
                current_period_end: '2027-01-01T00:00:00Z',
                entitlements: { agents: 27, mailboxes: 27 },
                checkout_url: null,
              },
              usage: {
                agents: { used: 1, limit: 30 },
                mailboxes: { used: 1, service_capacity: 30, plan_seats: 27, base_quantity: 3, purchased_quantity: 0, available_quantity: 29, over_quota: 0 },
              },
            },
          }),
        );
      }
      return Promise.resolve(emptySeqsResponse());
    });

    render(<App initialUser={initialProfile} />);
    await user.click(screen.getByRole('tab', { name: /我的/i }));
    await user.click(await screen.findByRole('button', { name: '订阅与套餐' }));

    expect(window.location.pathname).toBe('/me/subscription');
    expect(await screen.findByRole('heading', { name: '当前订阅' })).toBeInTheDocument();
    expect(await screen.findByText('当前套餐：Plus')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Starter' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /我的/i })).not.toBeInTheDocument();

    act(() => {
      window.history.back();
    });

    await waitFor(() => expect(window.location.pathname).toBe('/profile'));
    expect(await screen.findByRole('tabpanel', { name: '我的' })).toBeInTheDocument();
  });

  it('uses the logged-in bearer token when uploading feedback images', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);
      if (path === '/conversations/seqs?conversationIds=' && method === 'GET') {
        return Promise.resolve(emptySeqsResponse());
      }
      if (path === '/media/uploads' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              mediaId: 'med_feedback_auth',
              objectKey: 'users/1001/media/med_feedback_auth/feedback-screen.png',
              uploadUrl: 'https://storage.test/upload/feedback-screen.png',
              expiresAt: 1779780000,
            },
          }),
        );
      }
      if (path === 'https://storage.test/upload/feedback-screen.png' && method === 'PUT') {
        return Promise.resolve(new Response(null, { status: 200 }));
      }
      if (path === '/media/uploads/med_feedback_auth/complete' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              media: {
                mediaId: 'med_feedback_auth',
                ownerUserId: '1001',
                bucket: 'agents-im-media',
                objectKey: 'users/1001/media/med_feedback_auth/feedback-screen.png',
                sha256: '',
                contentType: 'image/png',
                sizeBytes: 1024,
                originalFilename: 'feedback-screen.png',
                purpose: 'message_image',
                status: 'ready',
                createdAt: '2026-05-26T12:00:00Z',
                updatedAt: '2026-05-26T12:00:00Z',
              },
            },
          }),
        );
      }
      if (path === '/feedback' && method === 'POST') {
        return Promise.resolve(
          jsonResponse({ code: 'OK', message: 'ok', data: { feedbackId: 'fb_auth', status: 'new' } }),
        );
      }
      return Promise.resolve(emptySeqsResponse());
    });

    render(<App initialUser={initialProfile} />);

    await user.click(screen.getByRole('tab', { name: /我的/i }));
    await user.click(screen.getByRole('button', { name: '反馈' }));
    const feedbackForm = await screen.findByRole('region', { name: '意见反馈表单' });
    await user.type(within(feedbackForm).getByLabelText('反馈标题'), '反馈图片上传 401');
    await user.type(within(feedbackForm).getByLabelText('详细说明'), '浏览器已经登录，上传图片仍然 401');
    await user.upload(
      within(feedbackForm).getByLabelText('添加截图或图片'),
      new File([new Uint8Array(1024)], 'feedback-screen.png', { type: 'image/png' }),
    );

    await user.click(within(feedbackForm).getByRole('button', { name: '提交反馈' }));

    await screen.findByRole('status');
    expect(fetchMock).toHaveBeenCalledWith(
      '/media/uploads',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer test-token' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/feedback',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer test-token' }),
      }),
    );
  });

  it('loads friends automatically when entering contacts and opens a friend chat from the contact row', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                friend: {
                  user_id: '2002',
                  email: 'bob@example.test',
                  display_name: 'Bob',
                  name: 'Bob',
                  gender: '',
                  birth_date: '',
                  region: '',
                },
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                friend: {
                  user_id: '2002',
                  email: 'bob@example.test',
                  display_name: 'Bob',
                  name: 'Bob',
                  gender: '',
                  birth_date: '',
                  region: '',
                },
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(emptySeqsResponse());

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));

    expect(await screen.findByRole('button', { name: '和 Bob 聊天' })).toBeInTheDocument();
    expect(screen.queryByText('2002')).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith('/friends', expect.objectContaining({ method: 'GET' }));

    await user.click(screen.getByRole('tab', { name: /消息/i }));
    await user.click(screen.getByRole('tab', { name: /联系人/i }));

    await user.click(screen.getByRole('button', { name: '和 Bob 聊天' }));

    expect(await screen.findByRole('heading', { name: 'Bob', level: 2 })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: '输入消息' })).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalledWith('/users/2002', expect.objectContaining({ method: 'GET' }));
  });

  it('loads friends automatically again after session restore', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2003',
                status: 'accepted',
                is_friend: true,
                created_at: '2026-04-29T12:10:00Z',
                updated_at: '2026-04-29T12:10:00Z',
              },
            ],
          },
        }),
      );

    const firstRender = render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    expect(await screen.findByRole('button', { name: '和 未知联系人 聊天' })).toBeInTheDocument();
    await waitFor(() => expect(fetchMock).toHaveBeenCalledWith('/friends', expect.objectContaining({ method: 'GET' })));

    firstRender.unmount();

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    expect(await screen.findByRole('button', { name: '和 未知联系人 聊天' })).toBeInTheDocument();
    await waitFor(() => {
      const friendLoads = fetchMock.mock.calls.filter(([url]) => url === '/friends');
      expect(friendLoads).toHaveLength(2);
    });
  });

  it('opens a chat from a friend without remounting or refetching the messages page', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(emptySeqsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            friends: [
              {
                user_id: '1001',
                friend_id: '2002',
                status: 'accepted',
                is_friend: true,
                friend: {
                  user_id: '2002',
                  email: 'bob@example.test',
                  display_name: 'Bob',
                  name: 'Bob',
                  gender: '',
                  birth_date: '',
                  region: '',
                },
                created_at: '2026-04-29T12:00:00Z',
                updated_at: '2026-04-29T12:00:00Z',
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(emptyFriendRequestsResponse())
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            states: [
              {
                conversationId: 'single:1001:2002',
                maxSeq: 1,
                hasReadSeq: 0,
                unreadCount: 1,
                maxSeqTime: 1777464300000,
                lastMessage: {
                  serverMsgId: 'srv-existing-1',
                  clientMsgId: 'client-existing-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  groupId: '',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'existing chat from Bob',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            messages: [
              {
                serverMsgId: 'srv-existing-1',
                clientMsgId: 'client-existing-1',
                conversationId: 'single:1001:2002',
                seq: 1,
                senderId: '2002',
                receiverId: '1001',
                groupId: '',
                chatType: 'single',
                contentType: 'text',
                content: 'existing chat from Bob',
                sendTime: 1777464300000,
                createdAt: 1777464300000,
              },
            ],
            isEnd: true,
            nextSeq: 2,
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            hasReadSeq: 1,
          },
        }),
      );

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.click(await screen.findByRole('button', { name: '和 Bob 聊天' }));

    expect(await screen.findByRole('heading', { name: 'Bob', level: 2 })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: '输入消息' })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith('/conversations/seqs?conversationIds=', expect.objectContaining({ method: 'GET' }));
    expect(countFetchCalls(fetchMock, '/conversations/seqs?conversationIds=')).toBe(1);
    expect(fetchMock).not.toHaveBeenCalledWith('/users/2002', expect.objectContaining({ method: 'GET' }));
  });

  it('opens group management from a group chat started in Contacts', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const path = fetchPath(input);
      const method = fetchMethod(init);

      if (path === '/conversations/seqs?conversationIds=' && method === 'GET') {
        return Promise.resolve(emptySeqsResponse());
      }
      if (path === '/friends' && method === 'GET') {
        return Promise.resolve(jsonResponse({ code: 'OK', message: 'ok', data: { friends: [] } }));
      }
      if (path === '/friends/requests' && method === 'GET') {
        return Promise.resolve(emptyFriendRequestsResponse());
      }
      if (path === '/groups' && method === 'GET') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              groups: [
                {
                  group_id: 'grp_team',
                  name: '项目群',
                  description: '联系人入口',
                  announcement: '联系人入口',
                  avatar_media_id: '',
                  avatar_url: '',
                  creator_user_id: '1001',
                  current_user_role: 'owner',
                  created_at: '2026-05-05T12:00:00Z',
                  updated_at: '2026-05-05T12:00:00Z',
                },
              ],
            },
          }),
        );
      }
      if (path === '/groups/grp_team' && method === 'GET') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              group_id: 'grp_team',
              name: '项目群',
              description: '联系人入口',
              announcement: '联系人入口',
              avatar_media_id: '',
              avatar_url: '',
              creator_user_id: '1001',
              current_user_role: 'owner',
              created_at: '2026-05-05T12:00:00Z',
              updated_at: '2026-05-05T12:00:00Z',
            },
          }),
        );
      }
      if (path === '/groups/grp_team/members' && method === 'GET') {
        return Promise.resolve(
          jsonResponse({
            code: 'OK',
            message: 'ok',
            data: {
              group_id: 'grp_team',
              members: [
                {
                  group_id: 'grp_team',
                  user_id: '1001',
                  role: 'owner',
                  state: 'active',
                  joined_at: '2026-05-05T12:00:00Z',
                  left_at: '',
                  email: 'alice@example.test',
                  display_name: 'Alice Chen',
                  name: 'Alice Chen',
                },
              ],
            },
          }),
        );
      }
      return Promise.reject(new Error(`Unhandled fetch: ${method} ${path}`));
    });

    render(<App />);

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.click(await screen.findByRole('button', { name: '打开群聊' }));
    await user.click(await screen.findByRole('button', { name: '打开群聊 项目群' }));

    expect(await screen.findByRole('heading', { name: '项目群', level: 2 })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '打开群管理 项目群' }));

    expect(await screen.findByRole('heading', { name: '群管理' })).toBeInTheDocument();
    expect(screen.getByTestId('group-member-grid')).toHaveClass('group-member-grid');
    expect(screen.getByText('联系人入口')).toBeInTheDocument();
  });

  it('shows existing conversations immediately when opening the messages tab after navigation', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            states: [
              {
                conversationId: 'single:1001:2002',
                maxSeq: 1,
                hasReadSeq: 0,
                unreadCount: 1,
                maxSeqTime: 1777464300000,
                lastMessage: {
                  serverMsgId: 'srv-1',
                  clientMsgId: 'client-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  groupId: '',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'hello alice',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            messages: [
              {
                serverMsgId: 'srv-1',
                clientMsgId: 'client-1',
                conversationId: 'single:1001:2002',
                seq: 1,
                senderId: '2002',
                receiverId: '1001',
                groupId: '',
                chatType: 'single',
                contentType: 'text',
                content: 'hello alice',
                sendTime: 1777464300000,
                createdAt: 1777464300000,
              },
            ],
            isEnd: true,
            nextSeq: 2,
          },
        }),
      )
      .mockResolvedValueOnce(jsonResponse({ code: 'OK', message: 'ok', data: { friends: [] } }))
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            states: [
              {
                conversationId: 'single:1001:2002',
                maxSeq: 1,
                hasReadSeq: 0,
                unreadCount: 1,
                maxSeqTime: 1777464300000,
                lastMessage: {
                  serverMsgId: 'srv-1',
                  clientMsgId: 'client-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  groupId: '',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'hello alice',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            messages: [
              {
                serverMsgId: 'srv-1',
                clientMsgId: 'client-1',
                conversationId: 'single:1001:2002',
                seq: 1,
                senderId: '2002',
                receiverId: '1001',
                groupId: '',
                chatType: 'single',
                contentType: 'text',
                content: 'hello alice',
                sendTime: 1777464300000,
                createdAt: 1777464300000,
              },
            ],
            isEnd: true,
            nextSeq: 2,
          },
        }),
      );

    render(<App />);

    expect(await screen.findByRole('button', { name: /未知联系人/ })).toBeInTheDocument();
    expect(screen.queryByText('2002')).not.toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /联系人/i }));
    await user.click(screen.getByRole('tab', { name: /消息/i }));

    expect(screen.getByRole('button', { name: /未知联系人/ })).toBeInTheDocument();
    expect(screen.getByText('hello alice')).toBeInTheDocument();
    expect(countFetchCalls(fetchMock, '/conversations/seqs?conversationIds=')).toBe(1);
  });

  it('loads real conversations and sends messages through the message API', async () => {
    const user = userEvent.setup();
    fetchMock.mockReset();
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            states: [
              {
                conversationId: 'single:1001:2002',
                maxSeq: 1,
                hasReadSeq: 0,
                unreadCount: 1,
                maxSeqTime: 1777464300000,
                lastMessage: {
                  serverMsgId: 'srv-1',
                  clientMsgId: 'client-1',
                  conversationId: 'single:1001:2002',
                  seq: 1,
                  senderId: '2002',
                  receiverId: '1001',
                  groupId: '',
                  chatType: 'single',
                  contentType: 'text',
                  content: 'hello alice',
                  messageOrigin: 'ai',
                  agentAccountId: '2002',
                  triggerServerMsgId: 'srv-human-1',
                  agentRunId: 'run-app-1',
                  sendTime: 1777464300000,
                  createdAt: 1777464300000,
                },
              },
            ],
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            messages: [
              {
                serverMsgId: 'srv-1',
                clientMsgId: 'client-1',
                conversationId: 'single:1001:2002',
                seq: 1,
                senderId: '2002',
                receiverId: '1001',
                groupId: '',
                chatType: 'single',
                contentType: 'text',
                content: 'hello alice',
                messageOrigin: 'ai',
                agentAccountId: '2002',
                triggerServerMsgId: 'srv-human-1',
                agentRunId: 'run-app-1',
                sendTime: 1777464300000,
                createdAt: 1777464300000,
              },
            ],
            isEnd: true,
            nextSeq: 2,
          },
        }),
      )
      .mockResolvedValueOnce(jsonResponse({ code: 'OK', message: 'ok', data: { friends: [] } }))
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            conversationId: 'single:1001:2002',
            hasReadSeq: 1,
          },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            message: {
              serverMsgId: 'srv-2',
              clientMsgId: 'web-client-2',
              conversationId: 'single:1001:2002',
              seq: 2,
              senderId: '1001',
              receiverId: '2002',
              groupId: '',
              chatType: 'single',
              contentType: 'text',
              content: '这是测试消息',
              sendTime: 1777464400000,
              createdAt: 1777464400000,
            },
            deduplicated: false,
          },
        }),
      );

    render(<App />);

    await user.click(await screen.findByRole('button', { name: /未知联系人/ }));
    expect(await screen.findByText('hello alice')).toBeInTheDocument();
    expect(await screen.findByText('AI Agent')).toBeInTheDocument();

    await user.type(screen.getByRole('textbox', { name: '输入消息' }), '这是测试消息');
    await user.click(screen.getByRole('button', { name: '发送' }));

    expect(screen.getByText('这是测试消息')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('img', { name: '发送成功' })).toHaveTextContent('✔'));
    expect(screen.queryByText('已发送')).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/messages',
      expect.objectContaining({
        method: 'POST',
        body: expect.stringContaining('这是测试消息'),
      }),
    );
  });
});

describe('OAuth complete routing', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    localStorage.clear();
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    removeInstalledStyles();
    resetTestLocation();
  });

  it.each([
    ['https://uat.agtim.xyz/auth/google/complete', 'Google'],
    ['https://uat.agtim.xyz/auth/google/complete/', 'Google'],
    ['https://uat.agtim.xyz/auth/github/complete', 'GitHub'],
    ['https://uat.agtim.xyz/auth/github/complete/', 'GitHub'],
  ])('renders the %s completion page instead of the login page', async (url, provider) => {
    setTestLocation(url);

    render(<App />);

    expect(await screen.findByRole('alert')).toHaveTextContent(`缺少登录凭证，请重新使用 ${provider} 登录`);
    expect(screen.queryByRole('heading', { name: '登录 Agents IM' })).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
