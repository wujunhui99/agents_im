import { readFileSync } from 'node:fs';
import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { OrganizationsApi } from '../api/organizations';
import { OrganizationsPage } from '../pages/OrganizationsPage';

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
  style.dataset.testStyle = 'viewport-layout';
  style.textContent = stylesCss;
  document.head.append(style);
  return style;
}

function removeInstalledStyles() {
  document.head.querySelectorAll('style[data-test-style="viewport-layout"]').forEach((style) => style.remove());
}

function makeOrganizationsApi(): OrganizationsApi {
  // The shell layout test only needs the initial list request to settle.
  return {
    listOrganizations: vi.fn(async () => ({ organizations: [] })),
  } as unknown as OrganizationsApi;
}

function renderShell() {
  return render(
    <main className="app-shell">
      <section className="phone-frame">
        <section className="content-area">
          <section className="tab-panel" data-active="true">
            <OrganizationsPage api={makeOrganizationsApi()} context={null} onSelectOrganization={() => {}} />
          </section>
        </section>
        <nav className="md-navigation-bar tab-bar" aria-label="主导航" />
      </section>
    </main>,
  );
}

afterEach(() => {
  removeInstalledStyles();
});

describe('narrow viewport shell layout', () => {
  it('grows the content area between the frame edges instead of using the removed top-bar row', async () => {
    installStyles();
    renderShell();
    await screen.findByText(/还没有组织/);

    const frame = document.querySelector('.phone-frame') as HTMLElement;
    const content = document.querySelector('.content-area') as HTMLElement;
    const tabBar = document.querySelector('.md-navigation-bar') as HTMLElement;

    expect(frame).not.toBeNull();
    expect(content).not.toBeNull();
    expect(tabBar).not.toBeNull();

    // 纵向 flex：内容吃满中间空间，tab bar 是最后一个子项，永远贴底。
    expect(getComputedStyle(frame).display).toBe('flex');
    expect(getComputedStyle(frame).flexDirection).toBe('column');
    expect(frame.lastElementChild).toBe(tabBar);
    expect(frame.firstElementChild).toBe(content);

    // 关键 flex 子项允许收缩，内部滚动而不是把 tab bar 顶到页面中部。
    expect(getComputedStyle(content).minHeight).toBe('0px');
    expect(getComputedStyle(content).overflow).toBe('hidden');
  });

  it('leaves scrolling to the page stack instead of nesting two scroll containers', async () => {
    installStyles();
    renderShell();
    await screen.findByText(/还没有组织/);

    const panel = document.querySelector('.tab-panel') as HTMLElement;
    const organizationPage = panel.querySelector('.organizations-page') as HTMLElement;

    // tab-panel 只做布局；唯一滚动容器是 .page-stack。
    expect(getComputedStyle(panel).overflow).toBe('hidden');
    expect(getComputedStyle(organizationPage).overflowY).toBe('auto');
    expect(stylesCss).toMatch(/\.content-area\s*>\s*\.tab-panel\s*{[^}]*overflow:\s*hidden/);
  });

  it('keeps the organizations page as a scrollable page stack', async () => {
    installStyles();
    renderShell();
    await screen.findByText(/还没有组织/);

    const panel = document.querySelector('.tab-panel') as HTMLElement;
    const organizationPage = panel.querySelector('.organizations-page') as HTMLElement;

    expect(organizationPage).not.toBeNull();
    expect(organizationPage).toHaveClass('page-stack');
    expect(organizationPage).toHaveClass('organizations-page');

    const pageStyle = getComputedStyle(organizationPage);
    expect(pageStyle.overflowY).toBe('auto');
    expect(pageStyle.minHeight).toBe('0px');
    expect(pageStyle.flexGrow).toBe('1');

    // 组织页内容必须完整渲染，不能因为 72px 行高被裁掉。
    expect(screen.getByText('个人模式')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '我的组织' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '创建组织' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '用邀请码加入' })).toBeInTheDocument();
  });

  it('keeps the organization card header on one row on narrow viewports', () => {
    // 390px 下「刷新」不再换行居中：标题与按钮同排，按钮不伸缩。
    expect(stylesCss).toMatch(/@media \(max-width: 520px\)[\s\S]*?\.org-section-header\s*{[^}]*flex-wrap:\s*nowrap/);
    expect(stylesCss).toMatch(/@media \(max-width: 520px\)[\s\S]*?\.org-section-header\s*\.md-button\s*{[^}]*flex:\s*0 0 auto/);
    expect(stylesCss).not.toMatch(/\.org-context-row,\s*\n\s*\.org-section-header\s*{/);
  });

  it('uses dynamic viewport height with a vh fallback and no fixed 3-row frame grid', () => {
    // dvh 跟随移动端地址栏收缩；旧的 vh 声明保留为回退。
    expect(stylesCss).toMatch(/\.app-shell\s*{[^}]*min-height:\s*100vh;[^}]*min-height:\s*100dvh/);
    expect(stylesCss).toMatch(/\.phone-frame\s*{[^}]*height:\s*min\(860px,\s*calc\(100dvh - 56px\)\)/);
    expect(stylesCss).not.toMatch(/\.phone-frame\s*{[^}]*grid-template-rows/);
    expect(stylesCss).not.toMatch(/\.phone-frame\s*{[^}]*min-height:\s*100vh/);
    expect(stylesCss).not.toMatch(/\.phone-frame\s*{[^}]*min-height:\s*680px/);

    // 窄屏和桌面都应铺满动态视口，而不是用固定 min-height 撑出屏幕。
    expect(stylesCss).toMatch(/@media \(max-width: 520px\)[\s\S]*?\.phone-frame\s*{[^}]*height:\s*100dvh/);
    expect(stylesCss).toMatch(/@media \(max-width: 520px\)[\s\S]*?\.phone-frame\s*{[^}]*min-height:\s*0/);
    expect(stylesCss).toMatch(/@media \(min-width: 900px\)[\s\S]*?\.phone-frame\s*{[^}]*height:\s*100dvh/);

    // tab bar 不参与收缩，并为 iOS/Edge 底部安全区留出空间。
    expect(stylesCss).toMatch(/\.md-navigation-bar\s*{[^}]*flex:\s*0 0 auto/);
    expect(stylesCss).toMatch(/\.md-navigation-bar\s*{[^}]*env\(safe-area-inset-bottom/);
  });
});
