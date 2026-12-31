import { describe, expect, it } from 'vitest';
import viteConfig from './vite.config';

type ProxyEntry = {
  target?: string;
  changeOrigin?: boolean;
  bypass?: (req: { headers: { accept?: string }; url?: string }) => string | undefined;
};

describe('Vite local backend proxy', () => {
  it('proxies the /c and /agent API prefixes to the single gateway', () => {
    const proxy = viteConfig.server?.proxy ?? {};

    expect(proxy['/c']).toMatchObject({
      target: 'http://127.0.0.1:8080',
      changeOrigin: true,
    });
    expect(proxy['/agent']).toMatchObject({
      target: 'http://127.0.0.1:8080',
      changeOrigin: true,
    });
    // Retired root API prefixes and the old /api strip prefix are gone.
    for (const prefix of [
      '/api',
      '/auth',
      '/me',
      '/users',
      '/accounts',
      '/media',
      '/friends',
      '/messages',
      '/conversations',
      '/groups',
      '/organizations',
    ]) {
      expect(proxy[prefix]).toBeUndefined();
    }

    // Browser navigation to the SPA /agent auth route must not be proxied.
    const agentBypass = (proxy['/agent'] as unknown as ProxyEntry).bypass;
    expect(typeof agentBypass).toBe('function');
    expect(agentBypass?.({ headers: { accept: 'text/html' } })).toBe('/index.html');
    expect(agentBypass?.({ headers: { accept: 'application/json' } })).toBeUndefined();

    const cBypass = (proxy['/c'] as unknown as ProxyEntry).bypass;
    expect(cBypass?.({ headers: { accept: 'text/html' }, url: '/c/auth/google/complete?code=x' })).toBe('/index.html');
    expect(cBypass?.({ headers: { accept: 'application/json' }, url: '/c/auth/google/complete' })).toBe('/index.html');
    expect(cBypass?.({ headers: { accept: 'application/json' }, url: '/c/messages' })).toBeUndefined();
    expect(proxy['/ws']).toMatchObject({ target: 'ws://127.0.0.1:8084', ws: true });
  });

  it('routes OAuth start/exchange to the oauth service and keeps complete as SPA routes', () => {
    const proxy = viteConfig.server?.proxy ?? {};
    const prefixes = Object.keys(proxy);

    for (const provider of ['google', 'github']) {
      const start = proxy[`/c/auth/${provider}/start`] as unknown as ProxyEntry;
      const exchange = proxy[`/c/auth/${provider}/exchange`] as unknown as ProxyEntry;
      const complete = proxy[`/c/auth/${provider}/complete`] as unknown as ProxyEntry;
      expect(start).toMatchObject({ target: 'http://127.0.0.1:8089', changeOrigin: true });
      expect(exchange).toMatchObject({ target: 'http://127.0.0.1:8089', changeOrigin: true });
      expect(complete.bypass?.({ headers: { accept: 'text/html' } })).toBe('/index.html');
      expect(prefixes.indexOf(`/c/auth/${provider}/start`)).toBeLessThan(prefixes.indexOf('/c'));
      expect(prefixes.indexOf(`/c/auth/${provider}/exchange`)).toBeLessThan(prefixes.indexOf('/c'));
      expect(prefixes.indexOf(`/c/auth/${provider}/complete`)).toBeLessThan(prefixes.indexOf('/c'));
    }
    expect(prefixes).not.toContain('/admin');
  });
});
