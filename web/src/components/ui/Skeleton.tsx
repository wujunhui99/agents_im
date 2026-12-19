import type { ReactNode } from 'react';

/**
 * Skeleton primitives used while first-screen data loads. They reserve the
 * final geometry so a slow request does not cause a layout jump.
 */
export function Skeleton({
  width,
  height = 16,
  radius = 'sm',
  className = '',
}: {
  width?: number | string;
  height?: number | string;
  radius?: 'sm' | 'md' | 'lg' | 'full';
  className?: string;
}) {
  return (
    <span
      className={`skeleton skeleton-${radius} ${className}`.trim()}
      style={{ width, height }}
      aria-hidden="true"
    />
  );
}

export function ConversationListSkeleton({ rows = 6 }: { rows?: number }) {
  return (
    <div className="skeleton-list" data-testid="conversation-skeleton" aria-hidden="true">
      {Array.from({ length: rows }, (_, index) => (
        <div className="skeleton-row" key={index}>
          <Skeleton width={44} height={44} radius="full" />
          <div className="skeleton-row-lines">
            <Skeleton width={`${52 + (index % 3) * 8}%`} height={14} />
            <Skeleton width={`${72 - (index % 2) * 12}%`} height={12} />
          </div>
          <Skeleton width={32} height={12} />
        </div>
      ))}
    </div>
  );
}

export function ContactListSkeleton({ rows = 5 }: { rows?: number }) {
  return (
    <div className="skeleton-list" data-testid="contact-skeleton" aria-hidden="true">
      {Array.from({ length: rows }, (_, index) => (
        <div className="skeleton-row" key={index}>
          <Skeleton width={42} height={42} radius="full" />
          <div className="skeleton-row-lines">
            <Skeleton width={`${40 + (index % 3) * 10}%`} height={14} />
            <Skeleton width={`${64 - (index % 2) * 10}%`} height={12} />
          </div>
        </div>
      ))}
    </div>
  );
}

export function CardSkeleton({ lines = 3, className = '' }: { lines?: number; className?: string }) {
  return (
    <div className={`skeleton-card ${className}`.trim()} aria-hidden="true">
      <Skeleton width="38%" height={18} />
      {Array.from({ length: lines }, (_, index) => (
        <Skeleton key={index} width={`${92 - index * 10}%`} height={12} />
      ))}
    </div>
  );
}

export function StateSkeleton({
  children,
  label,
}: {
  children: ReactNode;
  label: string;
}) {
  return (
    <div className="state-skeleton" role="status" aria-label={label}>
      {children}
      <span className="sr-only">{label}</span>
    </div>
  );
}
