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
