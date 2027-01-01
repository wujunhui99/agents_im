import { RefreshCw, TriangleAlert } from 'lucide-react';
import { useI18n } from '../i18n';

export function PageError({
  title,
  message,
  onRetry,
  retrying = false,
}: {
  title?: string;
  message: string;
  onRetry: () => void;
  retrying?: boolean;
}) {
  const { t } = useI18n();
  return (
    <section className="empty-panel page-error" role="alert">
      <span className="empty-panel__icon empty-panel__icon--warning" aria-hidden="true">
        <TriangleAlert size={22} />
      </span>
      <h2>{title ?? t('pageError.title')}</h2>
      <p>{message}</p>
      <button type="button" className="btn btn--secondary" onClick={onRetry} disabled={retrying}>
        {retrying ? (
          <span className="spinner" aria-hidden="true" />
        ) : (
          <RefreshCw size={15} aria-hidden="true" />
        )}
        {retrying ? t('common.retrying') : t('common.retry')}
      </button>
    </section>
  );
}
