import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cacheFeatureFlags, fetchFeatureFlags, readCachedFeatureFlags } from './features';

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe('feature flag cache', () => {
  it('round-trips flags while fresh and ignores them afterwards', () => {
    const now = 1_000_000;
    cacheFeatureFlags({ payments_enabled: true, environment: 'uat' }, now);

    expect(readCachedFeatureFlags(now + 1000)).toEqual({ payments_enabled: true, environment: 'uat' });
    expect(readCachedFeatureFlags(now + 13 * 60 * 60 * 1000)).toBeNull();
  });

  it('drops corrupt entries', () => {
    localStorage.setItem('agents-im.features.v1', 'not-json');
    expect(readCachedFeatureFlags()).toBeNull();
    expect(localStorage.getItem('agents-im.features.v1')).toBeNull();
  });

  it('rejects a value without a boolean payments_enabled', () => {
    localStorage.setItem(
      'agents-im.features.v1',
      JSON.stringify({ flags: { payments_enabled: 'yes' }, cachedAt: Date.now() }),
    );
    expect(readCachedFeatureFlags()).toBeNull();
  });
});

describe('fetchFeatureFlags', () => {
  it('shares one request between concurrent callers', async () => {
    let resolveFetch: ((response: Response) => void) | undefined;
    const fetchMock = vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          resolveFetch = resolve;
        }),
    );
    vi.stubGlobal('fetch', fetchMock);

    const first = fetchFeatureFlags();
    const second = fetchFeatureFlags();
    expect(fetchMock).toHaveBeenCalledTimes(1);

    resolveFetch?.(new Response(JSON.stringify({ payments_enabled: true }), { status: 200 }));
    await expect(first).resolves.toEqual({ payments_enabled: true });
    await expect(second).resolves.toEqual({ payments_enabled: true });
  });

  it('uses VITE_API_BASE_URL and bypasses the HTTP cache', async () => {
    vi.stubEnv('VITE_API_BASE_URL', '/api');
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ payments_enabled: true }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchFeatureFlags()).resolves.toEqual({ payments_enabled: true });
    expect(fetchMock).toHaveBeenCalledWith('/api/features', {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
    });
  });

  it('fails closed when the endpoint is not ok', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 503 })));
    await expect(fetchFeatureFlags()).resolves.toEqual({ payments_enabled: false });
  });
});
