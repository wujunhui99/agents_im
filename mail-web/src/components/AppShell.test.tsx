import { screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { EMPTY_MAILBOX_COPY_KEY } from './EmptyMailboxState';
import { translate } from '../i18n';
import { installFetch, ok, renderAppAt, resetTestEnvironment, routes, seedSession } from '../test/utils';

const EMPTY_MAILBOX_COPY = translate('zh-CN', EMPTY_MAILBOX_COPY_KEY);

beforeEach(resetTestEnvironment);

describe('dashboard footer', () => {
  it('shows the support email and public legal links after login', async () => {
    seedSession();
    installFetch(
      routes({
        'GET /c/mailbox/summary': ok({ mailboxes: [], quota: null }),
      }),
    );

    renderAppAt('/');
    expect(await screen.findByText(EMPTY_MAILBOX_COPY)).toBeInTheDocument();

    const footer = within(screen.getByRole('contentinfo'));
    const support = footer.getByRole('link', { name: 'support@agtim.io' });
    expect(support).toHaveAttribute('href', 'mailto:support@agtim.io');

    expect(footer.getByRole('link', { name: '定价 Pricing' })).toHaveAttribute(
      'href',
      '/pricing.html',
    );
    expect(footer.getByRole('link', { name: '隐私政策 Privacy Policy' })).toHaveAttribute(
      'href',
      '/privacy.html',
    );
    expect(footer.getByRole('link', { name: '服务条款 Terms of Service' })).toHaveAttribute(
      'href',
      '/terms.html',
    );
  });
});
