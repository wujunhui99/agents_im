export const AUTHORIZE_PATH = '/c/auth/oauth/authorize';
export const MAIL_WEB_ORIGIN = 'https://mail.agtim.io';
export const AGTIM_WEB_ORIGIN = 'https://agtim.io';
export const PENDING_LOGIN_RETURN_KEY = 'agents-im.login.return-to';

const ALLOWED_RETURN_ORIGINS = new Set([AGTIM_WEB_ORIGIN, MAIL_WEB_ORIGIN]);

/**
 * Validates the optional return_origin returned by the social login exchange.
 *
 * The completion page may return to the origin that started the login (for
 * example mail.agtim.io starts on agtim.io and returns home after the shared
 * session cookie is issued). Only the exact allowlisted origins are accepted,
 * and the current origin is handled by the existing same-origin return_to
 * logic instead (so returns null).
 */
export function safeReturnOrigin(raw: string | null | undefined, currentOrigin: string): string | null {
  const value = raw?.trim();
  if (!value) {
    return null;
  }
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return null;
  }
  if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') {
    return null;
  }
  if (parsed.username || parsed.password || parsed.search || parsed.hash) {
    return null;
  }
  if (parsed.pathname !== '' && parsed.pathname !== '/') {
    return null;
  }
  const origin = parsed.origin;
  if (origin === currentOrigin) {
    return null;
  }
  if (!ALLOWED_RETURN_ORIGINS.has(origin)) {
    return null;
  }
  return `${origin}/`;
}

/**
 * Validates a `return_to` value from the login page.
 *
 * Only same-origin URLs whose path is the MCP authorization endpoint are
 * accepted, plus the mail.agtim.io home page for the shared SSO return flow
 * (issue #730: mail-web sends passkey login to agtim.io). Crafted links cannot
 * turn the login page into an open redirect (e.g. `https://evil.example`,
 * `//evil.example`, `/oauth/authorize-evil`, `https://mail.agtim.io.evil.example`).
 * Returns the same-origin path + query + hash to navigate to, or null.
 */
export function safeReturnTo(raw: string | null | undefined, origin: string): string | null {
  const value = raw?.trim();
  if (!value) {
    return null;
  }

  let parsed: URL;
  try {
    if (value.startsWith('//')) {
      return null;
    }
    if (value.startsWith('/')) {
      parsed = new URL(value, origin);
    } else {
      parsed = new URL(value);
    }
  } catch {
    return null;
  }

  if (parsed.username || parsed.password) {
    return null;
  }
  if (parsed.origin === MAIL_WEB_ORIGIN) {
    if (parsed.pathname !== '/' || parsed.search || parsed.hash) {
      return null;
    }
    return `${parsed.origin}/`;
  }
  if (parsed.origin !== origin) {
    return null;
  }
  if (parsed.pathname !== AUTHORIZE_PATH && !parsed.pathname.startsWith(`${AUTHORIZE_PATH}/`)) {
    return null;
  }
  return `${parsed.pathname}${parsed.search}${parsed.hash}`;
}

/** Reads return_to from a query string (defaults to the current page URL). */
export function loginReturnTo(
  search: string = window.location.search,
  origin: string = window.location.origin,
): string | null {
  return safeReturnTo(new URLSearchParams(search).get('return_to'), origin);
}

function defaultSessionStorage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.sessionStorage;
  } catch {
    return null;
  }
}

/**
 * Remembers the safe post-login target across a full-page provider redirect
 * (Google/GitHub). sessionStorage is scoped to the tab and survives the trip to
 * the provider and back. An unsafe or missing return_to clears stale state.
 */
export function rememberLoginReturnTo(
  storage: Storage | null = defaultSessionStorage(),
  search: string = window.location.search,
  origin: string = window.location.origin,
): string | null {
  const target = loginReturnTo(search, origin);
  if (!storage) {
    return target;
  }
  try {
    if (target) {
      storage.setItem(PENDING_LOGIN_RETURN_KEY, target);
    } else {
      storage.removeItem(PENDING_LOGIN_RETURN_KEY);
    }
  } catch {
    // Storage may be unavailable (private mode / quota); the redirect is lost
    // but login still succeeds.
  }
  return target;
}

/** Reads and removes the remembered target, re-validating it before use. */
export function consumePendingLoginReturnTo(
  storage: Storage | null = defaultSessionStorage(),
  origin: string = window.location.origin,
): string | null {
  if (!storage) {
    return null;
  }
  let raw: string | null;
  try {
    raw = storage.getItem(PENDING_LOGIN_RETURN_KEY);
    storage.removeItem(PENDING_LOGIN_RETURN_KEY);
  } catch {
    return null;
  }
  return safeReturnTo(raw, origin);
}

export function clearPendingLoginReturnTo(storage: Storage | null = defaultSessionStorage()) {
  if (!storage) {
    return;
  }
  try {
    storage.removeItem(PENDING_LOGIN_RETURN_KEY);
  } catch {
    // Storage may be unavailable; nothing to clear.
  }
}

/**
 * Completes a login initiated by /oauth/authorize: navigates back to the
 * consent page when return_to is present (or was remembered across a social
 * login redirect) and safe. Returns the target (or null) so tests can assert
 * without navigating.
 */
export function navigateBackAfterLogin(
  locationLike: Pick<Location, 'origin' | 'assign'> = window.location,
  search: string = window.location.search,
): string | null {
  const target =
    loginReturnTo(search, locationLike.origin) ?? consumePendingLoginReturnTo(undefined, locationLike.origin);
  if (target) {
    clearPendingLoginReturnTo();
    locationLike.assign(target);
  }
  return target;
}

/** Navigates to an allowlisted return origin (always its home page). */
export function navigateToReturnOrigin(origin: string): void {
  window.location.assign(origin.endsWith('/') ? origin : origin + '/');
}
