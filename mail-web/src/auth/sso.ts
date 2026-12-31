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

export function oauthStartHref(provider: 'google' | 'github'): string {
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const returnTo = encodeURIComponent(`${origin}/`);
  return `/auth/${provider}/start?return_to=${returnTo}`;
}

export function sharedLoginHref(): string {
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const returnTo = encodeURIComponent(`${origin}/`);
  return `${AGENTS_IM_WEB_ORIGIN}/login?return_to=${returnTo}`;
}
