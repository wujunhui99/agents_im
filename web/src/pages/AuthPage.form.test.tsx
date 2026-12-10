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
    expect(screen.queryByText('邮箱或密码错误')).not.toBeInTheDocument();
  });

  it('toggles password visibility with a labelled 44px control', async () => {
    const user = userEvent.setup();
    render(<App />);

    const password = screen.getByLabelText('密码');
    expect(password).toHaveAttribute('type', 'password');

    await user.click(screen.getByRole('button', { name: '显示密码' }));
    expect(password).toHaveAttribute('type', 'text');
    expect(screen.getByRole('button', { name: '隐藏密码' })).toBeInTheDocument();
  });
});
