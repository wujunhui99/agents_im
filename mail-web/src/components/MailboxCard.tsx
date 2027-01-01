import { ArrowUpRight, Mail } from 'lucide-react';
import type { Mailbox } from '../api/mail';
import { useI18n } from '../i18n';
import { CopyButton } from './CopyButton';

export function MailboxCard({
  mailbox,
  variant = 'card',
  onOpen,
}: {
  mailbox: Mailbox;
  variant?: 'card' | 'row';
  onOpen: (mailbox: Mailbox) => void;
}) {
  const { t } = useI18n();
  const readOnly = mailbox.status === 'read_only';
  return (
    <article className={`mailbox-card mailbox-card--${variant}`} data-testid={`mailbox-${mailbox.address}`}>
      <div className="mailbox-card__top">
        <span className="mailbox-card__icon" aria-hidden="true">
          <Mail size={18} />
        </span>
        <span className="mailbox-card__badges">
          {mailbox.is_primary ? <span className="badge badge--gold">{t('mailbox.primary')}</span> : null}
          {mailbox.org_id ? <span className="badge badge--muted">{t('mailbox.orgShared')}</span> : null}
          <span className={`badge ${readOnly ? 'badge--warning' : 'badge--success'}`}>
            {readOnly ? t('mailbox.readOnly') : t('mailbox.available')}
          </span>
        </span>
      </div>
      <div className="mailbox-card__main">
        <p className="mailbox-card__address mono">{mailbox.address}</p>
        <p className="mailbox-card__meta">
          {t('common.domainLabel', { domain: mailbox.domain })}
        </p>
      </div>
      <div className="mailbox-card__foot">
        <CopyButton value={mailbox.address} label={t('mailbox.copyAddress')} iconOnly />
        <button
          type="button"
          className="btn btn--secondary btn--sm"
          onClick={() => onOpen(mailbox)}
        >
          {t('mailbox.openInbox')}
          <ArrowUpRight size={14} aria-hidden="true" />
        </button>
      </div>
    </article>
  );
}
