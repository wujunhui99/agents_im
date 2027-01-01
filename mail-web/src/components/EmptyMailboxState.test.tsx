import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { I18nProvider, translate } from '../i18n';
import { RouterProvider } from '../router';
import { EMPTY_MAILBOX_COPY_KEY, EmptyMailboxState } from './EmptyMailboxState';

const EMPTY_MAILBOX_COPY = translate('zh-CN', EMPTY_MAILBOX_COPY_KEY);

function renderEmpty(onRefresh = vi.fn(), refreshing = false) {
  return render(
    <I18nProvider initialLocale="zh-CN">
      <RouterProvider>
        <EmptyMailboxState onRefresh={onRefresh} refreshing={refreshing} />
      </RouterProvider>
    </I18nProvider>,
  );
}

describe('EmptyMailboxState', () => {
  it('describes the human mailbox state without requiring an Agent and links to claim', () => {
    renderEmpty();

    const copy = screen.getByText(EMPTY_MAILBOX_COPY);
    expect(copy).toHaveTextContent('无需创建或关联 Agent');
    expect(screen.getByText('领取你的第一个邮箱')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '领取邮箱' })).toHaveAttribute('href', '/mailboxes');
  });

  it('keeps the refresh behavior', async () => {
    const user = userEvent.setup();
    const onRefresh = vi.fn();
    renderEmpty(onRefresh);

    await user.click(screen.getByRole('button', { name: '刷新' }));
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });

  it('disables refresh while refreshing', () => {
    renderEmpty(vi.fn(), true);

    expect(screen.getByRole('button', { name: '正在刷新…' })).toBeDisabled();
  });
});
