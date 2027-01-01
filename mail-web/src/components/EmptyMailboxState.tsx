import { Mail, RefreshCw } from 'lucide-react';
import { useI18n } from '../i18n';
import { Link } from '../router';

export const EMPTY_MAILBOX_COPY_KEY = 'emptyMailbox.copy' as const;

export function EmptyMailboxState({
  onRefresh,
  refreshing = false,
}: {
  onRefresh: () => void;
  refreshing?: boolean;
}) {
  const { t } = useI18n();
  return (
    <section className="empty-agent" aria-labelledby="empty-mailbox-title">
      <div className="empty-agent__art" aria-hidden="true">
        <span className="empty-agent__ring empty-agent__ring--outer" />
        <span className="empty-agent__ring empty-agent__ring--inner" />
        <span className="empty-agent__icon">
          <Mail size={28} />
        </span>
      </div>
      <p className="eyebrow">{t('emptyMailbox.eyebrow')}</p>
      <h2 id="empty-mailbox-title">{t('emptyMailbox.title')}</h2>
      <p className="empty-agent__copy">{t('emptyMailbox.copy')}</p>
      <div className="empty-agent__actions">
        <Link to="/mailboxes" className="btn btn--primary">
          {t('emptyMailbox.claim')}
        </Link>
        <button
          type="button"
          className="btn btn--secondary"
          onClick={onRefresh}
          disabled={refreshing}
        >
          {refreshing ? (
            <span className="spinner" aria-hidden="true" />
          ) : (
            <RefreshCw size={15} aria-hidden="true" />
          )}
          {refreshing ? t('common.refreshing') : t('common.refresh')}
        </button>
      </div>
      <p className="empty-agent__foot">{t('emptyMailbox.foot')}</p>
    </section>
  );
}
