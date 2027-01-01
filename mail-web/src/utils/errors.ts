import { ApiError } from '../api/client';
import { getLocale, translate, type Locale } from '../i18n';

export type AuthErrorContext =
  | 'code'
  | 'requestLoginCode'
  | 'oauth';

export function asApiError(error: unknown, locale: Locale = getLocale()): ApiError {
  if (error instanceof ApiError) {
    return error;
  }
  if (error instanceof Error) {
    return new ApiError({ code: 'UNKNOWN', message: error.message, status: 0 });
  }
  return new ApiError({ code: 'UNKNOWN', message: translate(locale, 'error.generic'), status: 0 });
}

const CREDENTIAL_CODES = new Set([
  'UNAUTHENTICATED',
  'UNAUTHORIZED',
  'INVALID_CREDENTIALS',
  'INVALID_PASSWORD',
  'INVALID_CODE',
  'CODE_INVALID',
  'CODE_EXPIRED',
  'EMAIL_CODE_INVALID',
  'VERIFICATION_CODE_INVALID',
  'LOGIN_FAILED',
]);

export function describeAuthError(
  error: unknown,
  context: AuthErrorContext,
  locale: Locale = getLocale(),
): string {
  const api = asApiError(error, locale);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return translate(locale, 'error.network');
  }
  if (code === 'TOO_MANY_REQUESTS' || code === 'RATE_LIMITED' || api.status === 429) {
    return translate(locale, 'error.rateLimited');
  }
  if (context === 'code') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return translate(locale, 'error.auth.codeInvalid');
    }
  } else if (context === 'oauth') {
    if (api.status === 401 || CREDENTIAL_CODES.has(code)) {
      return translate(locale, 'error.auth.oauthInvalid');
    }
  }
  if (code === 'ALREADY_EXISTS' || code === 'USER_EXISTS' || code === 'EMAIL_EXISTS') {
    return translate(locale, 'error.auth.emailExists');
  }
  if (code === 'INVALID_ARGUMENT') {
    if (context === 'code') {
      return translate(locale, 'error.auth.codeInvalid');
    }
    return translate(locale, 'error.auth.invalidInput');
  }
  return api.message?.trim() || translate(locale, 'error.generic');
}

export function describeClaimError(error: unknown, locale: Locale = getLocale()): string {
  const api = asApiError(error, locale);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return translate(locale, 'error.network');
  }
  if (code === 'QUOTA_EXCEEDED') {
    return translate(locale, 'error.claim.quota');
  }
  if (code === 'ALREADY_EXISTS') {
    return translate(locale, 'error.claim.alreadyExists');
  }
  if (code === 'INVALID_ARGUMENT') {
    if (api.message?.toLowerCase().includes('prefix is reserved')) {
      return translate(locale, 'error.claim.reserved');
    }
    return translate(locale, 'error.claim.invalidPrefix');
  }
  return api.message?.trim() || translate(locale, 'error.claim.generic');
}

export function describeOrderError(error: unknown, locale: Locale = getLocale()): string {
  const api = asApiError(error, locale);
  const code = api.code.toUpperCase();
  if (code === 'NETWORK_ERROR') {
    return translate(locale, 'error.network');
  }
  if (code === 'INVALID_ARGUMENT') {
    return translate(locale, 'error.order.invalid');
  }
  if (code === 'QUOTA_EXCEEDED') {
    return translate(locale, 'error.order.quota');
  }
  return api.message?.trim() || translate(locale, 'error.order.generic');
}

export function describeGenericError(
  error: unknown,
  fallback?: string,
  locale: Locale = getLocale(),
): string {
  const api = asApiError(error, locale);
  if (api.code.toUpperCase() === 'NETWORK_ERROR') {
    return translate(locale, 'error.network');
  }
  return api.message?.trim() || fallback || translate(locale, 'error.generic');
}
