import { describe, expect, it, vi } from 'vitest';
import { AUTHORIZE_PATH, loginReturnTo, navigateBackAfterLogin, safeReturnTo } from './returnTo';

const origin = 'https://agtim.xyz';

describe('return_to safety', () => {
  it('accepts the same-origin authorize path', () => {
    expect(safeReturnTo(`${origin}/oauth/authorize?client_id=mcp_1`, origin)).toBe(
      '/oauth/authorize?client_id=mcp_1',
    );
  });

  it('accepts a relative authorize path', () => {
    expect(safeReturnTo('/oauth/authorize?client_id=mcp_1&state=s', origin)).toBe(
      '/oauth/authorize?client_id=mcp_1&state=s',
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
    expect(safeReturnTo('/oauth/authorize-evil', origin)).toBeNull();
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
    expect(loginReturnTo('?return_to=%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1', origin)).toBe(
      '/oauth/authorize?client_id=mcp_1',
    );
  });

  it('navigates the browser only for a safe return_to', () => {
    const assign = vi.fn();
    const locationLike = { origin, assign };
    expect(navigateBackAfterLogin(locationLike, '?return_to=%2Foauth%2Fauthorize%3Fclient_id%3Dmcp_1')).toBe(
      '/oauth/authorize?client_id=mcp_1',
    );
    expect(assign).toHaveBeenCalledWith('/oauth/authorize?client_id=mcp_1');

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
    expect(AUTHORIZE_PATH).toBe('/oauth/authorize');
  });
});
