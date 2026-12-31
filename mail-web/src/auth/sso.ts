/** Non-secret marker cookie set alongside the shared HttpOnly session cookie. */
export const SSO_HINT_COOKIE = 'agents_im_sso';

function cookieHeader(): string {
  try {
    return typeof document === 'undefined' ? '' : document.cookie;
  } catch {
    return '';
  }
}

/** True when the browser currently holds the shared agtim.io session marker. */
export function hasSsoHint(cookie: string = cookieHeader()): boolean {
  return new RegExp(`(?:^|;\\s*)${SSO_HINT_COOKIE}=1(?:;|$)`).test(cookie);
}

/** Origin of the main Agents IM web app used for shared passkey/SSO login. */
export const AGENTS_IM_WEB_ORIGIN =
  (import.meta.env.VITE_AGENTS_IM_WEB_ORIGIN ?? '').trim().replace(/\/+$/, '') || 'https://agtim.io';

export const MAIL_WEB_ORIGIN = 'https://mail.agtim.io';

const ALLOWED_RETURN_ORIGINS = new Set([AGENTS_IM_WEB_ORIGIN, MAIL_WEB_ORIGIN]);

/** Validates the optional return_origin returned by the social login exchange. */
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

export function sharedLoginHref(): string {
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const returnTo = encodeURIComponent(`${origin}/`);
  return `${AGENTS_IM_WEB_ORIGIN}/login?return_to=${returnTo}`;
}
