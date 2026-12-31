import { describe, expect, it } from 'vitest';
import {
  clearStoredSession,
  CONSOLE_AUTH_STORAGE_KEY,
  createSessionFromAuth,
  isAdminAuthResponse,
  readStoredSession,
  writeStoredSession,
} from './session';

function makeStorage(): Storage {
  const data = new Map<string, string>();
  return {
    clear: () => data.clear(),
    getItem: (key) => data.get(key) ?? null,
    key: (index) => [...data.keys()][index] ?? null,
    get length() {
      return data.size;
    },
    removeItem: (key) => {
      data.delete(key);
    },
    setItem: (key, value) => {
      data.set(key, value);
    },
  };
}

const authResponse = {
  user_id: 'hum_admin',
  email: 'admin@agenticim.xyz',
  display_name: 'Admin',
  account_type: 'admin',
  token: 'admin-token',
  expires_at: '2099-01-01T00:00:00Z',
};

describe('console session storage', () => {
  it('uses a dedicated console key and never the main-web key', () => {
    expect(CONSOLE_AUTH_STORAGE_KEY).toBe('agents_im.console.auth.v1');
    expect(CONSOLE_AUTH_STORAGE_KEY).not.toBe('agents_im.auth.v1');
  });

  it('only accepts administrator auth responses', () => {
    expect(isAdminAuthResponse(authResponse)).toBe(true);
    expect(isAdminAuthResponse({ account_type: 'user' })).toBe(false);
    expect(isAdminAuthResponse({ account_type: 'agent' })).toBe(false);
    expect(isAdminAuthResponse({})).toBe(false);
  });

  it('round-trips a console admin session', () => {
    const storage = makeStorage();
    const session = createSessionFromAuth(authResponse);
    writeStoredSession(session, storage);
    expect(readStoredSession(storage)).toEqual(session);
    clearStoredSession(storage);
    expect(readStoredSession(storage)).toBeNull();
  });

  it('drops a stored non-admin session instead of trusting it', () => {
    const storage = makeStorage();
    storage.setItem(
      CONSOLE_AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'user-token',
        user: { userId: 'hum_user', email: 'user@example.test', displayName: 'User', accountType: 'user' },
      }),
    );
    expect(readStoredSession(storage)).toBeNull();
    expect(storage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
  });

  it('drops expired and malformed sessions', () => {
    const storage = makeStorage();
    storage.setItem(
      CONSOLE_AUTH_STORAGE_KEY,
      JSON.stringify({ ...createSessionFromAuth(authResponse), expiresAt: '2000-01-01T00:00:00Z' }),
    );
    expect(readStoredSession(storage)).toBeNull();
    storage.setItem(CONSOLE_AUTH_STORAGE_KEY, '{not-json');
    expect(readStoredSession(storage)).toBeNull();
  });
});