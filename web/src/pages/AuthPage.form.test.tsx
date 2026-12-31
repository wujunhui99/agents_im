import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../App';

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 500 })));
});

describe('auth form accessibility', () => {
  it('marks invalid fields, focuses the first error and does not submit', async () => {
    const user = userEvent.setup();
    render(<App />);

    await user.click(screen.getByRole('button', { name: '登录' }));

    const email = screen.getByLabelText('邮箱');
    expect(email).toHaveAttribute('aria-invalid', 'true');
    expect(email).toHaveFocus();
    expect(screen.queryByText('邮箱或验证码错误')).not.toBeInTheDocument();
  });

  it('offers only email-code login plus OAuth and no password/reset controls', () => {
    render(<App />);
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument();
    expect(screen.getByLabelText('验证码')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '发送验证码' })).toBeInTheDocument();
    expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '忘记密码？' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: '重置密码' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: '使用 Google 登录' })).toHaveAttribute('href', '/auth/google/start');
    expect(screen.getByRole('link', { name: '使用 GitHub 登录' })).toHaveAttribute('href', '/auth/github/start');
  });

  it('links to pricing, legal pages, and support from the login page', () => {
    render(<App />);
    expect(screen.getByRole('link', { name: '套餐价格' })).toHaveAttribute('href', '/pricing.html');
    expect(screen.getByRole('link', { name: '服务条款' })).toHaveAttribute('href', '/terms.html');
    expect(screen.getByRole('link', { name: '隐私政策' })).toHaveAttribute('href', '/privacy.html');
    expect(screen.getAllByRole('link', { name: 'support@agtim.io' }).length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByRole('link', { name: '查看套餐与包含的功能' })[0]).toHaveAttribute('href', '/pricing.html');
  });

  it('shows the public plans link and support email on the register screen too', async () => {
    const user = userEvent.setup();
    render(<App />);
    await user.click(screen.getByRole('button', { name: '注册账号' }));
    expect(screen.getAllByRole('link', { name: '服务条款' }).every((link) => link.getAttribute('href') === '/terms.html')).toBe(true);
    expect(screen.getAllByRole('link', { name: '隐私政策' }).every((link) => link.getAttribute('href') === '/privacy.html')).toBe(true);
    expect(screen.getAllByRole('link', { name: '查看套餐与包含的功能' })[0]).toHaveAttribute('href', '/pricing.html');
    expect(screen.getAllByRole('link', { name: 'support@agtim.io' }).length).toBeGreaterThanOrEqual(1);
  });
});
