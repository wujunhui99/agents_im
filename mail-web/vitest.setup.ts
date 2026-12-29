import '@testing-library/jest-dom/vitest';

// Node 25+ ships a stub global localStorage that is missing Storage methods.
// Replace it with a plain in-memory implementation so tests can use it normally.
if (typeof localStorage === 'undefined' || typeof localStorage.clear !== 'function') {
  const store = new Map<string, string>();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    writable: true,
    value: {
      clear(): void {
        store.clear();
      },
      getItem(key: string): string | null {
        return store.has(key) ? store.get(key)! : null;
      },
      setItem(key: string, value: string): void {
        store.set(String(key), String(value));
      },
      removeItem(key: string): void {
        store.delete(key);
      },
      key(index: number): string | null {
        return [...store.keys()][index] ?? null;
      },
      get length(): number {
        return store.size;
      },
    },
  });
}
