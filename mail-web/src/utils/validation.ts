/**
 * Client-side format validation only. Reserved-prefix rules are enforced by
 * the mailbox service so the private anti-abuse list is never shipped in the
 * public browser bundle. Returns a localized error message, or null when the
 * format is acceptable. The backend remains the source of truth
 * (ALREADY_EXISTS / INVALID_ARGUMENT).
 */
import { getLocale, translate, type Locale } from '../i18n';

export function validateMailboxPrefix(
  prefix: string,
  locale: Locale = getLocale(),
): string | null {
  if (!prefix) {
    return translate(locale, 'validation.prefix.required');
  }
  if (/\s/.test(prefix)) {
    return translate(locale, 'validation.prefix.whitespace');
  }
  if (prefix.length < 3 || prefix.length > 32) {
    return translate(locale, 'validation.prefix.length');
  }
  if (/[A-Z]/.test(prefix)) {
    return translate(locale, 'validation.prefix.lowercase');
  }
  if (!/^[a-z0-9._-]+$/.test(prefix)) {
    return translate(locale, 'validation.prefix.characters');
  }
  if (!/^[a-z0-9]/.test(prefix) || !/[a-z0-9]$/.test(prefix)) {
    return translate(locale, 'validation.prefix.edges');
  }
  if (prefix.includes('..')) {
    return translate(locale, 'validation.prefix.dots');
  }
  return null;
}

export function isValidEmail(email: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim());
}
