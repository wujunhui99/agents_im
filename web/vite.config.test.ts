import { describe, expect, it } from 'vitest';
import viteConfig from './vite.config';

describe('Vite local backend proxy', () => {
  it('proxies every backend contract prefix to the single gateway', () => {
    const proxy = viteConfig.server?.proxy ?? {};

    // /api is the catch-all used by production builds (VITE_API_BASE_URL=/api):
    // it strips the prefix and forwards the remaining backend path to the gateway.
    const apiProxy = proxy['/api'] as unknown as {
      target?: string;
      changeOrigin?: boolean;
      rewrite?: (path: string) => string;
    };
    expect(apiProxy).toMatchObject({
      target: 'http://127.0.0.1:8080',
      changeOrigin: true,
    });
    expect(typeof apiProxy.rewrite).toBe('function');
    expect(apiProxy.rewrite?.('/api/feedback')).toBe('/feedback');
    expect(apiProxy.rewrite?.('/api/admin/feedback')).toBe('/admin/feedback');
    expect(apiProxy.rewrite?.('/api/mail/agents')).toBe('/mail/agents');

    // 单一 HTTP 入口：所有域前缀都指向 apigateway（默认 8080）。
    for (const prefix of [
      '/admin/dashboard',
      '/admin/config/configmaps',
      '/admin/config/secrets',
      '/admin/conversations',
      '/admin/users',
      '/admin/test-accounts',
      '/auth',
      '/mail',
      '/agent',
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
      expect(proxy[prefix]).toMatchObject({ target: 'http://127.0.0.1:8080' });
    }
    // Browser navigation to the SPA /agent auth route must not be proxied.
    const agentProxy = proxy['/agent'] as unknown as {
      bypass?: (req: { headers: { accept?: string } }) => string | undefined;
    };
    const agentBypass = agentProxy.bypass;
    expect(typeof agentBypass).toBe('function');
    expect(agentBypass?.({ headers: { accept: 'text/html' } })).toBe('/index.html');
    expect(agentBypass?.({ headers: { accept: 'application/json' } })).toBeUndefined();
    expect(proxy['/ws']).toMatchObject({ target: 'ws://127.0.0.1:8084', ws: true });
  });

  it('routes /messages before the shorter /me prefix', () => {
    const proxyPrefixes = Object.keys(viteConfig.server?.proxy ?? {});

    expect(proxyPrefixes.indexOf('/messages')).toBeGreaterThanOrEqual(0);
    expect(proxyPrefixes.indexOf('/me')).toBeGreaterThanOrEqual(0);
    expect(proxyPrefixes.indexOf('/messages')).toBeLessThan(proxyPrefixes.indexOf('/me'));
    expect(proxyPrefixes).not.toContain('/admin');
  });
});
