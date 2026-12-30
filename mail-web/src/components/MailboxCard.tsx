import { ArrowUpRight, Mail } from 'lucide-react';
import type { Mailbox } from '../api/mail';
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
  const readOnly = mailbox.status === 'read_only';
  return (
    <article className={`mailbox-card mailbox-card--${variant}`} data-testid={`mailbox-${mailbox.address}`}>
      <div className="mailbox-card__top">
        <span className="mailbox-card__icon" aria-hidden="true">
          <Mail size={18} />
        </span>
        <span className="mailbox-card__badges">
          {mailbox.is_primary ? <span className="badge badge--gold">主邮箱</span> : null}
          {mailbox.org_id ? <span className="badge badge--muted">组织共享</span> : null}
          <span className={`badge ${readOnly ? 'badge--warning' : 'badge--success'}`}>
            {readOnly ? '只读' : '可用'}
          </span>
        </span>
      </div>
      <div className="mailbox-card__main">
        <p className="mailbox-card__address mono">{mailbox.address}</p>
        <p className="mailbox-card__meta">
          域名 <span className="mono">{mailbox.domain}</span>
        </p>
      </div>
      <div className="mailbox-card__foot">
        <CopyButton value={mailbox.address} label="复制地址" iconOnly />
        <button
          type="button"
          className="btn btn--secondary btn--sm"
          onClick={() => onOpen(mailbox)}
        >
          打开收件箱
          <ArrowUpRight size={14} aria-hidden="true" />
        </button>
      </div>
    </article>
  );
}
