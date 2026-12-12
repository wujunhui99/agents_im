import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../i18n';
import { PasskeyLoginPrompt } from './PasskeyLoginPrompt';

const mocks = vi.hoisted(() => ({
  supported: true,
  enabled: true,
  credentials: [] as Array<{ id: string }>,
  register: vi.fn(),
}));

vi.mock('../api/features', () => ({
  fetchFeatureFlags: vi.fn(async () => ({ passkey_enabled: mocks.enabled })),
}));

vi.mock('../api/passkey', () => ({
  createPasskeyApi: () => ({
    list: vi.fn(async () => ({
      credentials: mocks.credentials,
      fallback_login_available: true,
    })),
  }),
}));

vi.mock('../utils/passkey', () => ({
  isPasskeySupported: () => mocks.supported,
  isPasskeyCancelled: () => false,
  runPasskeyRegistration: (...args: unknown[]) => mocks.register(...args),
}));

vi.mock('../utils/deviceName', () => ({
  buildPasskeyName: () => 'macOS · Chrome · 7F3A',
}));

vi.mock('../auth/session', () => ({
  readStoredSession: () => ({
    token: 'token',
    user: { userId: 'user-1', email: 'a@example.test', accountType: 'human' },
  }),
}));

function renderPrompt() {
  return render(
    <I18nProvider initialLocale="zh-CN" storage={null}>
      <PasskeyLoginPrompt />
    </I18nProvider>,
  );
}

beforeEach(() => {
  mocks.supported = true;
  mocks.enabled = true;
  mocks.credentials = [];
  mocks.register.mockReset();
  localStorage.clear();
  sessionStorage.clear();
  sessionStorage.setItem('agents-im.passkey.prompt.pending.v1', '1');
});

describe('PasskeyLoginPrompt', () => {
  it('shows after login when the user has no passkey', async () => {
    renderPrompt();
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(screen.getByText('下次登录更快捷')).toBeInTheDocument();
  });

  it('does not show after a refresh with an existing session', async () => {
    sessionStorage.removeItem('agents-im.passkey.prompt.pending.v1');
    renderPrompt();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('does not show when a passkey already exists', async () => {
    mocks.credentials = [{ id: 'cred-1' }];
    renderPrompt();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('does not auto-trigger WebAuthn, and creates only on click', async () => {
    mocks.register.mockResolvedValue({ id: 'new-cred' });
    const user = userEvent.setup();
    renderPrompt();
    expect(mocks.register).not.toHaveBeenCalled();
    await user.click(await screen.findByRole('button', { name: '创建通行密钥' }));
    await waitFor(() => expect(mocks.register).toHaveBeenCalledTimes(1));
    expect(mocks.register).toHaveBeenCalledWith(expect.anything(), 'macOS · Chrome · 7F3A');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(localStorage.getItem('agents-im.passkey.prompt.dismissed.v1:user-1')).toBe('1');
  });

  it('skip hides without persisting an opt-out', async () => {
    const user = userEvent.setup();
    renderPrompt();
    await user.click(await screen.findByRole('button', { name: '跳过' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(localStorage.getItem('agents-im.passkey.prompt.dismissed.v1:user-1')).toBeNull();
  });

  it('honours dont-ask on skip', async () => {
    const user = userEvent.setup();
    renderPrompt();
    await user.click(await screen.findByRole('checkbox', { name: '下次登录不再提示' }));
    await user.click(screen.getByRole('button', { name: '跳过' }));
    expect(localStorage.getItem('agents-im.passkey.prompt.dismissed.v1:user-1')).toBe('1');
  });
});

describe('PasskeyLoginPrompt accessibility and branding', () => {
  it('focuses the primary action, traps Tab inside the dialog and closes on Escape', async () => {
    const user = userEvent.setup();
    renderPrompt();
    const dialog = await screen.findByRole('dialog');
    const createButton = screen.getByRole('button', { name: '创建通行密钥' });

    await waitFor(() => expect(createButton).toHaveFocus());

    await user.tab({ shift: true });
    expect(dialog.contains(document.activeElement)).toBe(true);

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('evaluates the one-shot login marker only once under StrictMode', async () => {
    const { StrictMode } = await import('react');
    render(
      <StrictMode>
        <I18nProvider initialLocale="zh-CN" storage={null}>
          <PasskeyLoginPrompt />
        </I18nProvider>
      </StrictMode>,
    );
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
  });

  it('uses the Agents IM green token palette, not an orange gradient', async () => {
    const { readFileSync } = await import('node:fs');
    const css = readFileSync('src/styles/auth.css', 'utf8');
    expect(css).not.toMatch(/f97316|f472b6/);
    expect(css).not.toMatch(/linear-gradient\(90deg,\s*#/);
    expect(css).toMatch(/\.passkey-prompt-icon\s*{[^}]*var\(--md-sys-color-primary\)/s);
    expect(css).toMatch(/\.passkey-prompt-shield\s*{[^}]*var\(--md-sys-color-primary\)/s);
  });
});
