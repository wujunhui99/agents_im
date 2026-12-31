import { emailHandle } from '../utils/profileDisplay';

export const AUTH_STORAGE_KEY = 'agents_im.auth.v1';

export type AuthUser = {
  userId: string;
  // 旧缓存 session 可能没有 email（#704 前）；/me 刷新后补全。
  email?: string;
  displayName: string;
  name?: string;
  gender?: string;
  birth_date?: string;
  region?: string;
  accountType?: 'user' | 'agent' | 'admin' | 'test';
  avatarMediaId?: string;
  avatarUrl?: string;
};

export type AuthSession = {
  token: string;
  user: AuthUser;
  expiresAt?: string;
};

export function readStoredSession(storage: Storage = localStorage): AuthSession | null {
  const raw = storage.getItem(AUTH_STORAGE_KEY);
  if (!raw) {
    return null;
  }

  try {
    const parsed = JSON.parse(raw) as Partial<AuthSession>;
    if (!parsed.token || !parsed.user?.userId) {
      storage.removeItem(AUTH_STORAGE_KEY);
      return null;
    }
    // 兼容 #704 之前缓存的 session：没有 email 时保留登录态，等 /me 刷新补全。
    // 旧 identifier 只作为展示兜底，不再当作身份/登录凭据。
    const legacyIdentifier = (parsed.user as { identifier?: string }).identifier;
    const email = parsed.user.email ?? '';

    return {
      token: parsed.token,
      expiresAt: parsed.expiresAt,
      user: {
        userId: parsed.user.userId,
        email,
        displayName: parsed.user.displayName || emailHandle(email) || legacyIdentifier || '',
        name: parsed.user.name,
        gender: parsed.user.gender,
        birth_date: parsed.user.birth_date,
        region: parsed.user.region,
        accountType: parsed.user.accountType,
        avatarMediaId: parsed.user.avatarMediaId,
        avatarUrl: parsed.user.avatarUrl,
      },
    };
  } catch {
    storage.removeItem(AUTH_STORAGE_KEY);
    return null;
  }
}

export function writeStoredSession(session: AuthSession, storage: Storage = localStorage) {
  storage.setItem(AUTH_STORAGE_KEY, JSON.stringify(session));
}

export function clearStoredSession(storage: Storage = localStorage) {
  storage.removeItem(AUTH_STORAGE_KEY);
}
