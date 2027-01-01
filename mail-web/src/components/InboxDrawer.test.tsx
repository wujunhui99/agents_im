import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { MailApi, MailMessage } from '../api/mail';
import {
  FULL_MESSAGE,
  MESSAGE_READ,
  MESSAGE_THIRD,
  MESSAGE_UNREAD,
  PRIMARY_MAILBOX,
  TEST_AGENT,
} from '../test/utils';
import { setLocale } from '../i18n';
import { InboxDrawer } from './InboxDrawer';

beforeEach(() => {
  setLocale('zh-CN');
});

describe('InboxDrawer', () => {
  it('loads the inbox, paginates, reads a message and clears its unread marker', async () => {
    const user = userEvent.setup();
    const listMessages = vi
      .fn()
      .mockResolvedValueOnce({ messages: [MESSAGE_UNREAD, MESSAGE_READ], next_cursor: 'cursor_2' })
      .mockResolvedValueOnce({ messages: [MESSAGE_THIRD], next_cursor: '' });
    const readMessage = vi.fn().mockResolvedValue({ message: FULL_MESSAGE });
    const api = { listMessages, readMessage } as unknown as MailApi;

    render(
      <InboxDrawer
        agent={TEST_AGENT}
        mailbox={PRIMARY_MAILBOX}
        api={api}
        onClose={() => undefined}
      />,
    );

    expect(
      await screen.findByRole('button', { name: /Quarterly research digest/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Deployment finished/ })).toBeInTheDocument();
    expect(listMessages).toHaveBeenCalledWith(TEST_AGENT.agent_id, PRIMARY_MAILBOX.id, {
      limit: 20,
    });
    expect(screen.getByRole('img', { name: '未读' })).toBeInTheDocument();
    expect(screen.getByText('含附件')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '选择一封邮件开始阅读' })).toBeInTheDocument();

    // Pagination via next_cursor.
    await user.click(screen.getByRole('button', { name: '加载更多' }));
    expect(await screen.findByRole('button', { name: /Second page of alerts/ })).toBeInTheDocument();
    expect(listMessages).toHaveBeenLastCalledWith(TEST_AGENT.agent_id, PRIMARY_MAILBOX.id, {
      limit: 20,
      cursor: 'cursor_2',
    });
    expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument();

    // Reading calls the read API and shows text_body (html_body ignored when text exists).
    await user.click(screen.getByRole('button', { name: /Quarterly research digest/ }));
    await waitFor(() => {
      expect(readMessage).toHaveBeenCalledWith(
        TEST_AGENT.agent_id,
        PRIMARY_MAILBOX.id,
        MESSAGE_UNREAD.id,
      );
    });
    expect(
      await screen.findByRole('heading', { name: 'Quarterly research digest' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/Read the full issue at/)).toBeInTheDocument();
    expect(screen.queryByTitle('邮件正文：Quarterly research digest')).not.toBeInTheDocument();
    expect(screen.queryByText(/HTML version should not be used/)).not.toBeInTheDocument();
    expect(screen.getByText('digest.pdf')).toBeInTheDocument();
    expect(screen.getByText('application/pdf · 12 KB')).toBeInTheDocument();
    expect(screen.getByText('抄送')).toBeInTheDocument();
    expect(screen.getAllByText('ops@example.com').length).toBeGreaterThan(0);

    const link = screen.getByRole('link', { name: 'https://example.com/digest' });
    expect(link).toHaveAttribute('href', 'https://example.com/digest');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(link).toHaveAttribute('target', '_blank');

    // Reading updated the local unread state for this message.
    expect(screen.queryByRole('img', { name: '未读' })).not.toBeInTheDocument();
  });

  it('renders html_body only through a sandboxed iframe and strips script content', async () => {
    const user = userEvent.setup();
    const hostile: MailMessage = {
      ...FULL_MESSAGE,
      text_body: '',
      html_body: [
        '<p>Hello <a href="https://example.com">link</a></p>',
        '<script>window.__mailPwned = true;</script>',
        '<img src="https://example.com/x.png" onerror="window.__mailPwned = true">',
      ].join(''),
    };
    const listMessages = vi.fn().mockResolvedValue({ messages: [MESSAGE_UNREAD], next_cursor: '' });
    const readMessage = vi.fn().mockResolvedValue({ message: hostile });
    const api = { listMessages, readMessage } as unknown as MailApi;

    render(
      <InboxDrawer
        agent={TEST_AGENT}
        mailbox={PRIMARY_MAILBOX}
        api={api}
        onClose={() => undefined}
      />,
    );

    await user.click(await screen.findByRole('button', { name: /Quarterly research digest/ }));
    const iframe = await screen.findByTitle('邮件正文：Quarterly research digest');

    expect(iframe.tagName).toBe('IFRAME');
    expect(iframe).toHaveAttribute('sandbox', '');
    const srcDoc = iframe.getAttribute('srcdoc') ?? '';
    expect(srcDoc).toContain('Content-Security-Policy');
    expect(srcDoc).toContain("default-src 'none'");
    expect(srcDoc).toContain('Hello');
    expect(srcDoc).not.toMatch(/<script/i);
    expect(srcDoc).not.toMatch(/onerror/i);
    expect(srcDoc).toContain('rel="noopener noreferrer"');
    expect((window as unknown as { __mailPwned?: boolean }).__mailPwned).toBeUndefined();
  });

  it('shows a clear empty state and closes on Escape', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    const listMessages = vi.fn().mockResolvedValue({ messages: [], next_cursor: '' });
    const readMessage = vi.fn();
    const api = { listMessages, readMessage } as unknown as MailApi;

    render(
      <InboxDrawer
        agent={TEST_AGENT}
        mailbox={PRIMARY_MAILBOX}
        api={api}
        onClose={onClose}
      />,
    );

    expect(await screen.findByText('收件箱是空的')).toBeInTheDocument();
    expect(screen.getByText(/这个邮箱还没有收到任何邮件/)).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(readMessage).not.toHaveBeenCalled();
  });

  it('surfaces read API errors with a retry action', async () => {
    const user = userEvent.setup();
    const listMessages = vi.fn().mockResolvedValue({ messages: [MESSAGE_UNREAD], next_cursor: '' });
    const readMessage = vi
      .fn()
      .mockRejectedValueOnce(new Error('temporary failure'))
      .mockResolvedValueOnce({ message: FULL_MESSAGE });
    const api = { listMessages, readMessage } as unknown as MailApi;

    render(
      <InboxDrawer
        agent={TEST_AGENT}
        mailbox={PRIMARY_MAILBOX}
        api={api}
        onClose={() => undefined}
      />,
    );

    await user.click(await screen.findByRole('button', { name: /Quarterly research digest/ }));
    expect(await screen.findByText('无法读取这封邮件')).toBeInTheDocument();
    expect(screen.getByText('temporary failure')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(
      await screen.findByRole('heading', { name: 'Quarterly research digest' }),
    ).toBeInTheDocument();
    expect(readMessage).toHaveBeenCalledTimes(2);
  });

  it('uses read-only organization endpoints and keeps unread state when opened via an organization', async () => {
    const user = userEvent.setup();
    const organizationId = 'org_aaaaaaaaaaaaaaaaaaaaaa';
    const listOrganizationMessages = vi
      .fn()
      .mockResolvedValue({ messages: [MESSAGE_UNREAD], next_cursor: '' });
    const readOrganizationMessage = vi.fn().mockResolvedValue({
      message: { ...FULL_MESSAGE, is_read: false },
    });
    const api = {
      listOrganizationMessages,
      readOrganizationMessage,
    } as unknown as MailApi;

    render(
      <InboxDrawer
        organizationId={organizationId}
        mailbox={{ ...PRIMARY_MAILBOX, org_id: organizationId }}
        api={api}
        onClose={() => undefined}
      />,
    );

    expect(await screen.findByText(/组织共享 · 只读/)).toBeInTheDocument();
    expect(
      await screen.findByRole('button', { name: /Quarterly research digest/ }),
    ).toBeInTheDocument();
    expect(listOrganizationMessages).toHaveBeenCalledWith(organizationId, PRIMARY_MAILBOX.id, {
      limit: 20,
    });
    expect(screen.getByRole('img', { name: '未读' })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Quarterly research digest/ }));
    await waitFor(() => {
      expect(readOrganizationMessage).toHaveBeenCalledWith(
        organizationId,
        PRIMARY_MAILBOX.id,
        MESSAGE_UNREAD.id,
      );
    });
    expect(
      await screen.findByRole('heading', { name: 'Quarterly research digest' }),
    ).toBeInTheDocument();
    // Shared reads are read-only; the local unread marker must not be cleared.
    expect(screen.getByRole('img', { name: '未读' })).toBeInTheDocument();
  });
});
