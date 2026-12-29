import { RefreshCw, TriangleAlert } from 'lucide-react';

export function PageError({
  title = '暂时无法加载数据',
  message,
  onRetry,
  retrying = false,
}: {
  title?: string;
  message: string;
  onRetry: () => void;
  retrying?: boolean;
}) {
  return (
    <section className="empty-panel page-error" role="alert">
      <span className="empty-panel__icon empty-panel__icon--warning" aria-hidden="true">
        <TriangleAlert size={22} />
      </span>
      <h2>{title}</h2>
      <p>{message}</p>
      <button type="button" className="btn btn--secondary" onClick={onRetry} disabled={retrying}>
        {retrying ? (
          <span className="spinner" aria-hidden="true" />
        ) : (
          <RefreshCw size={15} aria-hidden="true" />
        )}
        {retrying ? '正在重试…' : '重试'}
      </button>
    </section>
  );
}
