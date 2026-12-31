import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

const proxyHost = process.env.AGENTS_IM_DEV_PROXY_HOST ?? '127.0.0.1';
const httpTarget = (portEnvName: string, fallbackPort: number) =>
  `http://${proxyHost}:${process.env[portEnvName] ?? String(fallbackPort)}`;
const wsTarget = (portEnvName: string, fallbackPort: number) => `ws://${proxyHost}:${process.env[portEnvName] ?? String(fallbackPort)}`;

const assetBase = process.env.WEB_ASSET_BASE?.trim() || '/';

export default defineConfig({
  base: assetBase,
  plugins: [react()],
  server: {
    proxy: {
      // Single HTTP entry: /c/<domain>/... (human/frontend API) and
      // /agent/<domain>/... (Agent REST) both go to api-gateway (default 8080).
      // /ws stays on the standalone msggateway (WebSocket long connection).
      // Admin console moved to console-web (issue #749); no admin proxies here.
      // Google 登录：start/exchange 由 oauth 服务处理（本地 8089）；
      // complete 是 SPA 页面，HTML 导航交给 Vite 的 history fallback。
      '/c/auth/google/start': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/c/auth/google/exchange': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/c/auth/google/complete': {
        target: httpTarget('OAUTH_HTTP_PORT', 8089),
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      // GitHub 登录：start/exchange 同样由 oauth 服务处理；complete 是
      // SPA 页面，HTML 导航交给 Vite 的 history fallback。
      '/c/auth/github/start': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/c/auth/github/exchange': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/c/auth/github/complete': {
        target: httpTarget('OAUTH_HTTP_PORT', 8089),
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      // Human/frontend APIs moved under /c/<domain>/...
      '/c': {
        target: httpTarget('GATEWAY_HTTP_PORT', 8080),
        changeOrigin: true,
        // The social-login completion pages are SPA routes under /c/auth.
        bypass: (req) => {
          if (
            req.url?.startsWith('/c/auth/google/complete') ||
            req.url?.startsWith('/c/auth/github/complete')
          ) {
            return '/index.html';
          }
          return undefined;
        },
      },
      // Agent auth + agent message REST surface; keep /agent SPA page reachable
      // on browser navigation.
      '/agent': {
        target: httpTarget('GATEWAY_HTTP_PORT', 8080),
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      '/ws': { target: wsTarget('GATEWAY_WS_PORT', 8084), ws: true, changeOrigin: true },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: './vitest.setup.ts',
    // The 200-contact userEvent flow in ContactsPage.test.tsx occasionally
    // exceeds the 5s default when the whole suite runs in parallel; a bounded
    // higher ceiling keeps CI deterministic without hiding truly hung tests.
    testTimeout: 30000,
  },
});
