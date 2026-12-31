import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// Optional local proxy. The browser calls same-origin /c/... (human APIs) and
// /agent/... (agent APIs); point /c at a local gateway with MAIL_DEV_PROXY_TARGET.
const proxyTarget = process.env.MAIL_DEV_PROXY_TARGET ?? 'http://127.0.0.1:8080';
const oauthTarget = process.env.MAIL_DEV_OAUTH_TARGET ?? 'http://127.0.0.1:8089';

export default defineConfig({
  base: '/',
  plugins: [react()],
  server: {
    port: 5174,
    proxy: {
      // OAuth start/exchange live on the oauth service (same paths as in prod).
      '/c/auth/google/start': { target: oauthTarget, changeOrigin: true },
      '/c/auth/google/exchange': { target: oauthTarget, changeOrigin: true },
      '/c/auth/github/start': { target: oauthTarget, changeOrigin: true },
      '/c/auth/github/exchange': { target: oauthTarget, changeOrigin: true },
      // Completion pages are SPA routes, not API calls.
      '/c/auth/google/complete': {
        target: proxyTarget,
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      '/c/auth/github/complete': {
        target: proxyTarget,
        changeOrigin: true,
        bypass: (req) => (req.headers.accept?.includes('text/html') ? '/index.html' : undefined),
      },
      '/c': {
        target: proxyTarget,
        changeOrigin: true,
      },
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
