import { readFileSync } from 'node:fs';
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';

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

let installedStyle: HTMLStyleElement | null = null;

function installStyles() {
  installedStyle = document.createElement('style');
  installedStyle.dataset.testStyle = 'me-page-gutter';
  installedStyle.textContent = stylesCss;
  document.head.append(installedStyle);
}

function MeCards() {
  return (
    <div className="page-stack me-page">
      <section className="md-card md-card-elevated profile-card" />
      <section className="md-card md-card-elevated ai-helper-card" />
      <section className="md-card md-card-surface list-card me-credit-card" />
      <section className="md-card md-card-elevated account-security-card" />
    </div>
  );
}

afterEach(() => {
  cleanup();
  installedStyle?.remove();
  installedStyle = null;
});

describe('Me page card gutter', () => {
  it('strips horizontal margins from every first-level card', () => {
    installStyles();
    render(<MeCards />);

    for (const selector of ['.profile-card', '.ai-helper-card', '.me-credit-card', '.account-security-card']) {
      const card = document.querySelector(selector);
      expect(card, `${selector} should render`).not.toBeNull();
      const style = getComputedStyle(card as Element);
      expect(style.marginLeft, `${selector} left margin`).toBe('0px');
      expect(style.marginRight, `${selector} right margin`).toBe('0px');
    }
  });

  it('keeps the existing list-card gutter outside the Me page', () => {
    installStyles();
    const outside = document.createElement('div');
    outside.innerHTML = '<section class="md-card list-card"></section>';
    document.body.append(outside);

    const card = outside.firstElementChild as Element;
    expect(getComputedStyle(card).marginLeft).toBe('12px');
    expect(getComputedStyle(card).marginRight).toBe('12px');

    outside.remove();
  });

  it('defines the single Me gutter on the page container with safe-area support', () => {
    expect(stylesCss).toMatch(
      /\.me-page\s*\{[^}]*padding-left:\s*max\(var\(--md-space-3\),\s*env\(safe-area-inset-left\)\)/,
    );
    expect(stylesCss).toMatch(
      /\.me-page\s*\{[^}]*padding-right:\s*max\(var\(--md-space-3\),\s*env\(safe-area-inset-right\)\)/,
    );
  });
});
