import { readFileSync } from 'node:fs';
import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import App from '../App';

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

function setViewport(width: number, height: number) {
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: width });
  Object.defineProperty(window, 'innerHeight', { configurable: true, writable: true, value: height });
  window.dispatchEvent(new Event('resize'));
}

afterEach(() => {
  removeInstalledStyles();
  localStorage.clear();
});

describe('auth form width on desktop and mobile viewports', () => {
  // 1440 and 1024 both hit the @media (min-width: 900px) rule that stretches
  // .phone-frame to 100%; 390 hits the mobile full-bleed rule. The login form
  // must stay a centered card capped at 520px in every case.
  it.each([
    [1440, 900],
    [1024, 768],
    [390, 844],
  ])('caps the auth frame at 520px at %ix%i', (width, height) => {
    setViewport(width, height);
    installStyles();
    render(<App />);

    expect(screen.getByRole('heading', { name: '登录 Agents IM' })).toBeInTheDocument();

    const frame = document.querySelector('.auth-frame') as HTMLElement;
    expect(frame).not.toBeNull();
    expect(frame).toHaveClass('phone-frame');

    const style = getComputedStyle(frame);
    expect(style.width).toBe('100%');
    expect(style.maxWidth).toBe('520px');
    expect(style.marginLeft).toBe('auto');
    expect(style.marginRight).toBe('auto');
  });

  it('does not let the full-bleed frame rules override the auth width cap', () => {
    // The desktop and mobile media queries set .phone-frame width/height but
    // must never reset .auth-frame's max-width or its auto margins.
    expect(stylesCss).toMatch(/\.auth-frame\s*{[^}]*width:\s*100%/);
    expect(stylesCss).toMatch(/\.auth-frame\s*{[^}]*max-width:\s*520px/);
    expect(stylesCss).toMatch(/\.auth-frame\s*{[^}]*margin:\s*0 auto/);
    expect(stylesCss).not.toMatch(/\.auth-frame\s*{[^}]*max-width:\s*none/);
    expect(stylesCss).not.toMatch(/@media[^{]*{[\s\S]*?\.auth-frame\s*{[^}]*max-width:\s*(?:none|100%)/);
  });

  it('keeps the login form inside the capped frame, not the viewport width', () => {
    setViewport(1440, 900);
    installStyles();
    render(<App />);

    const frame = document.querySelector('.auth-frame') as HTMLElement;
    const form = frame.querySelector('.auth-form') as HTMLElement;
    expect(form).not.toBeNull();
    expect(form.closest('.auth-frame')).toBe(frame);
    // The submit control fills the form, which is bounded by the 520px frame.
    expect(screen.getByRole('button', { name: '登录' })).toHaveClass('auth-submit');
  });
});
