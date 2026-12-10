import { AlertTriangle, Inbox, RefreshCw } from 'lucide-react';
import type { ReactNode } from 'react';
import { Button } from './Button';

type ErrorStateProps = {
  title: string;
  description?: string;
  /** Retry label already localized; omit to hide the retry button. */
  retryLabel?: string;
  onRetry?: () => void;
  retrying?: boolean;
  className?: string;
  icon?: ReactNode;
};

/** Shared error presentation: never render an empty state for a failed load. */
export function ErrorState({
  title,
  description,
  retryLabel,
  onRetry,
  retrying = false,
  className = '',
  icon,
}: ErrorStateProps) {
  return (
    <div className={`state-block error-state ${className}`.trim()} role="alert">
      <span className="state-block-icon state-block-icon-error" aria-hidden="true">
        {icon ?? <AlertTriangle size={26} />}
      </span>
      <strong className="state-block-title">{title}</strong>
      {description ? <p className="state-block-description">{description}</p> : null}
      {onRetry ? (
        <Button
          variant="tonal"
          className="state-block-action"
          onClick={onRetry}
          disabled={retrying}
          loading={retrying}
        >
          {!retrying ? <RefreshCw size={16} aria-hidden="true" /> : null}
          <span>{retryLabel}</span>
        </Button>
      ) : null}
    </div>
  );
}

type EmptyStateProps = {
  title: string;
  description?: string;
  icon?: ReactNode;
  action?: ReactNode;
  className?: string;
};

export function EmptyState({ title, description, icon, action, className = '' }: EmptyStateProps) {
  return (
    <div className={`state-block empty-state ${className}`.trim()}>
      <span className="state-block-icon" aria-hidden="true">
        {icon ?? <Inbox size={26} />}
      </span>
      <strong className="state-block-title">{title}</strong>
      {description ? <p className="state-block-description">{description}</p> : null}
      {action ? <div className="state-block-action">{action}</div> : null}
    </div>
  );
}
