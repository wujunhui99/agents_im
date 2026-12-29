import { describe, expect, it } from 'vitest';
import {
  MAIL_AUTH_STORAGE_KEY,
  clearStoredSession,
  createSessionFromAuth,
  isSessionExpired,
  readStoredSession,
  writeStoredSession,
  type MailSession,
} from './session';

function storageWith(value: string): Storage {
  window.localStorage.clear();
  window.localStorage.setItem(MAIL_AUTH_STORAGE_KEY, value);
  return window.localStorage;
}

describe('mail auth session', () => {
  it('uses its own localStorage key and never the Agents IM key', () => {
    expect(MAIL_AUTH_STORAGE_KEY).toBe('agents_im.mail.auth.v1');
    expect(MAIL_AUTH_STORAGE_KEY).not.toBe('agents_im.auth.v1');
  });

  it('maps the AuthResponse into the stored session shape', () => {
    const session = createSessionFromAuth({
      user_id: 'usr_1',
      email: 'owner@example.com',
      display_name: 'Junhui',
      account_type: 'user',
      token: 'tok_1',
      expires_at: '2099-01-01T00:00:00Z',
    });
    expect(session).toEqual({
      token: 'tok_1',
      expiresAt: '2099-01-01T00:00:00Z',
      user: {
        userId: 'usr_1',
        email: 'owner@example.com',
        displayName: 'Junhui',
        name: undefined,
        accountType: 'user',
      },
    });
  });

  it('falls back to name then email when display_name is missing', () => {
    const base = {
      user_id: 'usr_1',
      email: 'owner@example.com',
      token: 'tok_1',
    };
    expect(createSessionFromAuth({ ...base, name: 'Owner' }).user.displayName).toBe('Owner');
    expect(createSessionFromAuth(base).user.displayName).toBe('owner@example.com');
  });

  it('round-trips a valid session through storage', () => {
    const session: MailSession = {
      token: 'tok_1',
      expiresAt: '2099-01-01T00:00:00Z',
      user: { userId: 'usr_1', email: 'owner@example.com', displayName: 'Owner' },
    };
    writeStoredSession(session, window.localStorage);
    expect(readStoredSession(window.localStorage)).toEqual(session);
  });

  it('returns null and clears storage for an expired session', () => {
    writeStoredSession({
      token: 'tok_old',
      expiresAt: '2000-01-01T00:00:00Z',
      user: { userId: 'usr_1', email: 'owner@example.com', displayName: 'Owner' },
    });
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
  });

  it('clears malformed or incomplete payloads', () => {
    storageWith('{not json');
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();

    storageWith(JSON.stringify({ token: 'tok', user: { email: 'a@b.c' } }));
    expect(readStoredSession(window.localStorage)).toBeNull();
    expect(window.localStorage.getItem(MAIL_AUTH_STORAGE_KEY)).toBeNull();
  });

  it('clears explicitly on logout and detects expiry with an injectable clock', () => {
    writeStoredSession(
      {
        token: 'tok_1',
        expiresAt: '2026-12-29T12:00:00Z',
        user: { userId: 'usr_1', email: 'owner@example.com', displayName: 'Owner' },
      },
      window.localStorage,
    );
    expect(isSessionExpired(readStoredSession(window.localStorage)!, Date.parse('2026-12-29T11:59:59Z'))).toBe(
      false,
    );
    expect(isSessionExpired(readStoredSession(window.localStorage)!, Date.parse('2026-12-29T12:00:00Z'))).toBe(
      true,
    );
    clearStoredSession(window.localStorage);
    expect(readStoredSession(window.localStorage)).toBeNull();
  });
});
