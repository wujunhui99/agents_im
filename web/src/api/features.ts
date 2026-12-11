export type FeatureFlags = {
  payments_enabled: boolean;
  /** 服务端 PASSKEY_ENABLED；缺失时按关闭处理。 */
  passkey_enabled?: boolean;
  /** 内部 Eino AI 助手的公开 id；仅启用该入口的部署（UAT）会设置。 */
  ai_helper_public_id?: string;
  ai_helper_name?: string;
  ai_helper_enabled?: boolean;
  environment?: string;
};

const CACHE_KEY = 'agents-im.features.v1';
const CACHE_TTL_MS = 12 * 60 * 60 * 1000;

type CachedFeatureFlags = {
  flags: FeatureFlags;
  cachedAt: number;
};

function defaultStorage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage;
  } catch {
    return null;
  }
}

function isFeatureFlags(value: unknown): value is FeatureFlags {
  return (
    typeof value === 'object' &&
    value !== null &&
    typeof (value as { payments_enabled?: unknown }).payments_enabled === 'boolean'
  );
}

/**
 * Last-known feature flags, used only to paint the Credit card on the first
 * frame. The card always revalidates with `/features` on mount; this cache just
 * keeps the card from waiting a full round trip before it can render.
 */
export function readCachedFeatureFlags(now = Date.now(), storage = defaultStorage()): FeatureFlags | null {
  if (!storage) {
    return null;
  }
  let raw: string | null;
  try {
    raw = storage.getItem(CACHE_KEY);
  } catch {
    return null;
  }
  if (!raw) {
    return null;
  }
  try {
    const parsed = JSON.parse(raw) as Partial<CachedFeatureFlags>;
    const fresh =
      typeof parsed.cachedAt === 'number' &&
      parsed.cachedAt <= now + 60_000 &&
      now - parsed.cachedAt <= CACHE_TTL_MS;
    if (!fresh || !isFeatureFlags(parsed.flags)) {
      storage.removeItem(CACHE_KEY);
      return null;
    }
    return parsed.flags;
  } catch {
    try {
      storage.removeItem(CACHE_KEY);
    } catch {
      // A storage that cannot remove is still safe to ignore.
    }
    return null;
  }
}

export function cacheFeatureFlags(flags: FeatureFlags, now = Date.now(), storage = defaultStorage()): void {
  if (!storage) {
    return;
  }
  try {
    storage.setItem(CACHE_KEY, JSON.stringify({ flags, cachedAt: now } satisfies CachedFeatureFlags));
  } catch {
    // Quota/private-mode failures must not break the page.
  }
}

let inflight: Promise<FeatureFlags> | null = null;

/**
 * Fetch `/features`. Concurrent mounts share one request; the flag endpoint is
 * a static env read on the gateway, so this only ever removes duplicates.
 */
export function fetchFeatureFlags(): Promise<FeatureFlags> {
  if (inflight) {
    return inflight;
  }
  const request = (async () => {
    const base = (import.meta.env.VITE_API_BASE_URL ?? '').replace(/\/$/, '');
    // Deploy-time switches (payments, AI helper) must not be answered from a
    // heuristically cached response; the 12h local cache is a paint hint only.
    const response = await fetch(`${base}/features`, {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
    });
    if (!response.ok) {
      return { payments_enabled: false } as FeatureFlags;
    }
    return response.json() as Promise<FeatureFlags>;
  })();
  inflight = request.finally(() => {
    inflight = null;
  });
  return inflight;
}
