import type { TFunction } from '../i18n';

type RelativeTimeOptions = {
  locale: string;
  t: TFunction;
  formatDate: (value: Date | number | string, options?: Intl.DateTimeFormatOptions) => string;
  now?: number;
};

/**
 * Human relative time for conversation rows. Intl handles the locale-specific
 * formatting, so the English UI never falls back to Chinese units.
 */
export function formatRelativeTime(
  timestamp: number,
  { locale, t, formatDate, now = Date.now() }: RelativeTimeOptions,
): string {
  if (!Number.isFinite(timestamp) || timestamp <= 0) {
    return '';
  }
  const diffMs = timestamp - now;
  const absSeconds = Math.abs(diffMs) / 1000;
  if (absSeconds < 60) {
    return t('messages.time.justNow');
  }
  const minutes = Math.round(diffMs / 60_000);
  if (Math.abs(minutes) < 60) {
    // Intl.RelativeTimeFormat gives natural "5 minutes ago" / "5 分钟前".
    try {
      return new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' }).format(minutes, 'minute');
    } catch {
      return t('messages.time.minutesAgo', { count: Math.abs(minutes) });
    }
  }
  const hours = Math.round(minutes / 60);
  if (Math.abs(hours) < 24) {
    try {
      return new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' }).format(hours, 'hour');
    } catch {
      return t('messages.time.hoursAgo', { count: Math.abs(hours) });
    }
  }
  const days = Math.round(hours / 24);
  if (Math.abs(days) < 7) {
    try {
      return new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' }).format(days, 'day');
    } catch {
      return t('messages.time.daysAgo', { count: Math.abs(days) });
    }
  }
  const date = new Date(timestamp);
  return formatDate(date, { month: 'short', day: 'numeric' });
}

/** Mask the local part of an email for success notices. */
export function maskEmail(email: string): string {
  const trimmed = (email ?? '').trim();
  const at = trimmed.indexOf('@');
  if (at <= 0) {
    return trimmed;
  }
  const local = trimmed.slice(0, at);
  const domain = trimmed.slice(at + 1);
  if (local.length <= 2) {
    return `${local.slice(0, 1)}***@${domain}`;
  }
  return `${local.slice(0, 1)}***${local.slice(-1)}@${domain}`;
}
