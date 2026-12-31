import type { AuthResponse } from '../api/auth';

/** Dedicated console key: never share the Agents IM web login session. */
export const CONSOLE_AUTH_STORAGE_KEY = 'agents_im.console.auth.v1';

export type ConsoleSessionUser = {
  userId: string;
  email: string;
  displayName: string;
  name?: string;
  accountType: 'admin';
};

export type ConsoleSession = {
  token: string;
  expiresAt?: string;
  user: ConsoleSessionUser;
};

export function isAdminAuthResponse(response: Pick<AuthResponse, 'account_type'>): boolean {
  return response.account_type === 'admin';
}

export function createSessionFromAuth(response: AuthResponse): ConsoleSession {
  return {
    token: response.token,
    expiresAt: response.expires_at,
    user: {
      userId: response.user_id,
      email: response.email,
      displayName: response.display_name || response.name || response.email,
      name: response.name,
      accountType: 'admin',
    },
  };
}

export function isSessionExpired(session: ConsoleSession, now = Date.now()): boolean {
  if (!session.expiresAt) {
    return false;
  }
  const expiresAt = Date.parse(session.expiresAt);
  return Number.isFinite(expiresAt) && expiresAt <= now;
}

function resolveStorage(storage?: Storage): Storage | null {
  if (storage) {
    return storage;
  }
  try {
    return typeof window !== 'undefined' ? window.localStorage : null;
  } catch {
    return null;
  }
}

export function readStoredSession(storage?: Storage, now = Date.now()): ConsoleSession | null {
  const store = resolveStorage(storage);
  if (!store) {
    return null;
  }
  let raw: string | null;
  try {
    raw = store.getItem(CONSOLE_AUTH_STORAGE_KEY);
  } catch {
    return null;
  }
  if (!raw) {
    return null;
  }
  try {
    const parsed = JSON.parse(raw) as Partial<ConsoleSession> | null;
    const user = parsed?.user;
    if (
      !parsed ||
      typeof parsed.token !== 'string' ||
      !parsed.token ||
      !user ||
      typeof user.userId !== 'string' ||
      typeof user.email !== 'string' ||
      user.accountType !== 'admin'
    ) {
      store.removeItem(CONSOLE_AUTH_STORAGE_KEY);
      return null;
    }
    const session: ConsoleSession = {
      token: parsed.token,
      expiresAt: typeof parsed.expiresAt === 'string' ? parsed.expiresAt : undefined,
      user: {
        userId: user.userId,
        email: user.email,
        displayName:
          typeof user.displayName === 'string' && user.displayName ? user.displayName : user.email,
        name: typeof user.name === 'string' ? user.name : undefined,
        accountType: 'admin',
      },
    };
    if (isSessionExpired(session, now)) {
      store.removeItem(CONSOLE_AUTH_STORAGE_KEY);
      return null;
    }
    return session;
  } catch {
    store.removeItem(CONSOLE_AUTH_STORAGE_KEY);
    return null;
  }
}

export function writeStoredSession(session: ConsoleSession, storage?: Storage): void {
  const store = resolveStorage(storage);
  if (!store) {
    return;
  }
  try {
    store.setItem(CONSOLE_AUTH_STORAGE_KEY, JSON.stringify(session));
  } catch {
    // Storage can be full or blocked (private mode); the in-memory session still works.
  }
}

export function clearStoredSession(storage?: Storage): void {
  const store = resolveStorage(storage);
  if (!store) {
    return;
  }
  try {
    store.removeItem(CONSOLE_AUTH_STORAGE_KEY);
  } catch {
    // ignore
  }
}
