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
      '/api': {
        target: httpTarget('GATEWAY_HTTP_PORT', 8080),
        changeOrigin: true,
        rewrite: (path) => path.replace(/^\/api/, ''),
      },
      // 单一 HTTP 入口：原 8 个 *-api 已合并进 apigateway（默认 8080）。
      // /ws 仍走独立的 msggateway（WebSocket 长连接）。
      '/admin/dashboard': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/admin/config/configmaps': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/admin/config/secrets': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/admin/conversations': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/admin/users': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/admin/test-accounts': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      // Google 登录：start/callback/exchange 由 oauth 服务处理（本地 8089）；
      // complete 是 SPA 页面，HTML 导航交给 Vite 的 history fallback。
      '/auth/google/start': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/google/callback': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/google/exchange': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/google/complete': {
        target: httpTarget('OAUTH_HTTP_PORT', 8089),
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      // GitHub 登录：start/callback/exchange 同样由 oauth 服务处理；complete 是
      // SPA 页面，HTML 导航交给 Vite 的 history fallback。
      '/auth/github/start': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/github/callback': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/github/exchange': { target: httpTarget('OAUTH_HTTP_PORT', 8089), changeOrigin: true },
      '/auth/github/complete': {
        target: httpTarget('OAUTH_HTTP_PORT', 8089),
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      '/auth': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      // Agent Mail paired-Agent lookup and Agent-mode message surface. In
      // production the app uses VITE_API_BASE_URL=/api, but local dev runs
      // with an empty base and calls these prefixes directly.
      '/mail': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/agent': {
        target: httpTarget('GATEWAY_HTTP_PORT', 8080),
        changeOrigin: true,
        // Keep the SPA /agent auth page reachable on browser navigation.
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      '/messages': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/conversations': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/me': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/users': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/accounts': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/media': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/friends': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/groups': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
      '/organizations': { target: httpTarget('GATEWAY_HTTP_PORT', 8080), changeOrigin: true },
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
