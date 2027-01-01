import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';
import { IntegrationsPage, MAIL_MCP_INSTALL_PROMPT } from './IntegrationsPage';

beforeEach(() => {
  setLocale('zh-CN');
});

const MAIL_MCP_TOOL_NAMES = [
  'claim_mailbox',
  'list_mailbox_domains',
  'get_mailbox',
  'list_mailboxes',
  'get_mailbox_quota',
  'list_inbox',
  'read_email',
  'create_organization',
  'list_organizations',
  'join_organization',
  'assign_mailbox_organization',
  'remove_mailbox_organization',
  'list_organization_mailboxes',
  'list_organization_inbox',
  'read_organization_email',
  'get_mail_plans',
  'get_mail_order',
];

describe('IntegrationsPage MCP tab', () => {
  it('shows the canonical install prompt, docs links and a working copy button', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    render(<IntegrationsPage />);

    expect(screen.getByText(MAIL_MCP_INSTALL_PROMPT)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'mcp-email.md' })).toHaveAttribute(
      'href',
      'https://mail.agtim.io/mcp-email.md',
    );
    expect(screen.getByRole('link', { name: 'llms.txt' })).toHaveAttribute(
      'href',
      'https://mail.agtim.io/llms.txt',
    );

    await user.click(screen.getByRole('button', { name: /复制安装提示/ }));
    expect(writeText).toHaveBeenCalledWith(MAIL_MCP_INSTALL_PROMPT);
    expect(await screen.findByText('已复制')).toBeInTheDocument();
  });

  it('lists all 17 current Agent Mail MCP tools', () => {
    render(<IntegrationsPage />);

    const panel = screen.getByRole('tabpanel');
    expect(within(panel).getByText('17', { selector: '.section-head__count' })).toBeInTheDocument();
    const toolGrid = panel.querySelector('.tool-grid');
    expect(toolGrid).not.toBeNull();
    for (const name of MAIL_MCP_TOOL_NAMES) {
      expect(within(toolGrid as HTMLElement).getByText(name)).toBeInTheDocument();
    }
    expect(within(toolGrid as HTMLElement).getAllByRole('listitem')).toHaveLength(17);
  });
});
