import { readFileSync } from 'node:fs';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import App, { AuthPage } from '../App';
import { AuthProvider, KICKED_SESSION_MESSAGE } from '../auth/AuthContext';
import { ToastProvider } from '../components/ui/ToastProvider';
import { I18nProvider } from '../i18n';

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

function installStyles() {
  const style = document.createElement('style');
  style.dataset.testStyle = 'auth-layout';
  style.textContent = stylesCss;
  document.head.append(style);
}

function removeInstalledStyles() {
  document.head.querySelectorAll('style[data-test-style="auth-layout"]').forEach((style) => style.remove());
}

function setPath(path: string) {
  window.history.pushState({}, '', path);
}

afterEach(() => {
  removeInstalledStyles();
  localStorage.clear();
  sessionStorage.clear();
  window.history.replaceState({}, '', '/');
});

describe('auth shell fills the viewport instead of using the phone card', () => {
  it('cancels the app shell padding/centering and lets the frame grow with its content', () => {
    // Root cause: `.app-shell` adds 28px padding and `place-items: center`.
    // A 100dvh phone frame inside it became taller than the viewport, and
    // centering pushed the top tabs off-screen.
    expect(stylesCss).toMatch(/\.auth-app-shell\s*\{[^}]*display:\s*block/);
    expect(stylesCss).toMatch(/\.auth-app-shell\s*\{[^}]*padding:\s*0/);
    expect(stylesCss).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\s*\{[^}]*min-height:\s*100dvh/);
    expect(stylesCss).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\s*\{[^}]*height:\s*auto/);
    // The phone shell's `max-height: 100dvh` must not trap/clip reset & register.
    expect(stylesCss).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\s*\{[^}]*max-height:\s*none/);
    expect(stylesCss).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\s*\{[^}]*overflow-y:\s*auto/);
    expect(stylesCss).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\s*\{[^}]*overflow-x:\s*hidden/);
  });

  it('uses a two-column, top-aligned desktop layout with a 420–520px form column', () => {
    const desktopRules = stylesCss.slice(stylesCss.indexOf('@media (min-width: 900px)'));

    expect(desktopRules).toMatch(/\.auth-app-shell\s*>\s*\.auth-frame\.auth-frame-form\s*\{[^}]*display:\s*grid/);
    expect(desktopRules).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\)\s*clamp\(420px,\s*34vw,\s*520px\)/);
    expect(desktopRules).toMatch(/align-content:\s*start/);
    expect(desktopRules).toMatch(/grid-template-areas:\s*"hero form"/);
    expect(desktopRules).toMatch(/\.auth-switch\s*\{[^}]*margin-top:\s*0/);
    // OAuth-complete/agent auth frames stay a readable centred column.
    expect(desktopRules).toMatch(/\.auth-frame:not\(\.auth-frame-form\)\s*\{[^}]*max-width:\s*720px/);
    // The old centered 980px card (and its 520px cap) must be gone.
    expect(stylesCss).not.toMatch(/(?:^|\n)\s*\.auth-(?:app-shell\s*>\s*\.auth-)?frame\s*\{[^}]*max-width:\s*(?:980px|520px)/);
  });

  it('renders the login page full-bleed on phones, tablets and desktop', () => {
    for (const path of ['/chats', '/login']) {
      setPath(path);
      installStyles();
      const { unmount } = render(<App />);

      const frame = document.querySelector('.auth-frame') as HTMLElement;
      expect(frame).not.toBeNull();
      expect(frame).toHaveClass('phone-frame');
      expect(frame).toHaveClass('auth-frame-form');
      expect(screen.getByRole('heading', { name: '登录 Agents IM' }).closest('.auth-frame')).toBe(frame);
      // The method tabs are the first thing in the form: they must sit inside
      // the frame and never be pushed above the scroll origin.
      expect(frame).toContainElement(screen.getByRole('group', { name: '登录方式' }));
      expect(frame).toContainElement(screen.getByRole('button', { name: '登录' }));

      unmount();
      removeInstalledStyles();
    }
  });

  it('keeps the register and reset routes inside the same frame', async () => {
    const user = userEvent.setup();
    installStyles();
    render(<App />);

    await user.click(screen.getByRole('button', { name: '注册账号' }));
    expect(screen.getByRole('heading', { name: '注册 Agents IM' })).toBeInTheDocument();
    expect(screen.getByLabelText('昵称').closest('.auth-frame')).toBe(document.querySelector('.auth-frame'));
    expect(screen.getByRole('link', { name: '使用 Google 登录' }).closest('.auth-frame')).not.toBeNull();

    await user.click(screen.getByRole('button', { name: '已有账号，去登录' }));
    await user.click(screen.getByRole('button', { name: '忘记密码？' }));
    expect(screen.getByRole('heading', { name: '重置密码' })).toBeInTheDocument();
    expect(screen.getByLabelText('新密码').closest('.auth-frame')).toBe(document.querySelector('.auth-frame'));
    expect(screen.getByLabelText('确认新密码').closest('.auth-frame')).toBe(document.querySelector('.auth-frame'));
  });
});

describe('kicked-session banner', () => {
  it('uses compact horizontal banner tokens, not a full error card', () => {
    const kicked = stylesCss.match(/\.auth-kicked\s*\{([^}]*)\}/)?.[1] ?? '';
    expect(kicked).toContain('display: grid');
    expect(kicked).toContain('grid-template-areas');
    expect(kicked).toContain('padding: 10px 12px');
    expect(kicked).toContain('border-radius: 10px');
    expect(stylesCss).toMatch(/\.auth-kicked p\s*\{[^}]*font-size:\s*var\(--md-type-size-13\)/);
    expect(stylesCss).toMatch(/\.auth-kicked \.auth-hint\s*\{[^}]*font-size:\s*var\(--md-type-size-12\)/);
    expect(stylesCss).toMatch(/\.auth-kicked \.md-button\s*\{[^}]*min-height:\s*32px/);
  });

  it('renders the kicked notice as one compact alert with its actions', () => {
    installStyles();
    render(
      <I18nProvider>
        <ToastProvider>
          <AuthProvider>
            <AuthPage prompt={KICKED_SESSION_MESSAGE} />
          </AuthProvider>
        </ToastProvider>
      </I18nProvider>,
    );

    const alert = screen.getByRole('alert');
    expect(alert).toHaveClass('auth-kicked');
    expect(alert).toHaveTextContent('账号已在其他设备登录，请重新登录');
    expect(alert).toHaveTextContent('如非本人操作，建议立即重置密码。');
    expect(screen.getByRole('button', { name: '重置密码' })).toBeInTheDocument();
  });
});
