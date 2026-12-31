import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// Optional local proxy. The browser calls the same-origin `/api` prefix;
// point it at a local gateway with MAIL_DEV_PROXY_TARGET (default below).
const proxyTarget = process.env.MAIL_DEV_PROXY_TARGET ?? 'http://127.0.0.1:8080';
const oauthTarget = process.env.MAIL_DEV_OAUTH_TARGET ?? 'http://127.0.0.1:8089';

export default defineConfig({
  base: '/',
  plugins: [react()],
  server: {
    port: 5174,
    proxy: {
      '/api': {
        target: proxyTarget,
        changeOrigin: true,
      },
      // OAuth start/exchange live on the oauth service (same paths as in prod).
      '/auth/google/start': { target: oauthTarget, changeOrigin: true },
      '/auth/google/exchange': { target: oauthTarget, changeOrigin: true },
      '/auth/github/start': { target: oauthTarget, changeOrigin: true },
      '/auth/github/exchange': { target: oauthTarget, changeOrigin: true },
    },
  },
  preview: {
    port: 4174,
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: './vitest.setup.ts',
    restoreMocks: true,
    testTimeout: 20000,
  },
});
