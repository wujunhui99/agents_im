import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  AUTHORIZE_PATH,
  PENDING_LOGIN_RETURN_KEY,
  consumePendingLoginReturnTo,
  loginReturnTo,
  navigateBackAfterLogin,
  rememberLoginReturnTo,
  safeReturnOrigin,
  safeReturnTo,
} from './returnTo';

const origin = 'https://agtim.xyz';

describe('return_to safety', () => {
  it('accepts the same-origin authorize path', () => {
    expect(safeReturnTo(`${origin}/c/auth/oauth/authorize?client_id=mcp_1`, origin)).toBe(
      '/c/auth/oauth/authorize?client_id=mcp_1',
    );
  });

  it('accepts a relative authorize path', () => {
    expect(safeReturnTo('/c/auth/oauth/authorize?client_id=mcp_1&state=s', origin)).toBe(
      '/c/auth/oauth/authorize?client_id=mcp_1&state=s',
    );
  });

  it('rejects another origin', () => {
    expect(safeReturnTo('https://evil.example/oauth/authorize', origin)).toBeNull();
  });

  it('rejects protocol-relative URLs', () => {
    expect(safeReturnTo('//evil.example/oauth/authorize', origin)).toBeNull();
  });

  it('rejects non-authorize paths', () => {
    expect(safeReturnTo('/login?return_to=/oauth/authorize', origin)).toBeNull();
    expect(safeReturnTo('/c/auth/oauth/authorize-evil', origin)).toBeNull();
    expect(safeReturnTo(`${origin}/admin`, origin)).toBeNull();
  });

  it('accepts only the mail.agtim.io home page for shared SSO login returns', () => {
    expect(safeReturnTo('https://mail.agtim.io/', origin)).toBe('https://mail.agtim.io/');
    expect(safeReturnTo('https://mail.agtim.io', origin)).toBe('https://mail.agtim.io/');
    expect(safeReturnTo('https://mail.agtim.io/mailboxes', origin)).toBeNull();
    expect(safeReturnTo('https://mail.agtim.io/?next=/x', origin)).toBeNull();
    expect(safeReturnTo('https://mail.agtim.io.evil.example/', origin)).toBeNull();
    expect(safeReturnTo('https://evil@mail.agtim.io/', origin)).toBeNull();
  });

  it('rejects empty values', () => {
    expect(safeReturnTo('', origin)).toBeNull();
    expect(safeReturnTo(null, origin)).toBeNull();
    expect(safeReturnTo('   ', origin)).toBeNull();
  });

  it('reads return_to from a query string', () => {
    expect(loginReturnTo('?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1', origin)).toBe(
      '/c/auth/oauth/authorize?client_id=mcp_1',
    );
  });

  it('navigates the browser only for a safe return_to', () => {
    const assign = vi.fn();
    const locationLike = { origin, assign };
    expect(navigateBackAfterLogin(locationLike, '?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1')).toBe(
      '/c/auth/oauth/authorize?client_id=mcp_1',
    );
    expect(assign).toHaveBeenCalledWith('/c/auth/oauth/authorize?client_id=mcp_1');

    const evilAssign = vi.fn();
    expect(
      navigateBackAfterLogin(
        { origin, assign: evilAssign },
        `?return_to=${encodeURIComponent('https://evil.example/oauth/authorize')}`,
      ),
    ).toBeNull();
    expect(evilAssign).not.toHaveBeenCalled();
  });

  it('exports the canonical authorize path', () => {
    expect(AUTHORIZE_PATH).toBe('/c/auth/oauth/authorize');
  });
});

describe('social login return_to persistence', () => {
  beforeEach(() => {
    sessionStorage.clear();
  });

  afterEach(() => {
    sessionStorage.clear();
  });

  it('remembers a safe return_to across the provider redirect and consumes it once', () => {
    expect(
      rememberLoginReturnTo(sessionStorage, '?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1', origin),
    ).toBe('/c/auth/oauth/authorize?client_id=mcp_1');
    expect(sessionStorage.getItem(PENDING_LOGIN_RETURN_KEY)).toBe('/c/auth/oauth/authorize?client_id=mcp_1');
    expect(consumePendingLoginReturnTo(sessionStorage, origin)).toBe('/c/auth/oauth/authorize?client_id=mcp_1');
    expect(consumePendingLoginReturnTo(sessionStorage, origin)).toBeNull();
  });

  it('re-validates the remembered value and rejects tampering', () => {
    sessionStorage.setItem(PENDING_LOGIN_RETURN_KEY, 'https://evil.example/oauth/authorize');
    expect(consumePendingLoginReturnTo(sessionStorage, origin)).toBeNull();
    expect(sessionStorage.getItem(PENDING_LOGIN_RETURN_KEY)).toBeNull();

    sessionStorage.setItem(PENDING_LOGIN_RETURN_KEY, '/not-authorize');
    expect(consumePendingLoginReturnTo(sessionStorage, origin)).toBeNull();
  });

  it('clears a stale value when a later login page has no safe return_to', () => {
    rememberLoginReturnTo(sessionStorage, '?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1', origin);
    expect(rememberLoginReturnTo(sessionStorage, '', origin)).toBeNull();
    expect(consumePendingLoginReturnTo(sessionStorage, origin)).toBeNull();
  });

  it('navigates to the pending target when the completion URL has no return_to', () => {
    rememberLoginReturnTo(sessionStorage, '?return_to=%2Fc%2Fauth%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1', origin);
    const assign = vi.fn();
    expect(navigateBackAfterLogin({ origin, assign }, '?code=login-code')).toBe(
      '/c/auth/oauth/authorize?client_id=mcp_1',
    );
    expect(assign).toHaveBeenCalledWith('/c/auth/oauth/authorize?client_id=mcp_1');
    expect(sessionStorage.getItem(PENDING_LOGIN_RETURN_KEY)).toBeNull();
  });
});


describe('return_origin safety', () => {
  it('accepts allowlisted cross-origin returns and ignores the current origin', () => {
    expect(safeReturnOrigin('https://mail.agtim.io', 'https://agtim.io')).toBe('https://mail.agtim.io/');
    expect(safeReturnOrigin('https://agtim.io', 'https://mail.agtim.io')).toBe('https://agtim.io/');
    expect(safeReturnOrigin('https://agtim.io', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('https://uat.agtim.xyz', 'https://uat.agtim.xyz')).toBeNull();
  });

  it('rejects foreign origins, paths, queries and malformed values', () => {
    expect(safeReturnOrigin('https://evil.example', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('https://mail.agtim.io/mailboxes', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('https://mail.agtim.io/?next=/x', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('javascript:alert(1)', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin('', 'https://agtim.io')).toBeNull();
    expect(safeReturnOrigin(null, 'https://agtim.io')).toBeNull();
  });
});
