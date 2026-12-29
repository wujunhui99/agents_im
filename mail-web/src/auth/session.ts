import type { AuthResponse } from '../api/auth';

/** Dedicated key: never share the Agents IM login session. */
export const MAIL_AUTH_STORAGE_KEY = 'agents_im.mail.auth.v1';

export type MailSessionUser = {
  userId: string;
  email: string;
  displayName: string;
  name?: string;
  accountType?: string;
};

export type MailSession = {
  token: string;
  expiresAt?: string;
  user: MailSessionUser;
};

export function createSessionFromAuth(response: AuthResponse): MailSession {
  return {
    token: response.token,
    expiresAt: response.expires_at,
    user: {
      userId: response.user_id,
      email: response.email,
      displayName: response.display_name || response.name || response.email,
      name: response.name,
      accountType: response.account_type,
    },
  };
}

export function isSessionExpired(session: MailSession, now = Date.now()): boolean {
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

export function readStoredSession(storage?: Storage, now = Date.now()): MailSession | null {
  const store = resolveStorage(storage);
  if (!store) {
    return null;
  }
  let raw: string | null;
  try {
    raw = store.getItem(MAIL_AUTH_STORAGE_KEY);
  } catch {
    return null;
  }
  if (!raw) {
    return null;
  }
  try {
    const parsed = JSON.parse(raw) as Partial<MailSession> | null;
    const user = parsed?.user;
    if (
      !parsed ||
      typeof parsed.token !== 'string' ||
      !parsed.token ||
      !user ||
      typeof user.userId !== 'string' ||
      typeof user.email !== 'string'
    ) {
      store.removeItem(MAIL_AUTH_STORAGE_KEY);
      return null;
    }
    const session: MailSession = {
      token: parsed.token,
      expiresAt: typeof parsed.expiresAt === 'string' ? parsed.expiresAt : undefined,
      user: {
        userId: user.userId,
        email: user.email,
        displayName:
          typeof user.displayName === 'string' && user.displayName ? user.displayName : user.email,
        name: typeof user.name === 'string' ? user.name : undefined,
        accountType: typeof user.accountType === 'string' ? user.accountType : undefined,
      },
    };
    if (isSessionExpired(session, now)) {
      store.removeItem(MAIL_AUTH_STORAGE_KEY);
      return null;
    }
    return session;
  } catch {
    store.removeItem(MAIL_AUTH_STORAGE_KEY);
    return null;
  }
}

export function writeStoredSession(session: MailSession, storage?: Storage): void {
  const store = resolveStorage(storage);
  if (!store) {
    return;
  }
  try {
    store.setItem(MAIL_AUTH_STORAGE_KEY, JSON.stringify(session));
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
    store.removeItem(MAIL_AUTH_STORAGE_KEY);
  } catch {
    // ignore
  }
}
