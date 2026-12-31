export const AUTHORIZE_PATH = '/oauth/authorize';
export const MAIL_WEB_ORIGIN = 'https://mail.agtim.io';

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

/**
 * Completes a login initiated by /oauth/authorize: navigates back to the
 * consent page when return_to is present and safe. Returns the target (or null)
 * so tests can assert without navigating.
 */
export function navigateBackAfterLogin(
  locationLike: Pick<Location, 'origin' | 'assign'> = window.location,
  search: string = window.location.search,
): string | null {
  const target = loginReturnTo(search, locationLike.origin);
  if (target) {
    locationLike.assign(target);
  }
  return target;
}
