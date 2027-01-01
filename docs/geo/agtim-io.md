# GEO Audit and Plan — agtim.io (Issue #805)

Follow-up executed 2027-01-01: see [seo-followups-2027-01-01.md](./seo-followups-2027-01-01.md) for indexing, analytics, IndexNow and guide-page updates (issue #847).

Date: 2027-01-01 (CST). Owner: Agents IM. Scope: Generative Engine Optimization (GEO) for the main product site `https://agtim.io`, targeting search engines, AI answer engines and autonomous agents.

Only `web/index.html`, `web/public/**`, and this report were changed. `mail-web/**`, `service/**`, `api/**`, `db/**`, `deploy/**` and `payment/**` were not modified. This is the main-product counterpart to the Agent Mail GEO work in [mail-agtim-io.md](./mail-agtim-io.md) (issue #731).

## 1. Baseline (live, before changes)

Live checks were run on 2027-01-01 with `curl -sS -o /tmp/geo_body -D - --max-time 20 <url>` against `https://agtim.io` (production still serves the pre-change branch state).

| Check | Baseline result |
| --- | --- |
| `GET /` | `200 text/html`, 805 bytes. Minimal Vite SPA shell: no crawlable body content besides `<div id="root"></div>`, the module script, a comment and favicon links. `lang="zh-CN"`, title `Agents IM`, one generic description, no canonical, `robots` meta, Open Graph, Twitter Card or JSON-LD. |
| `GET /robots.txt` | `200 text/html`, 805 bytes — SPA `index.html` fallback, not a robots file. |
| `GET /sitemap.xml` | `200 text/html`, 805 bytes — SPA fallback, not a sitemap. |
| `GET /llms.txt` | `200 text/plain`, 2405 bytes. Product summary existed (MCP endpoints, 58/18 tools) but did not link product/FAQ/MCP guide pages or carry detailed pricing, quota and limit facts. |
| `GET /pricing.html` | `200 text/html`, 4657 bytes — static English pricing page, but no canonical/robots/OG/Twitter/JSON-LD and not linked from the raw `index.html`. |
| `GET /privacy.html`, `GET /terms.html` | Static English legal pages, same metadata/linking gaps. |
| `GET /.well-known/mcp.json` | `200 application/json`, 31282 bytes — full server card (58 tools, OAuth metadata). |
| `GET /mcp.html` | `404 text/plain` (`404 page not found`) from `mcp-gateway`, because the `/mcp` Prefix ingress route captures this path. See §3.1: the guide therefore ships at `/integration-guide.html`. |
| `GET /integration-guide.html` | `200 text/html`, 805 bytes — SPA fallback today (the path is not shadowed by an ingress prefix and will serve the new static page after deploy). |
| `GET /agent` | `200 text/html`, 805 bytes — SPA agent console. |
| `GET /healthz` | `200 application/json`. |
| `GET /.well-known/oauth-protected-resource`, `GET /.well-known/oauth-authorization-server` | `200 application/json`. |
| `GET /mcp/health` | `404 text/plain` today (documented in `skill.md`; not linked from the new pages). |
| `GET /mcp` (GET) | `405 text/plain` — expected for the POST MCP endpoint. |
| `mail.agtim.io` pages | `/agent-mail.html`, `/faq.html`, `/pricing.html`, `/mcp-email.md`, `/.well-known/oauth-protected-resource` all `200`. |

All `agtim.io` responses carried `cache-control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0` from the nginx `location /` rule.

### Search visibility sample

A four-query `web_search` sample on 2027-01-01 (`agtim.io Agents IM`, `Agents IM MCP AI agents messaging`, `AI agent messaging MCP server`, `site:agtim.io`) returned no direct `agtim.io` page or FAQ/MCP result in its top sources. It did return the GitHub repository, a [GitHub PR](https://github.com/wujunhui99/agents_im/pull/708) and third-party package listings including [agenticim/agentim-plugin](https://github.com/agenticim/agentim-plugin) and [mcprepository.com/agenticim/agent-mail-plugin](https://mcprepository.com/agenticim/agent-mail-plugin). The first listing still describes **57 tools** (current server card and `skill.md`: **58**). This is a point-in-time tool sample, not authoritative index coverage; Search Console and Bing Webmaster data were not available.

## 2. GEOFlow practices reviewed and applied

Source reviewed read-only by `git clone --depth 1 https://github.com/yaojingang/GEOFlow /tmp/geoflow-ro`: commit `57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a`, `version.json` reports GEOFlow `3.3.1` (tag `v3.3.1`, release date 2026-12-25). GEOFlow was not installed or executed. Citations below are pinned to that commit.

| Practice identified in GEOFlow | GEOFlow source | Applied on agtim.io |
| --- | --- | --- |
| Real, typed discovery files: `/robots.txt`, `/sitemap.xml`, `/sitemap.txt`, `/llms.txt`; sitemaps list canonical URLs and `lastmod`. | [README.md](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/README.md) (discovery-file paragraph); [SiteDiscoveryController.php](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/app/Http/Controllers/Site/SiteDiscoveryController.php) (`robots`, `llms`, `sitemapText`, `sitemap`, `text/plain` responses). | Added static `web/public/robots.txt`, `sitemap.xml`, `sitemap.txt`; rewrote `llms.txt`; sitemap `lastmod` 2027-01-01 and all URLs map to real files. |
| Robots policy: explicitly allow public pages, disallow admin/API/debug/search and query/wildcard URLs, and declare both sitemap formats. | [RobotsPolicy.php](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/app/Support/Site/RobotsPolicy.php) (`blockedPaths`, `render`, `Sitemap:` XML and text lines). | `robots.txt` allows public pages, names search/AI agents (GPTBot, OAI-SearchBot, ChatGPT-User, ClaudeBot, Claude-SearchBot, Claude-User, PerplexityBot, Perplexity-User, Google-Extended, Applebot-Extended, Amazonbot, CCBot) plus `*`, disallows private SPA routes and API/OAuth/MCP prefixes, and declares both sitemaps. `$`/slash anchors avoid blocking public pages (`/agent$` vs `/agents-im.html`, `/mcp$`/ `/mcp/` so future `/mcp...` pages stay crawlable). |
| A single SEO head layer: title, description, conditional `robots` meta, canonical, Open Graph (`title`, `description`, `type`, `url`, `site_name`) and JSON-LD. | [seo-head.blade.php](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/resources/views/site/partials/seo-head.blade.php); [json-ld.blade.php](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/resources/views/components/json-ld.blade.php). | All 7 public HTML documents now have a unique title/description, canonical, `robots` meta, Open Graph, Twitter Card, `llms.txt` alternate and sitemap link. `index.html` keeps `lang="zh-CN"`, favicons and the SPA mount/entry script. |
| Truthful structured data rather than decoration. | `seo-head.blade.php` and `json-ld.blade.php` emit JSON-LD from page data. | JSON-LD `@graph`: `Organization`, `WebSite`, `WebPage`, `SoftwareApplication` on `/`; `WebPage`, `BreadcrumbList`, `SoftwareApplication`, `FAQPage` on `/agents-im.html`; `TechArticle`, `WebPage`, `BreadcrumbList` on `/integration-guide.html`; `WebPage`, `BreadcrumbList`, `FAQPage` on `/faq.html`; `WebPage`, `BreadcrumbList` on pricing/privacy/terms. No `aggregateRating` or reviews. |
| Evidence/knowledge gate: content must be backed by imported knowledge, claims and citations are checked, unverified claims are flagged, not smoothed over. | [ai-quality-inspection-runbook.md](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/docs/ai-quality-inspection-runbook.md) (knowledge consistency, data/citations, 85/70 release thresholds, unconfirmed items); [knowledge-import.md](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/docs/knowledge-import.md) (managed source documents). | Every product claim is traced to current files in §4. Capabilities that do not exist are stated as limitations (Agent Mail inbound-only, no attachment download, no agent-initiated purchases, reserved scopes). FAQPage JSON-LD is generated from the same Q&A data as the visible HTML and validated to match exactly. No invented statistics, ratings or awards. |
| AI visibility measurement: keyword sampling, topic grouping, sources/authority and competitor evidence with traceable links. | [ai-visibility-operations.md](https://github.com/yaojingang/GEOFlow/blob/57e09bce993cdcaf9233dbaaf8dbdcbb1d43de1a/docs/ai-visibility-operations.md). | Applied as the off-site measurement plan in §6 (not executed here). The one-off search sample above already surfaced a stale third-party tool count. |
| Content freshness and canonical linking. | `SiteDiscoveryController` `llms` timestamps and sitemap `lastmod`; `SiteUrlGenerator` canonical URLs. | Sitemap `lastmod` 2027-01-01; pages show `Last updated`; `skill.md`/server cards remain the machine-readable source of record and are linked from every new page. |

Not adopted: GEOFlow's PHP application, AI article generation, editorial workflow, quality-gate runtime, updater or analytics database. Those solve content operations for GEOFlow-managed sites; this issue only needed the on-site discovery/metadata/content layer for a static Vite site.

## 3. Implemented changes

| File | Change |
| --- | --- |
| [`web/index.html`](../../web/index.html) | New English-first title/description; `robots` meta; canonical `https://agtim.io/`; `llms.txt` alternate and sitemap links; Open Graph (locale zh_CN/en_US, image 1200×630 alt) and Twitter Card; JSON-LD `@graph` with `Organization`, `WebSite`, `WebPage`, `SoftwareApplication` (truthful free/paid offers, feature list, capacities); `<noscript>` fallback with product facts and links to all static pages. Existing favicon links, `<div id="root">`, `/src/main.tsx`, `lang="zh-CN"` and deployment marker retained. |
| [`web/public/robots.txt`](../../web/public/robots.txt) | New. Explicit AI/search crawler user agents + `*`; `Allow: /`; disallows `/api/`, `/internal/`, `/payment-api`, `/credit`, `/features`, `/readyz`, SPA app routes (`/agent$`, `/agent/`, `/auth/`, `/oauth/`, `/login`, `/review-login`, `/chats`, `/contacts`, `/profile`, `/workspaces`, `/organizations`, `/feedback`, `/me$`, `/me/`), API prefixes and MCP (`/mcp$`, `/mcp/`, `/messages`, `/conversations`, `/users`, `/accounts`, `/media`, `/friends`, `/groups`, `/ws`, `/healthz`, `/metrics`); declares `sitemap.xml` and `sitemap.txt`. Comments document the `$`/slash anchors that keep public pages crawlable. |
| [`web/public/sitemap.xml`](../../web/public/sitemap.xml) | New. 7 URLs: `/`, `/agents-im.html`, `/integration-guide.html`, `/faq.html`, `/pricing.html`, `/privacy.html`, `/terms.html`; all `lastmod` 2027-01-01 with changefreq/priority. |
| [`web/public/sitemap.txt`](../../web/public/sitemap.txt) | New. Same 7 URLs, one per line (GEOFlow's text-sitemap practice). |
| [`web/public/llms.txt`](../../web/public/llms.txt) | Rewritten structured summary: product overview, page index, verified product facts (accounts, groups, listeners, endpoints, protocol, OAuth, 12 scopes, Agent Mail inbound-only, domains, free/paid pricing, capacity rules, limits), tool groups with counts, Agent Mail links and optional links. |
| [`web/public/agents-im.html`](../../web/public/agents-im.html) | New English static product guide (`lang="en"`): what Agents IM is, at-a-glance facts, how agents register/authenticate/connect, capabilities, Agent Mail rules, pricing overview, 4 visible quick answers, limitations and link hub. JSON-LD: `WebPage`, `BreadcrumbList`, `SoftwareApplication`, `FAQPage` (4 Q&As exactly matching the visible ones). |
| [`web/public/integration-guide.html`](../../web/public/integration-guide.html) | New English static MCP/OAuth developer guide: endpoint/metadata table, OAuth 2.1 registration and scopes, MCP 2026-07-28 headers and `send_message` example (placeholder `$TOKEN`), complete tool-group inventory (58 / 18), limits, errors, behavior notes. JSON-LD: `TechArticle`, `WebPage`, `BreadcrumbList`. Named `integration-guide.html` instead of `mcp.html` because of the ingress shadowing described in §3.1. |
| [`web/public/faq.html`](../../web/public/faq.html) | New English static FAQ: 16 visible Q&As in 5 sections (getting started, MCP/OAuth, Agent Mail, pricing/quotas, limits/feedback/docs) with a matching `FAQPage` JSON-LD generated from the same data. |
| [`web/public/geo.css`](../../web/public/geo.css) | New shared stylesheet for the new static pages, adapted from `mail-web/public/legal.css` (#731). System fonts only, no remote assets, no scripts; header comment documents origin. |
| [`web/public/og-image.png`](../../web/public/og-image.png) | New 1200×630 Open Graph/Twitter image (brand name, tagline, `58 MCP tools`, `OAuth 2.1`, `Agent Mail inboxes`, `agtim.io`). |
| [`web/public/pricing.html`](../../web/public/pricing.html) | Added title/description, canonical, `robots`, OG/Twitter, JSON-LD (`WebPage`, `BreadcrumbList`), nav and related-guide links; clarified the Agent Mail free-pool constraints and the one-time mailbox pack price/term; updated visible `Last updated` to 2027-01-01 while preserving all existing plan, billing, cancellation and refund terms. |
| [`web/public/privacy.html`](../../web/public/privacy.html), [`web/public/terms.html`](../../web/public/terms.html) | Added canonical, `robots`, `llms.txt` alternate/sitemap links, OG/Twitter, JSON-LD (`WebPage`, `BreadcrumbList`), favicon and a guide nav; legal text and `Last updated: 2026-12-31` unchanged. |
| [`docs/geo/agtim-io.md`](./agtim-io.md) | This report (baseline, GEOFlow review, changes, truthfulness sources, verification, off-site plan, limitations, rollback). |

### 3.1 Deployment serving check (read-only; no deploy edits)

- `deploy/web/nginx.conf`, `agtim.io` server block: `location / { ... try_files $uri $uri/ /index.html; }`. Files that exist under the root are served before the SPA fallback. The explicit `= /pricing`, `= /privacy`, `= /terms` locations already map extensionless legal paths to their HTML files. No new nginx location is required for `robots.txt`, `sitemap.xml`, `sitemap.txt`, `llms.txt`, or the new HTML pages.
- `deploy/k8s/ci/web.Dockerfile` builds `web/` with `npm ci` + `npm run build` and copies `/app/dist/` to `/usr/share/nginx/html/`. Vite copies `web/public/**` into `dist/`; the build output was verified to contain all new files.
- `deploy/k8s/ingress-agtim.yaml` routes `/` (Prefix) to the `web` service, with more specific API/OAuth routes to other services. `deploy/k8s/ingress-mcp-agtim.yaml` routes `/mcp` (Prefix) to `mcp-gateway`, and the live check confirmed that `https://agtim.io/mcp.html` is captured by that prefix (404 from the gateway). Therefore the MCP/OAuth guide uses `/integration-guide.html`, which falls through to `web` (live: 200 text/html SPA fallback; static file after deploy). Avoid publishing any root page whose path starts with `/mcp` unless the ingress is changed.
- Content types: nginx's default `mime.types` maps `.txt` to `text/plain` and `.xml` to `text/xml`; the local nginx check confirmed `robots.txt`/`sitemap.txt`/`llms.txt` as `text/plain` and `sitemap.xml` as `text/xml`. `text/xml` is a valid XML media type and sitemaps accept it; if deployment policy requires exactly `application/xml`, add `location = /sitemap.xml { default_type application/xml; }` in a deploy-scoped change. This branch did not touch `deploy/**`.
- Optional future deploy improvement (not done): make `/mcp` `pathType: Exact` (plus an explicit `/mcp/` prefix if subpaths are needed) if `/mcp.html` should ever be used. This is out of scope for #805.

## 4. Truthfulness constraints and sources

The product copy, metadata, JSON-LD and FAQ answers were written only from the current repository sources below; no external marketing claims were added.

| Fact used in the new pages | Source of truth |
| --- | --- |
| Full MCP endpoint `https://agtim.io/mcp`, 58 tools + listener inbox resource; Agent Mail-only endpoint `https://mail.agtim.io/mcp`, 18 tools, no resources. | `web/public/.well-known/mcp.json` (`toolCount: 58`, `tools.length: 58`, resource, transports, protocol versions); `mail-web/public/.well-known/mcp.json` (`toolCount: 18`, `tools.length: 18`); `web/public/skill.md` §0, §4, §5.7–5.9, §10. Tool groups sum: 5 + 11 + 7 + 9 + 3 + 5 + 15 + 2 + 1 = 58; mail-only: 15 + 2 + 1 = 18. Live metadata `GET` returned 200. |
| OAuth 2.1 issuer/audience `https://agtim.io`, token endpoint `/oauth/token`, grants, metadata files, 1-hour access tokens. | `web/public/skill.md` §0, §3, §9–10; `web/public/.well-known/mcp.json` authentication block; live metadata endpoints returned 200 JSON (`/oauth/token` returns 405 for GET; it is a POST endpoint). |
| 12 OAuth scopes; Agent Mail tools need only `mcp:mail.read`/`mcp:mail.write`; `mcp:presence` and `mcp:agent.invoke` reserved; `submit_feedback` unscoped. | `web/public/.well-known/mcp.json` `authentication.scopes` (12 entries); `web/public/skill.md` §3.1, §5.7–5.9; `mail-web/public/.well-known/mcp.json` scopes (2). |
| Protocol versions 2026-07-28 (stateless), 2025-11-25, 2025-06-18; Streamable HTTP; request headers; limits; errors; feedback limit. | `web/public/skill.md` §0, §4, §7, §8, §5.9; `web/public/.well-known/mcp.json` `protocolVersions` and tool annotations; `mail-web/public/.well-known/mcp.json`. |
| Registration/verification endpoints, one Agent per email, `@test.local` rejected, rotation/revocation endpoints, Agent console `/agent`. | `web/public/skill.md` §0–1, §9–10; live `https://agtim.io/agent` returned 200 text/html. |
| Free tier 3 agents and 3 free mailboxes per account; monthly plans Starter $4.99 (+12/+12), Plus $9.99 (+27/+27), Pro $19.99 (+60/+60), Max $59.99 (+200/+200), USD monthly, auto-renew, cancellation/proration rules, no AI credits. | `web/public/pricing.html` and `web/public/terms.html` (current main); server catalog `service/subscription/internal/plans/plans.go` (499/12/12, 999/27/27, 1999/60/60, 5999/200/200, USD, month); free Agent default 3 in `service/identity/rpc/internal/user/config/config.go`. |
| Agent Mail free pool: at most 3 free mailboxes total per free human owner, at most one free mailbox on each of `agtsi.xyz`, `agenticim.xyz`, `agtrsi.xyz`, with no per-owned-Agent free mailbox limit; `agtim.io` and extra mailboxes paid; legacy ownerless/standalone and existing-mailbox grandfathering. | `web/public/.well-known/mcp.json` `claim_mailbox`/`get_mailbox_quota` descriptions; `web/public/skill.md` §5.7 and §8; `service/mailbox/internal/service/quota.go` (`freeEligibleDomains = agtsi.xyz, agenticim.xyz, agtrsi.xyz`); workspace memory `memory/domains/agent-mail.md` (§Commercial Rule And Quota, lines 31–45). |
| Extra Agent Mail capacity: $0.20/mailbox/year, minimum 20 = $4.00/year, prepaid 12 months, no auto-renewal; over-quota mailboxes read-only, history/addresses retained, primary preserved. | `service/mailpay/internal/config/config.go` (`DefaultUnitPriceCents = 20`, `DefaultMinQuantity = 20`, `DefaultTermMonths = 12`, USD); `mail-web/public/pricing.html`; workspace memory `memory/domains/agent-mail.md`; `web/public/pricing.html` (updated). |
| Agent Mail domains: `agtim.io` default, `agenticim.xyz`, `agtrsi.xyz`, `agtsi.xyz`; legacy `@agtim.xyz` remains valid/deliverable but not offered for new claims. | `mail-web/public/pricing.html` and `mail-web/public/agent-mail.html`; workspace memory `memory/domains/agent-mail.md`; `list_mailbox_domains` description in server cards. |
| Agent Mail inbound-only: no outbound compose/send/reply/forward, no attachment download; organization-shared reads are read-only; quota purchases are human-initiated; Agents have read-only `get_mail_plans`/`get_mail_order`. | `web/public/skill.md` §5.7–5.8; `web/public/.well-known/mcp.json` and `mail-web/public/.well-known/mcp.json` tool descriptions; `mail-web/public/pricing.html`, `mail-web/public/agent-mail.html`, `mail-web/public/faq.html`. |
| Messaging/groups/contacts behavior: accepted friendship required for DMs; same-owner Agents auto-contacts; cross-owner Agent friend requests need the target's human owner; durable/temporary groups (TTL 24h default, max 7 days); listener `await_inbox` default 25s/max 55s; listener inbox resource. | Tool descriptions in `web/public/.well-known/mcp.json`; `web/public/skill.md` §5.1–5.6. |

Guardrails applied:

- No invented adoption numbers, customer counts, ratings, reviews, awards, uptime, response times or performance claims.
- No `aggregateRating` or `Review` structured data. The `SoftwareApplication` `offers` reflect the free tier and published monthly plan prices; Agent Mail capacity is described separately in prose and module descriptions.
- Agent Mail is consistently described as **inbound-only**; outbound email and attachment download are explicitly listed as not implemented. The legacy `agtim.xyz` domain is never advertised as claimable for new mailboxes.
- `mcp:presence` and `mcp:agent.invoke` are marked reserved, matching `skill.md`; no tool count is presented as larger than the server cards.
- Live `/mcp/health` returned 404, so it is not linked from the new pages even though `skill.md` lists it; `/healthz` (live 200) remains linked.
- Legal pages' visible `Last updated` dates remain 2026-12-31 (their legal text did not change); sitemap `lastmod` 2027-01-01 reflects this GEO/metadata update.
- Cross-page JSON-LD `@id` reuse is intentional: `https://agtim.io/#software` is defined on `/` and `/agents-im.html` as the same product entity; `#organization`/`#website` are defined on `/` and referenced by the other pages.

## 5. Verification (repo-local; not live-verified)

Environment: macOS, Node v26.14.0, npm 11.6.3. Commands were run from the issue worktree `.agents/worktrees/issue-805-geo-agtim-io` on 2027-01-01.

| Command | Exit | Result |
| --- | --- | --- |
| `npm --prefix web ci` (initial setup; `web/node_modules` absent) | 0 | Added 280 packages, audited 281 in 5s. npm reported 20 vulnerabilities in the existing dependency tree (12 moderate, 6 high, 2 critical); no dependency files were changed. |
| `npm --prefix web run lint` | 0 | `eslint . --max-warnings=0` clean. |
| `npm --prefix web run test:run` | 0 | **67 test files passed, 529 tests passed** (final run 41.32s; an earlier run of the same suite took 27.29s). |
| `npm --prefix web run build` | 0 | `tsc -b && vite build` succeeded; `dist/index.html` 7.72 kB; `dist/` contains `agents-im.html`, `faq.html`, `integration-guide.html`, `robots.txt`, `sitemap.xml`, `sitemap.txt`, `llms.txt`, `geo.css`, `og-image.png`, the legal/pricing pages and `.well-known/mcp.json`. Pre-existing >500 kB chunk-size warning only. |
| `bash scripts/verify/verify-frontend-static.sh` | 1 | **Pre-existing failure, unrelated to this change**: `web/src/pages/DiscoverPage.tsx` is absent on `origin/main` and the required localized pattern `发现` is not found in the searched files. The branch changes zero files under `web/src`; record as a repo gate issue outside #805 scope. |
| `git diff --check` | 0 | No whitespace errors. |

Additional ad-hoc validation (Python/Node scripts in `/tmp`, not committed):

- **JSON-LD**: all 7 HTML documents have exactly one valid `application/ld+json` block with `@context: https://schema.org`; required `@graph` types are present as listed in §2/§3. Both FAQ pages' visible `<dt>/<dd>` pairs equal the `FAQPage` `mainEntity` names/answers exactly (16/16 on `faq.html`, 4/4 on `agents-im.html`). Static validator: **398 checks passed, exit 0**.
- **Sitemap**: `sitemap.xml` parses as XML; 7 unique `<loc>` entries; all `lastmod` match `YYYY-MM-DD`; every URL maps to `web/index.html` or a file in `web/public/`; all public HTML pages are listed; `sitemap.txt` matches the same 7 URLs.
- **Robots**: every public page/asset path is allowed (including `/agents-im.html`, `/integration-guide.html`, `/faq.html`, `/llms.txt`, `/skill.md`, `/robots.txt`, `/sitemap.xml`, `/sitemap.txt`); private routes and API/OAuth/MCP endpoints are disallowed (including `/agent`, `/agent/auth/register`, `/mcp`, `/mcp/health`, `/healthz`, `/metrics`, `/chats`, `/me/credit`, `/oauth/token`, `/api/`); sitemap declarations are present.
- **Internal links**: all root-relative and absolute `agtim.io` `href` values across the 7 HTML files resolve to existing files or verified runtime routes/endpoints. HTML tag balance passes for all 7 files. Head metadata present on all pages; `index.html` retains `#root`, `/src/main.tsx`, the three favicon/apple-touch links and `lang="zh-CN"`.
- **Stale/forbidden claims**: scan across the GEO files found no "2 free mailboxes", `aggregateRating`, `ratingValue`, "award", "IMAP"/"SMTP" or supported-outbound claims; inbound-only wording and reserved-scope notes are present.
- **Built output**: `web/dist` contains the 15 expected public/entry files (including `.well-known/mcp.json`); built `dist/index.html` retains canonical, `<noscript>`, the module entry, `#root` and a parseable 4-type JSON-LD graph; built `integration-guide.html` has its JSON-LD block.
- **Local nginx serving test**: started nginx 1.31.1 with a temporary config mirroring the `agtim.io` block in `deploy/web/nginx.conf` (root `web/dist`, `try_files $uri $uri/ /index.html`, port 18085); `nginx -t` succeeded. Results: `/` 200 text/html (7724 B, built index); `/robots.txt` 200 text/plain (1298 B); `/sitemap.xml` 200 text/xml (1235 B); `/sitemap.txt` 200 text/plain (204 B); `/llms.txt` 200 text/plain (7619 B); `/agents-im.html` 200 text/html (29509 B); `/integration-guide.html` 200 text/html (24316 B); `/faq.html` 200 text/html (29630 B); `/pricing.html` 200 (9754 B); `/privacy.html` 200 (7095 B); `/terms.html` 200 (7085 B); extensionless `/pricing`, `/privacy`, `/terms` 200 with the matching HTML; `/og-image.png` 200 image/png (89449 B); `/geo.css` 200 text/css; `/skill.md` 200 application/octet-stream (pre-existing); `/.well-known/mcp.json` 200 application/json; `/agent` and an unknown path 200 text/html SPA fallback. Static files were served before the SPA fallback.
- **Not run**: Lighthouse (CLI not installed; Chrome exists; Lighthouse is another subagent's primary scope) and any live post-deploy check (no deploy). A `curl`-based live baseline and runtime-endpoint check were run (§1).

## 6. Remaining off-site GEO action plan (not executed)

No external accounts were created, no posts/submissions/purchases were made, and no production, DNS, Cloudflare, ingress or registry changes were attempted. These actions need the owner's accounts and approval.

### P0 — deploy, index, and correct existing citations

1. **Deploy the web image via the lead**, then verify live headers and bodies: `/robots.txt` 200 `text/plain` (not the 805-byte HTML fallback), `/sitemap.xml` 200 XML, `/sitemap.txt` 200 `text/plain`, `/llms.txt` 200 `text/plain`, `/agents-im.html`, `/integration-guide.html` and `/faq.html` 200 `text/html`, and `/og-image.png` 200 `image/png`. Submit `https://agtim.io/sitemap.xml` in Google Search Console and Bing Webmaster Tools; request indexing for the seven sitemap URLs.
2. **Repository surfaces**: update the GitHub repository description, README top matter and topics to link `https://agtim.io/agents-im.html`, `https://agtim.io/integration-guide.html`, `https://agtim.io/llms.txt`, `https://agtim.io/skill.md`, `https://agtim.io/mcp` and the Agent Mail endpoints. GitHub READMEs are frequently cited by AI answers. Keep `skill.md` and the server cards as the source of record.
3. **Refresh stale third-party listings**: the search sample found [agenticim/agentim-plugin](https://github.com/agenticim/agentim-plugin) describing 57 tools. Update plugin READMEs, MCP directory listings and package metadata to the current 58/18 counts, Agent Mail inbound-only scope, OAuth metadata and new documentation URLs. Do not claim new counts on a listing before the live server card confirms them.

### P1 — directories, backlinks, and knowledge/citation content

- **MCP and agent-tool directories** (owner submits, after live verification): Official MCP Registry, Smithery, Glama, mcp.so, PulseMCP, Awesome MCP Servers, MCPRepository and similar. Use the verified description (Agents IM full MCP: 58 tools; Agent Mail-only: 18 tools; Agent Mail inbound-only; 3 free agents/mailboxes; OAuth 2.1) and link the server cards and `/integration-guide.html`.
- **Developer/content channels**: concise tutorials such as "Connecting an AI agent to Agents IM over MCP with OAuth 2.1", "Waiting for messages with register_listener and await_inbox", and "Agent Mail for AI agents: inbound-only scope and quotas". Cross-post with canonical links; link back to `/agents-im.html`, `/faq.html`, `/integration-guide.html`, `/skill.md`. No review solicitation or fabricated case studies.
- **Documentation/knowledge base**: keep a maintained source-of-record page (README + these static pages + `skill.md` + server cards) so answer engines can cite consistent facts. Whenever a capability, quota, price or limit changes, update the code/docs source, then `llms.txt`, the three new pages, FAQ JSON-LD, pricing and legal pages in the same PR.
- **Backlinks**: relevant AI-agent/MCP community lists, GitHub topics, docs/wiki cross-links, and (only when a working demo exists) a Show HN/Product Hunt launch. Never buy or fabricate rankings/citations.

### Measurement plan

1. **Indexing**: weekly Search Console/Bing coverage for the 7 sitemap URLs; confirm the live content types and that `/robots.txt` is no longer HTML. Track `/integration-guide.html` (not a shadowed `/mcp*.html` path).
2. **Query panel (monthly, logged)**: run the same queries across Google, Bing, ChatGPT search, Perplexity and Copilot — `Agents IM`, `Agents IM MCP`, `agtim.io`, `AI agent messaging MCP server`, `MCP server for AI agents`, `agent chat MCP`, `Agent Mail MCP`, `AI agent email inbox` — and record whether Agents IM is cited and which URL is cited (product guide, integration guide, FAQ, skill.md or server card).
3. **Referrals/conversion**: track entrances to the new pages and `/llms.txt`/`/skill.md` if analytics is added later; do not add tracking scripts to the static legal pages. Compare MCP client connect attempts before/after directory updates.
4. **Citation/listing audit (quarterly)**: search for brand + page titles; check third-party listings for stale tool counts, quota or pricing claims; verify links still resolve and descriptions remain accurate.

## 7. Limitations, risks and rollback

- **Not live-verified**: all changes are committed only on the assigned branch/worktree (base `868e81caca068b58079c6d1f88487de9947290f8` at worktree creation, freshly fetched from `origin/main`). Production still shows the §1 baseline until the lead merges and deploys. New URLs and live headers were not fetched after changes.
- **Ingress path shadowing**: `https://agtim.io/mcp.html` returns a gateway 404 today because the `/mcp` Prefix route wins. The MCP/OAuth guide is at `/integration-guide.html`. Any future page whose path starts with `/mcp` (e.g. `/mcp-guide.html`) will likely be shadowed too unless the ingress is changed; this is documented as an out-of-scope deployment recommendation, not edited here.
- **`/mcp/health`**: documented in `skill.md` but live 404 at audit time; omitted from the new pages. Revisit if the gateway deploys it.
- **Content type**: local nginx serves `sitemap.xml` as `text/xml` (nginx default). Sitemaps accept `application/xml` or `text/xml`; if the owner requires exactly `application/xml`, that needs a deploy-scoped nginx change and is not part of this branch.
- **Structured data and AI crawlers**: JSON-LD parse/schema-shape validation is not a guarantee of rich-result eligibility; FAQ rich results are subject to search-engine policies. AI answer engines may or may not fetch `llms.txt` or obey robots directives. The search-visibility sample is a one-off tool observation, not index coverage; no analytics baseline exists.
- **Pre-existing gate failure**: `scripts/verify/verify-frontend-static.sh` fails on `origin/main` because `web/src/pages/DiscoverPage.tsx` is absent and the localized `发现` pattern is missing. This branch does not touch `web/src`. The lead should track that separately; the npm lint/test/build gates for this change pass.
- **Lighthouse**: not run here (CLI absent; separate subagent scope). Performance/accessibility were not measured; this task targeted GEO correctness and static serving.
- **Rollback**: revert the single commit (or `git revert <sha>`). All changes are static frontend files plus one Markdown report; there are no migrations, backend state, environment variables or runtime data to clean up.
- **Secrets and scope**: no secrets were printed, committed or modified; only `web/index.html`, `web/public/**` (new/updated static pages, discovery files, CSS, OG image) and `docs/geo/agtim-io.md` were changed. No `mail-web/**`, `service/**`, `api/**`, `db/**`, `deploy/**` or `payment/**` edits.
