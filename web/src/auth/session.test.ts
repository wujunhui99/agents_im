import { describe, expect, it } from 'vitest';
import { AUTH_STORAGE_KEY, readStoredSession, type AuthSession } from './session';

class MemoryStorage implements Storage {
  private values = new Map<string, string>();

  get length() {
    return this.values.size;
  }

  clear() {
    this.values.clear();
  }

  getItem(key: string) {
    return this.values.get(key) ?? null;
  }

  key(index: number) {
    return Array.from(this.values.keys())[index] ?? null;
  }

  removeItem(key: string) {
    this.values.delete(key);
  }

  setItem(key: string, value: string) {
    this.values.set(key, value);
  }
}

describe('auth session storage', () => {
  it('preserves durable avatar fields when restoring a persisted session', () => {
    const storage = new MemoryStorage();
    storage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'test-token',
        expiresAt: '2026-05-07T00:00:00Z',
        user: {
          userId: '1001',
          email: 'alice@example.com',
          displayName: 'Alice',
          avatarMediaId: 'med_avatar_1',
          avatarUrl: '/c/resource/avatars/med_avatar_1',
        },
      } satisfies AuthSession),
    );

    const session = readStoredSession(storage);

    expect(session?.user.avatarMediaId).toBe('med_avatar_1');
    expect(session?.user.avatarUrl).toBe('/c/resource/avatars/med_avatar_1');
  });
});

describe('legacy session compatibility', () => {
  it('restores a pre-#704 session that only has identifier, so logged-in users are not evicted', () => {
    const storage = new MemoryStorage();
    storage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'legacy-token',
        user: { userId: '1001', identifier: 'alice_001', displayName: '' },
      }),
    );

    const session = readStoredSession(storage);

    expect(session?.token).toBe('legacy-token');
    expect(session?.user.email).toBe('');
    expect(session?.user.displayName).toBe('alice_001');
  });

  it('restores display name from email handle for new sessions', () => {
    const storage = new MemoryStorage();
    storage.setItem(
      AUTH_STORAGE_KEY,
      JSON.stringify({
        token: 'new-token',
        user: { userId: '1001', email: 'alice@example.com', displayName: '' },
      }),
    );

    expect(readStoredSession(storage)?.user.displayName).toBe('alice');
  });
});
