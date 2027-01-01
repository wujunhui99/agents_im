import { getLocale, type Locale } from '../i18n';

export function parseUsdToCents(value: string | number): number | null {
  const raw =
    typeof value === 'number'
      ? Number.isFinite(value)
        ? value.toFixed(2)
        : ''
      : String(value ?? '').trim().replace(/,/g, '');
  if (!/^\d+(\.\d+)?$/.test(raw)) {
    return null;
  }
  const cents = Math.round(Number(raw) * 100);
  return Number.isSafeInteger(cents) ? cents : null;
}

export function formatUsdCents(cents: number, currency = 'USD'): string {
  try {
    return new Intl.NumberFormat('en-US', {
      style: 'currency',
      currency: currency || 'USD',
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    }).format(cents / 100);
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency || 'USD'}`;
  }
}

export function formatOrderAmount(order: {
  amount_usd?: string | number;
  currency?: string;
}): string {
  const currency = order.currency || 'USD';
  const numeric = Number(order.amount_usd);
  if (typeof order.amount_usd === 'number' || order.amount_usd !== undefined) {
    if (Number.isFinite(numeric)) {
      return formatUsdCents(Math.round(numeric * 100), currency);
    }
    if (typeof order.amount_usd === 'string' && order.amount_usd.trim()) {
      return order.amount_usd;
    }
  }
  return '—';
}

function validDate(iso?: string): Date | null {
  if (!iso) {
    return null;
  }
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? null : date;
}

const pad = (value: number) => String(value).padStart(2, '0');

function formatLongDate(date: Date, locale: Locale): string {
  if (locale === 'en-US') {
    return new Intl.DateTimeFormat('en-US', {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
    }).format(date);
  }
  return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`;
}

function formatMonthDay(date: Date, locale: Locale): string {
  if (locale === 'en-US') {
    return new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' }).format(date);
  }
  return `${date.getMonth() + 1}月${date.getDate()}日`;
}

export function formatDate(iso?: string, locale: Locale = getLocale()): string {
  const date = validDate(iso);
  if (!date) {
    return '—';
  }
  return formatLongDate(date, locale);
}

export function formatDateTime(iso?: string, locale: Locale = getLocale()): string {
  const date = validDate(iso);
  if (!date) {
    return '—';
  }
  return `${formatLongDate(date, locale)} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function formatMailListTime(
  iso?: string,
  now: Date = new Date(),
  locale: Locale = getLocale(),
): string {
  const date = validDate(iso);
  if (!date) {
    return '—';
  }
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  if (sameDay) {
    return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }
  if (date.getFullYear() === now.getFullYear()) {
    return formatMonthDay(date, locale);
  }
  return formatLongDate(date, locale);
}

export function formatBytes(bytes?: number): string {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes < 0) {
    return '—';
  }
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  const units = ['KB', 'MB', 'GB', 'TB'];
  let value = bytes / 1024;
  let unitIndex = 0;
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024;
    unitIndex += 1;
  }
  const rounded = value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1) : value.toFixed(2);
  return `${rounded.replace(/\.0+$/, '')} ${units[unitIndex]}`;
}

export function initials(value: string): string {
  const trimmed = (value ?? '').trim();
  if (!trimmed) {
    return '?';
  }
  const first = Array.from(trimmed)[0] ?? '?';
  return first.toUpperCase();
}

export function shortId(value: string, head = 10, tail = 4): string {
  if (value.length <= head + tail + 1) {
    return value;
  }
  return `${value.slice(0, head)}…${value.slice(-tail)}`;
}
