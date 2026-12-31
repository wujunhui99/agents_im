# Lighthouse Audit and Fixes — mail.agtim.io (Issue #806)

Date: 2027-01-01 (CST). Scope: `mail-web/**`; `https://agtim.io` was audited report-only (no `web/**` edits).

## 1. Method and tooling

- Lighthouse **12.8.2** via `npx --yes lighthouse@12.8.2`.
- Chrome: **Google Chrome for Testing 161.0.8219.4** (Playwright `chromium-1260`), macOS arm64:
  `~/Library/Caches/ms-playwright/chromium-1260/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`
- Default Lighthouse 12 categories were used (performance, accessibility, best-practices, SEO) with the default mobile emulation; desktop runs used `--preset=desktop`. Scores are `categories.*.score` from the JSON reports. Failing audits below are audits with `score < 1`, excluding `informative`, `notApplicable` and `manual`.
- Live production pages were audited first (2026-12-31 17:54–18:03 UTC). Local production builds were then audited before and after the code changes with the same Lighthouse version and Chrome.
- Exact command pattern (one JSON report per page/preset):

```bash
export CHROME_PATH="$HOME/Library/Caches/ms-playwright/chromium-1260/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
npx --yes lighthouse@12.8.2 https://mail.agtim.io/ \
  --output=json --output-path=/tmp/lh-806/before/mail-home.mobile.json \
  --chrome-flags="--headless=new --no-sandbox" --quiet --max-wait-for-load=60000
# Desktop and other pages: same command with --preset=desktop and the page URL.
```

Pages audited on mail.agtim.io: `/`, `/agent-mail.html`, `/faq.html`, `/mcp-email.html`, `/pricing.html`, `/terms.html`, `/privacy.html` (mobile + desktop). Pages audited report-only on agtim.io: `/`, `/pricing.html`, `/privacy.html`, `/terms.html` (mobile; 4 runs).

### Local production build server

`npm --prefix mail-web run build` produced `mail-web/dist`. The untouched base commit (`868e81caca068b58079c6d1f88487de9947290f8`) was built first (`dist-before`), and the fixed branch was built last (`dist-after`). Each dist was served by the small Node static server in the Appendix on `http://127.0.0.1:4174` (before) and `http://127.0.0.1:4175` (after). The server honors SPA fallback, gzip for text, `no-cache` for HTML/static files and `public, max-age=31536000, immutable` for `/assets/`.

```bash
npm --prefix mail-web ci
npm --prefix mail-web run build
node serve.cjs <dist-dir> 4174
# Lighthouse: http://127.0.0.1:4174/<page> (mobile) and --preset=desktop
```

Local scores are **not live proof**: they use loopback networking and a gzip/cache configuration that production does not currently send (see §2 and §4).

## 2. Live production baseline (before this change)

| Page | Mobile Perf / A11y / BP / SEO | Desktop Perf / A11y / BP / SEO |
| --- | --- | --- |
| `/` | 59 / 100 / 96 / 100 | 69 / 100 / 100 / 100 |
| `/agent-mail.html` | 93 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |
| `/faq.html` | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |
| `/mcp-email.html` | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |
| `/pricing.html` | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |
| `/terms.html` | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |
| `/privacy.html` | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 |

### Concrete failing audits on mail.agtim.io

| Finding | Evidence |
| --- | --- |
| Legible font sizes (best-practices) | `/` mobile: `font-size` audit score 0, only **41.64% legible text**. Offending styles: `.auth__pricing-list li` 11px, `.auth__legal` 11.5px, `.site-legal__en` 9.5px, `.auth__brand-body > .eyebrow` 9.5px, `.site-legal__contact a` 11px, `.site-legal` 11.5px, `.brand__domain` 10px, `.eyebrow` 11px (more sub-12px styles existed in other stylesheets). |
| Accessible-name mismatch (accessibility) | All 6 static pages, mobile + desktop: `label-content-name-mismatch` score 0 on `header.legal-topbar > a.brand`. The links had `aria-label="Agent Mail home"` / `"Agent Mail 首页"` while visible text is `AM` (aria-hidden) + `Agent Mail` + `mail.agtim.io`; the accessible name omitted the visible domain text. |
| Hero image oversized / eager | `/` desktop: `uses-responsive-images` and `image-delivery-insight` score 0, `agent-mail-hero.webp` is **36,732 B** at 1024x1024 but displayed **122x122** (estimated 35 KiB waste). Mobile: `offscreen-images` score 0.5; the image is inside `.auth__postcard`, which is `display: none` on mobile, yet it was still downloaded (36,732 B). |
| Unused JavaScript | `/` both presets: `unused-javascript` score 0, **199,093 B** of 328,002 B (60.7%) unused. The login screen statically imported the dashboard shell and every authenticated page. |
| Unused CSS | `/` both presets: `unused-css-rules` score 0, **55,152 B** of 68,422 B (80.6%) unused; all app styles are one eager stylesheet. |
| Render-blocking CSS | `/`: `render-blocking-resources` score 0, `index-*.css` 68,571 B, estimated 150 ms mobile / 40 ms desktop savings. Static pages: `/legal.css` blocking, estimated 150 ms. |
| Text compression disabled | `/`: `uses-text-compression` score 0, estimated **291 KiB** savings (JS 237,277 B + CSS 55,437 B + HTML 5,747 B). Static pages: estimated ~28 KiB (HTML + `legal.css`). Confirmed with curl: responses have no `content-encoding` even with `Accept-Encoding: gzip, br`; live JS is 337,715 B and CSS 68,422 B uncompressed. |
| Render-delayed LCP | `/` mobile LCP 2.95 s, element is the React-rendered text `p.auth__lead`; TTFB ~700 ms, **render delay 2,250 ms (76% of LCP)**. TBT 2,148.5 ms, Speed Index 4.6 s. |
| CSS/HTML not minified | Static pages: `unminified-css` score 0.5, `legal.css` 14,765 B with ~3,157 B (21%) estimated savings (Vite copies `public/` verbatim). |
| Back/forward cache blocked | All pages: `bf-cache` score 0 because the main document is sent with `Cache-Control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0` and JS requests receive `no-store`. `/assets/*` is correctly `public, max-age=31536000, immutable`. |
| Server latency | `document-latency-insight` 0.5 on static pages; production nginx/1.29.8 TTFB varies; HTML/static pages are `no-store`. |

`/agent-mail.html` mobile scored 93 only because of observed FCP/TBT/Speed Index on that run (local build of the same page scored 100); no unique code failure was found on it beyond the shared findings above.

## 3. Changes implemented in `mail-web`

| File(s) | Change |
| --- | --- |
| `mail-web/public/agent-mail.html`, `faq.html`, `mcp-email.html`, `pricing.html`, `privacy.html`, `terms.html` | Removed the mismatched `aria-label` from the brand link so its accessible name matches its visible text. Added `<link rel="icon" type="image/svg+xml" href="/brand/mail-emblem.svg" />` to avoid the browser fallback request to `/favicon.ico` (locally this produced a 404 console error; production currently returns SPA HTML for `/favicon.ico`). |
| `mail-web/public/agent-mail-hero-256.webp`, `mail-web/public/agent-mail-hero-512.webp` | New responsive WebP variants generated from the existing 1024x1024 hero (3,650 B and 10,082 B vs 36,732 B original). |
| `mail-web/src/pages/AuthPage.tsx` | Hero `<img>` now uses `srcSet` (256w / 512w / 1024w) and `sizes="(max-width: 640px) 0px, 122px"`, plus `loading="lazy"` and `fetchPriority="low"` (decorative, `alt=""`, inside `aria-hidden` figure). |
| `mail-web/src/App.tsx` | Authenticated routes are now `React.lazy` chunks (`AppShell` and `OverviewPage`, `MailboxesPage`, `OrganizationPage`, `IntegrationsPage`, `BillingPage`, `BillingSuccessPage`), wrapped in a `Suspense` fallback with `role="status"`. `AuthPage` and `OAuthCompletePage` stay eager. |
| `mail-web/src/styles/base.css` | Added `.route-loading` fallback styling. |
| `mail-web/src/styles/auth.css`, `base.css`, `inbox.css`, `pages.css`, `responsive.css`, `shell.css`, `mail-web/public/legal.css` | Replaced every sub-12px `font-size` declaration with `12px` (9px–11.5px range), giving a consistent legible-text floor across the login screen, console and public static pages. No other style rules changed. |

No HTML metadata/canonical changes, no backend/API changes, no `web/**` or deploy changes. Initial JS bundle after code splitting: **253.64 kB (gzip 81.10 kB)** vs **337.71 kB (gzip 101.76 kB)** before; CSS: 68.44 kB vs 68.42 kB (font-size floor only).

## 4. Local production-build re-audit (before vs after fixes)

Both columns use the same Lighthouse 12.8.2 + Chrome and the same local static server configuration (gzip + cache headers + SPA fallback). Order per cell: Perf / A11y / BP / SEO.

| Page | Mobile before | Mobile after | Desktop before | Desktop after |
| --- | --- | --- | --- | --- |
| `/` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 96 / 100 / 100 / 100 | **100 / 100 / 100 / 100** |
| `/agent-mail.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |
| `/faq.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |
| `/mcp-email.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |
| `/pricing.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 99 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |
| `/terms.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |
| `/privacy.html` | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** | 100 / 100 / 96 / 100 | **100 / 100 / 100 / 100** |

Verified fixes in the after reports: `font-size` is 100% legible text; `label-content-name-mismatch` passes on all static pages; `errors-in-console` passes after the favicon link; `uses-responsive-images`, `image-delivery-insight` and `offscreen-images` pass; home mobile `unused-javascript` estimate fell from 194 KiB to ~43 KiB (still reported as an insight, not a category loss because Lighthouse weight for that audit is 0 in this version).

### Residual local audit findings (all category scores already 100)

- Informational/metric-savings insights that remain below 1: `render-blocking-insight` / `render-blocking-resources` for `legal.css` on static pages (est. 150 ms on mobile pricing), `network-dependency-tree-insight` (single CSS chain), `unused-css-rules` on home mobile (est. 10 KiB of 13 KiB compressed; single shared stylesheet), `unused-javascript` on home (est. 40–43 KiB of ~79 KiB compressed initial JS, mostly React/lucide code needed before login).
- `bf-cache`: local runs show the non-actionable Chromium `CacheLimitPrunedOnCriticalMemoryPressure` reason in headless Lighthouse; it is not a site failure. Production still needs the `Cache-Control: no-store` change below.
- Home mobile `first-contentful-paint` score 0.98 and pricing/terms mobile `max-potential-fid` 0.98 are sub-1 metrics inside 100-point categories.
- Authenticated dashboard routes (`/mailboxes`, `/organizations`, `/integrations`, `/billing`, `/billing/success`, `/`) are behind login and were not Lighthouse-audited against production; their lazy chunks are covered by the existing Vitest suite (110 tests).

### Residual production-only items (require nginx / deploy config, out of this branch scope)

1. **Enable text compression** (gzip or Brotli) for `text/html`, CSS, JS, JSON, SVG, TXT and XML on `mail.agtim.io` (and `agtim.io`). Currently no `content-encoding` is returned; live `/` wastes ~291 KiB. This is the largest live performance win and should be fixed in the ingress/nginx config by the deploy owner.
2. **Stop sending `Cache-Control: no-store` for public static pages** (`/`, `/faq.html`, `/agent-mail.html`, `/legal.css`, etc.). Use `no-cache` or a short public cache so bfcache can restore pages and reloads are cheaper. Keep `no-store` only for authenticated/API responses if required. `/assets/*` already has immutable caching.
3. **Minify `legal.css`** at build/serve time if the deploy pipeline supports it (currently Vite copies `public/legal.css` verbatim; ~3 KiB uncompressed savings before compression).
4. **Live re-audit after deploy**: run the same `npx lighthouse@12.8.2` commands against `https://mail.agtim.io/...` (mobile + desktop) and compare against the §2 baseline; local §4 scores are not live proof.
5. Optional: reduce the remaining shared CSS/JS on the login page (route-scoped CSS or smaller initial vendor chunk) if further mobile performance gains are needed; currently only insight-level opportunity.

## 5. agtim.io audit (report-only; no `web/**` edits made)

Mobile preset, Lighthouse 12.8.2, 2026-12-31:

| Page | Perf | A11y | BP | SEO | Key failing audits |
| --- | --- | --- | --- | --- | --- |
| `https://agtim.io/` | 67 | 100 | 100 | 92 | `robots-txt` invalid (19 parse errors), `uses-text-compression` 0 (est. 524 KiB), `unused-javascript` 0 (376,970 B / 62.9% of 599,084 B), `unused-css-rules` 0 (99,845 B / 87.8% of 113,756 B), `render-blocking-resources` 0 (113,874 B CSS, est. 350 ms), LCP 4,450 ms (element `img.auth-hero-art` = `/favicon.svg`, TTFB 697 ms, load delay 1,379 ms, render delay 2,157 ms; LCP not discoverable in initial HTML, no `fetchpriority=high`), `valid-source-maps` 0 (large first-party JS missing source map), `bf-cache` 0, `mainthread-work-breakdown` 4.5 s, `prioritize-lcp-image` 0.5 |
| `https://agtim.io/pricing.html` | 100 | 100 | 100 | 82 | `robots-txt` invalid; `meta-description` missing; `bf-cache` blocked by `no-store`; `uses-text-compression` 0.5 (HTML 4,657 B, est. 3 KiB); `document-latency-insight` 0.5 (server ~99 ms, no compression) |
| `https://agtim.io/privacy.html` | 100 | 100 | 100 | 82 | Same as pricing: `robots-txt` invalid, missing meta description, `bf-cache`, `uses-text-compression` 0.5, `document-latency-insight` 0.5 |
| `https://agtim.io/terms.html` | 100 | 100 | 100 | 82 | Same as pricing (plus `max-potential-fid` 0.97 inside the 100-point perf category) |

Verified live with `curl` on 2026-12-31 18:04 UTC: `https://agtim.io/robots.txt` returns `200 text/html` 805 B (the SPA `index.html`), and `https://agtim.io/sitemap.xml` likewise returns `text/html`; `https://agtim.io/llms.txt` is real `text/plain` (2,405 B) and `/favicon.ico` is real `image/x-icon` (5,430 B). `https://agtim.io/` HTML has title/description/favicon/JSON assets but no `robots.txt`/`sitemap.xml` files; `pricing.html`, `privacy.html`, `terms.html` are static HTML with no meta description.

### Recommendations for the web / deploy owner (priority order)

1. **Serve a real `/robots.txt` and `/sitemap.xml` before the SPA fallback** (nginx `try_files $uri $uri/ /index.html;` with actual files present). This fixes the SEO score on every agtim.io page and is the highest-impact, lowest-risk change. Keep `/llms.txt` and `/favicon.ico` served as static files (already working).
2. **Enable gzip/Brotli on agtim.io** for HTML/JS/CSS (largest payload win: ~524 KiB on `/`).
3. **Add `<meta name="description">` to `/pricing.html`, `/privacy.html`, `/terms.html`** (and ideally canonical/robots/OG metadata consistent with mail.agtim.io) to move SEO from 82 to 100.
4. **Code-split the agtim.io app routes and move route CSS per chunk** to reduce the ~377 KiB unused JS / ~100 KiB unused CSS on the landing screen; add `fetchpriority="high"`/preload or render the `/favicon.svg` hero image in static HTML so the LCP image is discoverable early (currently it is requested only after React mounts, delaying LCP by ~1.4 s load delay + ~2.2 s render delay).
5. **Change `Cache-Control: no-store` on public HTML** (bfcache failure) and consider `postcss`/build minification; generate source maps for large first-party JS if the `valid-source-maps` audit matters to the owner.
6. Re-run Lighthouse after deploying the web fixes; this branch does not modify `web/**`, so all agtim.io items remain open for a separate issue/PR.

## 6. Verification commands and results

Run from the worktree root (`~/code/side-business/agents-im/.agents/worktrees/issue-806-lighthouse-mail-web`):

```bash
npm --prefix mail-web run lint     # exit 0
npm --prefix mail-web run test:run # exit 0 — 18 test files, 110 tests passed
npm --prefix mail-web run build    # exit 0 — index JS 253.64 kB (gzip 81.10 kB), CSS 68.44 kB (gzip 12.98 kB)
git diff --check                   # exit 0
```

Lighthouse runs: 18 live production reports (14 mail + 4 agtim.io), 14 local before reports and 14 local after reports, all commands exited 0. JSON reports are local artifacts under `/tmp/lh-806/{before,local-before,local-after}` and are not committed.

## Appendix: local static server used for the Lighthouse re-runs

The following Node 26 script (`serve.cjs`) served each `dist` directory; start it with `node serve.cjs <dist-dir> <port>`.

```js
// Local production-build server for mail.agtim.io Lighthouse verification.
// Usage: node serve.cjs <root-dir> <port>
const http = require('http');
const fs = require('fs');
const path = require('path');
const zlib = require('zlib');

const root = path.resolve(process.argv[2]);
const port = Number(process.argv[3] || 4174);
const types = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.md': 'text/markdown; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.webp': 'image/webp',
  '.jpg': 'image/jpeg',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
};
const gzipCache = new Map();
function loadGzip(file, body) {
  if (gzipCache.has(file)) return gzipCache.get(file);
  const gz = zlib.gzipSync(body, { level: 6 });
  gzipCache.set(file, gz);
  return gz;
}
const server = http.createServer((req, res) => {
  try {
    const url = new URL(req.url, 'http://localhost');
    let rel = decodeURIComponent(url.pathname);
    if (rel.endsWith('/')) rel += 'index.html';
    let file = path.join(root, rel);
    if (!file.startsWith(root + path.sep) && file !== root) {
      res.writeHead(403); res.end('forbidden'); return;
    }
    if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) {
      // SPA fallback only for extensionless app routes; static files 404.
      if (path.extname(rel)) { res.writeHead(404); res.end('not found'); return; }
      file = path.join(root, 'index.html');
    }
    const body = fs.readFileSync(file);
    const ext = path.extname(file).toLowerCase();
    const type = types[ext] || 'application/octet-stream';
    const compressible = /\.(html|css|js|json|txt|xml|md|svg)$/.test(ext);
    const acceptGzip = /\bgzip\b/.test(req.headers['accept-encoding'] || '');
    const headers = {
      'Content-Type': type,
      'Cache-Control': rel.startsWith('/assets/') ? 'public, max-age=31536000, immutable' : 'no-cache',
      'X-Content-Type-Options': 'nosniff',
    };
    if (compressible) headers['Vary'] = 'Accept-Encoding';
    if (compressible && acceptGzip) {
      headers['Content-Encoding'] = 'gzip';
      res.writeHead(200, headers);
      res.end(loadGzip(file, body));
    } else {
      res.writeHead(200, headers);
      res.end(body);
    }
  } catch (err) {
    res.writeHead(500); res.end(String(err));
  }
});
server.listen(port, '127.0.0.1', () => console.log('serving ' + root + ' on http://127.0.0.1:' + port));
```
