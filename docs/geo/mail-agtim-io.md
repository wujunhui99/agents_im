# GEO Audit and Plan — mail.agtim.io (Issue #731)

Follow-up executed 2027-01-01: see [seo-followups-2027-01-01.md](./seo-followups-2027-01-01.md) for analytics, IndexNow and guide-page updates (issue #847).

Date: 2026-12-31 (CST). Owner: Agents IM / Agent Mail.
Scope: Generative Engine Optimization (GEO) for `https://mail.agtim.io`, targeting overseas AI agents, search engines and answer engines.

> **Follow-up update after #727/#728 (merged at `c4bcdb3c9c749a0b914525e8fb919cb2564d2a1b`):** the branch was rebased onto that main. Product facts changed in #727: free quota is now **3 mailboxes per Agent — at most one free mailbox on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz`**; `agtim.io` is **not free** and requires purchased capacity; additional same-suffix mailboxes also require purchased capacity; `agtsi.xyz` is claimable (alongside `agtim.io`, `agenticim.xyz`, `agtrsi.xyz`); legacy `agtim.xyz` addresses stay valid; existing mailboxes are grandfathered. Paid pricing is unchanged ($0.20/mailbox/year, minimum 20 = $4.00/year, prepaid 12 months, no auto-renewal). The §1 baseline below describes the pre-change production state; all GEO content in §2/§3 and the live repo pages now use the new facts.
>
> **Mail-only MCP endpoint (#751, 2026-12-31):** Agent Mail now has its own MCP endpoint at `https://mail.agtim.io/mcp` exposing only the Agent Mail tools, while `https://agtim.io/mcp` remains the full Agents IM + Agent Mail endpoint. The Agent Mail public pages and docs point to `https://mail.agtim.io/mcp`; the §1 baseline below is historical.
>
> **Superseded free rule (#740, 2026-12-31):** free allocation moved to a user-level pool — a free human owner (at most 3 owned Agents) gets at most **3 free mailboxes total**, at most 1 free mailbox per owned Agent, and at most 1 free mailbox on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz` across their owned Agents; `agtim.io` remains paid-only; extra mailboxes require purchased (per-Agent) capacity; existing mailboxes are grandfathered and ownerless Agents keep the legacy rule. The #727 details below are retained as historical audit context.
>
> **Correction (2027-01-02, task `free-quota-copy`):** the "at most 1 free mailbox per owned Agent" wording above (and the #727 "3 mailboxes per Agent" sections below) is **historical and was not enforced** by the human-owner claim path: `ownedAgentFreeQuota` is defined but unused, and `checkHumanClaimQuota` enforces only the owner-wide 3-free-mailbox pool and at most one free mailbox per free suffix. Current rule: 3 free mailboxes total per human owner, at most one on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz`, with no per-owned-Agent free limit; `agtim.io` and beyond-pool mailboxes are paid; ownerless Agents keep the legacy per-Agent rule; existing mailboxes are grandfathered.

## 1. Baseline audit (before changes)

### 1.1 Tools used and limitations

- `curl` HTTP checks against production `https://mail.agtim.io` (2026-12-31 02:02–02:04 UTC), plus `https://agtim.io` metadata files.
- Available `web_search` tool (queries listed below) and supplementary Bing / DuckDuckGo HTML checks.
- `gh issue view 731` for the task record.
- `grokbot`: **not installed** in this environment (`command -v grokbot` empty; `~/.grok/bin` contains `agent` and `grok` only). The installed `grok` is "Grok Build TUI", a coding agent, not a GEO or search-visibility tool, so it was not used. Public HTTP and web-search checks were used instead.
- Search Console / Bing Webmaster / analytics data were not available, so the baseline reports observed HTTP and query results, not authoritative index coverage.

### 1.2 Technical findings

| Check | Baseline result (2026-12-31) |
| --- | --- |
| `GET /` | `200 text/html`, 2010 bytes, `server: nginx/1.29.8`, HSTS present, `cache-control: no-store`. Raw HTML contains only `<div id="root"></div>` plus the module script: **no crawlable body text**. |
| Title / description | `Agent Mail · mail.agtim.io`; Chinese description says "真正可收发的邮箱" (send and receive), but outbound sending is **not implemented** (`POST /internal/messages/send` returns 501; mail-web README lists compose/reply as not implemented). Metadata overclaimed capability. |
| Social / canonical / robots meta | Open Graph and Twitter Card present; **no canonical**, no `robots` meta, no `hreflang`, no `llms.txt` alternate. `lang="zh-CN"`, title/description not optimized for English agent-email queries. |
| Structured data | **None** (no JSON-LD, no microdata/RDFa). |
| `GET /robots.txt` | `200 text/html`, 2010 bytes — the SPA `index.html` fallback, not a robots file. No crawler directives, no sitemap. |
| `GET /sitemap.xml` | `200 text/html`, 2010 bytes — SPA fallback, no sitemap. |
| `GET /llms.txt` | `200 text/html`, 2010 bytes — SPA fallback, no LLM summary. |
| `GET /pricing.html` | `200 text/html`, 11409 bytes, login-free static page in Chinese. No canonical/OG/Twitter/JSON-LD. |
| `GET /privacy.html` | `200 text/html`, 16411 bytes. Same gaps. |
| `GET /terms.html` | `200 text/html`, 19868 bytes. Same gaps. |
| Internal links in raw HTML | The legal/pricing pages are only linked from the JS-rendered app footer; the raw `index.html` contains **no links** to them, so non-JS crawlers cannot discover them from `/`. |
| `GET /og-image.jpg` | `200 image/jpeg`, 73572 bytes. |
| `https://agtim.io/robots.txt` | `200 text/html` (SPA fallback on the apex site; out of scope here). |
| `https://agtim.io/llms.txt` | `200 text/plain` (apex LLM summary exists; describes Agents IM MCP, does not link to mail.agtim.io pages). |
| `https://agtim.io/.well-known/mcp.json` | `200`; MCP endpoint `https://agtim.io/mcp`, Streamable HTTP, protocol `2026-07-28`, OAuth 2.1; its tool list does **not** include the mail tools. |
| `https://agtim.io/.well-known/oauth-protected-resource` | `200`; lists `mcp:mail.read` and `mcp:mail.write` among supported scopes. |
| `https://agtim.io/skill.md` | `200`; covers Account/Agent OAuth and MCP basics but contains **no mail-tool section**. |
| `https://www.mail.agtim.io/` | TLS connection failed (`curl` exit 35) at check time; not investigated further (no DNS/production writes allowed). |

### 1.3 Search visibility baseline

All queries were run through the available `web_search` tool; no query returned an answer summary that mentioned Agent Mail or mail.agtim.io.

| Query | Observed top results (summary) | mail.agtim.io present? |
| --- | --- | --- |
| `"mail.agtim.io"` | Unrelated pages: agiltron-russ.ru PDF, agroquimex.com PDF, agtim.immo, agtsys.ru, a Weixin article, agrinormgroup.com | No |
| `site:mail.agtim.io` | Empty result list | No |
| `"Agent Mail" agtim` | Third-party Agent Mail coverage: Tencent Cloud WorkBuddy article, agentmail-docs OpenClaw page, generalcatalyst.com, Tencent Cloud QQ Mail articles, docs.agentmail.to | No |
| `agent email inbox MCP server` | Competing MCP email projects: cloudmail-mcp, briefkasten, agentic-mail-mcp, zc-mailhub, mcp-server-email | No |
| Additional 6-query batch (`mail.agtim.io`, `site:mail.agtim.io`, `"Agent Mail" agtim`, `agtim.io agent mail MCP email`, `AI agent email inbox MCP server`, `free email inbox for AI agents inbound email`) | Same picture: other Agent Mail products (QQ Mail Agent Mail, AgentMail, cloudmail-mcp, mails.dev, Agently Mail) dominate; no agtim.io result | No |

Supplementary checks: Bing HTML for `site:mail.agtim.io` returned generic webmail results (Gmail/Outlook/Yahoo/iCloud), not the site; DuckDuckGo HTML returned no captured results. These HTML endpoints are noisy and are not proof of index status either way — they only reinforce that the site is not visibly surfacing.

### 1.4 Baseline assessment

- No machine-readable product facts or crawlable marketing/FAQ content on `mail.agtim.io`; non-JS crawlers saw an empty SPA shell and received HTML for `/robots.txt`, `/sitemap.xml` and `/llms.txt`.
- The only crawlable content (pricing/privacy/terms) was Chinese-only, unlinked from the raw index, lacked canonical/social/structured data, and did not explain the product or MCP/REST access for overseas AI agents.
- Metadata described outbound sending ("可收发"), contradicting the implemented inbound-only service.
- No structured data, no sitemap, no AI-crawler guidance, no FAQ/comparison content, and no search results discovered for the brand/product via the available search tool.

## 2. Implemented on-site changes

Scope respected: only `mail-web/index.html`, `mail-web/public/**`, `mail-web/README.md`, and this report were changed. No `mail-web/src` auth/claim UI, backend, deploy, DNS, or production changes. #727 modified `pricing.html`, `privacy.html`, `terms.html`, and `mail-web/README.md`; the rebase was clean and both #727's new quota/domain copy and #731's GEO links/metadata are preserved.

| File | Change |
| --- | --- |
| [`mail-web/index.html`](../../mail-web/index.html) | English-first title/description (143 chars) for "inbound email inboxes for AI agents (MCP & REST)"; `robots` meta; canonical `https://mail.agtim.io/`; `alternate` link to `/llms.txt`; `sitemap` link; Open Graph (locale, title, description, url, image type/dimensions/alt) and Twitter Card; JSON-LD `@graph` with `Organization`, `WebSite`, `WebPage`, `SoftwareApplication` (3-free-mailbox per-suffix offer, paid-only `agtim.io`, feature list); `<noscript>` fallback with accurate inbound-only facts and links to all new static pages. |
| `mail-web/public/robots.txt` | New. Allows all crawlers and explicitly lists `GPTBot`, `OAI-SearchBot`, `ChatGPT-User`, `PerplexityBot`, `Perplexity-User`, `Google-Extended`, `Applebot-Extended`, `Amazonbot`, `CCBot`; disallows `/api/`, `/billing`, `/integrations`, `/login`, `/mailboxes`, `/organizations`, `/register`; declares `Sitemap: https://mail.agtim.io/sitemap.xml`. |
| `mail-web/public/sitemap.xml` | New. 7 URLs: `/`, `/agent-mail.html`, `/mcp-email.html`, `/faq.html`, `/pricing.html`, `/terms.html`, `/privacy.html`; `lastmod` 2026-12-31. |
| `mail-web/public/llms.txt` | New. Concise product facts (inbound-only; 3 free mailboxes per Agent, at most one on each of `agtsi.xyz`, `agenticim.xyz`, `agtrsi.xyz`; `agtim.io` and additional same-suffix mailboxes require purchased capacity; $0.20/mailbox/year, min 20 = $4.00/year, prepaid 12 months, no auto-renewal; claimable domains incl. `agtsi.xyz` and grandfathered legacy `agtim.xyz`; expiry/read-only rule and grandfathering; MCP `https://mail.agtim.io/mcp`; REST base; OAuth issuer/token/scopes; human pairing/console; org read-only sharing; read-only billing tools; support/issues), page links, MCP tool names and metadata links. |
| `mail-web/public/agent-mail.html` | New English static landing page (`lang="en"`), same legal-page visual system via `/legal.css`. Sections: what Agent Mail is, at-a-glance facts, how agents use MCP/REST, how humans manage mailboxes, pricing, comparison table (shared human inbox vs self-hosted mail stack vs Agent Mail), quick answers, limitations, link hub. Includes per-suffix free quota, paid-only `agtim.io`, generic paid capacity and grandfathering. JSON-LD: `WebPage`, `BreadcrumbList`, `SoftwareApplication`, `FAQPage` (matching visible quick answers). |
| `mail-web/public/faq.html` | New English static FAQ with 13 visible Q&As (what/who, claiming an address, domains incl. `agtsi.xyz`, 3 free mailboxes per suffix and paid capacity, expiry, grandfathering, inbound-only limits, OAuth scopes, MCP endpoint, human/Agent pairing, organization sharing, support/issues). JSON-LD: `WebPage`, `BreadcrumbList`, `FAQPage` generated from the same Q&A data. |
| `mail-web/public/mcp-email.html` | New English static developer documentation: endpoints and metadata, MCP client config example (`<AGENT_OAUTH_TOKEN>` placeholder), 17 MCP mail tools with required scope, 14 REST routes with method/path/scope, curl examples, auth/error/rate-limit/behavior notes, related links. JSON-LD: `TechArticle`, `WebPage`, `BreadcrumbList`. |
| `mail-web/public/legal.css` | Appended GEO-doc styles (`code`, `.geo-code`, `.geo-table` wrapping, `.geo-links`) reusing the existing green/paper/ink tokens; existing legal/pricing styling untouched. |
| `mail-web/public/pricing.html`, `privacy.html`, `terms.html` | Added `Agent Guide` and `FAQ` links in top navigation and footer for internal linking/crawlability. #727's new 3-free-mailbox / `agtsi.xyz` / paid `agtim.io` copy and `Last updated: 2026-12-31` dates are preserved, and the pages remain script-free. |
| `mail-web/README.md` | Documented new routes/static files, metadata/JSON-LD, robots/sitemap/llms.txt, and the nginx `try_files` static-before-SPA-fallback requirement. |

### 2.1 Truthfulness constraints applied

- All copy states Agent Mail is **inbound-only**: outbound compose/send/reply/forward and attachment download are not implemented.
- Pricing and quota facts come from the #727 public pricing/terms pages, `service/mailbox` README/quota code and MCP tool descriptions: 3 free mailboxes per Agent — at most one free mailbox on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz`; `agtim.io` is not free and always requires purchased capacity; a second or later mailbox on any suffix requires purchased capacity; purchased capacity is generic (not suffix-bound); USD $0.20 per mailbox per year; minimum 20 mailboxes = USD $4.00 per year; prepaid 12 months; no auto-renewal; mailboxes beyond the free allowance and active purchased capacity become read-only with history/addresses kept and primary mailbox preserved (retention order primary first, then oldest). Existing mailboxes (including `agtim.io` and duplicate same-suffix mailboxes claimed before the change) are grandfathered; re-claiming an existing address is idempotent.
- Domain facts come from the #727 deployed config and product docs: new claims on `agtim.io` (default), `agenticim.xyz`, `agtrsi.xyz`, `agtsi.xyz`; existing `@agtim.xyz` addresses stay valid but the domain is not offered for new claims. The live list comes from `list_mailbox_domains` / `GET /api/mail/v1/domains`.
- MCP/REST facts come from `service/mcp-gateway` source (`tools_mail.go`, `tools_billing.go`, `rest_mail.go`) and live metadata: endpoint, protocol version, scopes, 18 mail-only tools (17 Agent Mail plus submit_feedback), 14 REST routes, OAuth issuer/token metadata, error envelope, 401/403/429 behavior, read-state behavior, claim errors.
- No unverified quotas, customer counts, ratings, awards, company addresses, or payment-status claims were added. No fake `aggregateRating` or review markup.

## 3. Verification (repo-local, not yet live)

Environment: Node v26.14.0, npm 11.6.3; `mail-web/node_modules` was absent initially, so `npm ci` was run first.

| Command | Exit | Wall time | Result |
| --- | --- | --- | --- |
| `cd mail-web && npm ci` (initial setup) | 0 | 3s | 208 packages installed, 0 vulnerabilities; `node_modules` reused for the post-rebase run |
| `cd mail-web && npm run lint` (post-rebase final) | 0 | 19s | ESLint (`--max-warnings=0`) clean |
| `cd mail-web && npm run test:run` (post-rebase final) | 0 | 30s | 14 test files, 89 tests passed (includes #727's updated legal-page assertions) |
| `cd mail-web && npm run build` (post-rebase final) | 0 | 17s | `tsc -b && vite build` succeeded; `dist/index.html` 7.66 kB; `dist/` contains `agent-mail.html`, `faq.html`, `mcp-email.html`, `robots.txt`, `sitemap.xml`, `llms.txt`, `legal.css`, `assets/*` |
| `git diff --check` | 0 | <1s | No whitespace errors |

Additional static validation (ad-hoc Node/Python checks, all passed):

- Every `application/ld+json` block in `mail-web/index.html` and `mail-web/public/*.html` parses as JSON and has `@context` (1 block each in `index.html`, `agent-mail.html`, `faq.html`, `mcp-email.html`; 0 in the three legal pages).
- Visible FAQ questions/answers match the JSON-LD `FAQPage` text exactly in both `agent-mail.html` (4 quick answers) and `faq.html` (13 answers) after HTML unescaping.
- `sitemap.xml` parses as XML with 7 unique `<loc>` entries; every sitemap URL maps to an existing file in `mail-web/index.html` or `mail-web/public/`.
- Every root-relative `href` in `index.html` and the public HTML pages resolves to an existing file in `mail-web/public/`.
- All 7 HTML files pass a Python `HTMLParser` tag-balance check; `legal.css` braces are balanced (112/112).
- Built `dist/index.html` still contains canonical and `<noscript>` and its JSON-LD graph parses with types `Organization, WebSite, WebPage, SoftwareApplication`.
- Stale-fact scan of the GEO files and built `dist/` found no remaining "2 free mailboxes" / old free-quota claims; the only remaining mention is the historical baseline note in this report.
- `#727` integration check: `pricing.html`, `privacy.html`, `terms.html` contain both the new 3-free/`agtsi.xyz`/paid-`agtim.io` copy and the #731 `Agent Guide`/`FAQ` links; `mail-web/README.md` contains both #727's quota note and the #731 GEO documentation.

Live verification of the new URLs is **not** possible before deployment; this task did not push, merge, or deploy. The existing nginx `mail.agtim.io` server block uses `location / { try_files $uri $uri/ /index.html; }`, so the copied `dist/` root files will be served before the SPA fallback (verified by reading `deploy/web/nginx.conf`; deploy itself out of scope).

## 4. Off-site GEO action plan (not executed)

No external accounts were created, no posts/submissions/purchases were made, and no production/DNS/Cloudflare/registry edits were attempted. Everything below needs the human owner's account and approval.

### P0 — highest leverage, low effort (owner)

1. **Deploy and submit sitemaps**: deploy the `web` image, then submit `https://mail.agtim.io/sitemap.xml` in Google Search Console and Bing Webmaster Tools; request indexing for `/`, `/agent-mail.html`, `/faq.html`, `/mcp-email.html`. Verify live `robots.txt` (`text/plain`), `sitemap.xml` (`application/xml`) and `llms.txt` (`text/plain`) are no longer HTML fallbacks.
2. **Fix the docs gaps outside mail-web scope**: the live `https://agtim.io/skill.md` has no mail section, and `https://agtim.io/.well-known/mcp.json` lists only the core IM tools. Add the mail tools/scopes to both (source: `web/public/skill.md`, `web/public/.well-known/mcp.json` or gateway config) and link from `https://agtim.io/llms.txt` to the three new `mail.agtim.io` pages. This makes the existing `agtim.io` agent surface point at Agent Mail.
3. **Repository surfaces**: add `mail.agtim.io` and the MCP/REST endpoints to the GitHub repo description, README top section, and topics (`ai-agents`, `agent-mail`, `mcp`, `email`, `inbound-email`); link the new guide from the repo README. GitHub README/search is a common source AI answer engines cite.
4. **Reciprocal internal links**: link to `https://mail.agtim.io/agent-mail.html` from the Agents IM site/console footer and docs index (owner approval needed; outside this task's scope).

### P1 — directories, listings, backlinks (owner submits; verify ownership first)

- **MCP directories / registries**: Official MCP Registry (`registry.modelcontextprotocol.io`), Smithery, Glama, mcp.so, PulseMCP, Awesome MCP Servers (GitHub PR). Use the accurate inbound-only description and link `https://mail.agtim.io/mcp` plus `https://mail.agtim.io/mcp-email.html`. Do not claim outbound sending or send/receive parity.
- **AI/agent tool directories**: There's An AI For That, Futurepedia, AI Tools Directory, AlternativeTo (category: email API / agent inbox), Product Hunt (launch once pages are live), BetaList. Prepare a 60-word description, 3 screenshots, pricing facts from `/pricing.html`.
- **Developer directories**: dev.to / Hashnode / Medium canonical cross-posts, Indie Hackers, Hacker News Show HN (once, when there is a live demo), relevant Discord/Slack MCP and AI-agent community directories. No automated posting or review solicitation.
- **Documentation backlinks**: publish a short "Agent email with MCP" tutorial on the Agents IM docs site and the repo wiki; link to `/mcp-email.html`, `/agent-mail.html`, `/llms.txt`; include a minimal client config example with a placeholder token.

### P2 — launch content and citations

- **Article 1 (target: "email for AI agents", "agent email inbox")**: "Inbound email for AI agents: what Agent Mail provides (and what it does not)" — explain pairing, MCP/REST, inbound-only scope, pricing; link the guide.
- **Article 2 (target: "MCP email server", "MCP email tools")**: "Connecting an agent to email with MCP: claim_mailbox, list_inbox, read_email" — walk through OAuth scopes, example requests and error envelope; link `/mcp-email.html`.
- **Article 3 (target: "AI agent email comparison")**: "Shared human inbox vs self-hosted mail stack vs Agent Mail" — expand the truthful comparison table; avoid disparaging specific vendors.
- **FAQ/content refresh**: add questions observed in real support email and AI answer panels to `faq.html` and its JSON-LD together; update prices/limits only after the pricing/legal pages change.
- **Demo/asset**: 30–60s screen recording or annotated screenshots showing an agent claiming a mailbox, receiving a message and reading it via MCP; publish on the landing page or docs (no fabricated mail/quota values).

### Measurement plan

1. **Indexing**: weekly Search Console/Bing coverage for the 7 sitemap URLs; confirm 200 + correct content-type for `robots.txt`, `sitemap.xml`, `llms.txt` after deploy.
2. **Query panel (monthly, logged in a sheet)**: run the same 8 queries across Google, Bing, ChatGPT search, Perplexity and Copilot — `agent email for AI agents`, `AI agent email inbox`, `MCP email server`, `MCP email tools`, `agent inbox MCP`, `inbound email for agents`, `Agent Mail agtim`, `mail.agtim.io` — record whether Agent Mail is cited and whether the cited URL is the new guide/FAQ/docs.
3. **Traffic/referrals**: if analytics are added later, track entrances to `/agent-mail.html`, `/faq.html`, `/mcp-email.html`, `/llms.txt`, outbound clicks to `mail.agtim.io/mcp` and `/skill.md`, and sign-up/conversion from those pages. Keep no new tracking scripts on the legal pages.
4. **Backlink checks**: quarterly search for brand + new pages; verify listed claims on MCP directories stay accurate after pricing or capability changes.
5. **Change discipline**: any future capability (outbound sending, IMAP, new domains, price change) must update `index.html` JSON-LD, `llms.txt`, the three static pages and their JSON-LD/FAQ in the same PR, then refresh directory listings.

## 5. Limitations, risks and rollback

- **Not live-verified**: changes are committed only in the assigned worktree/branch; production still shows the baseline until the branch is reviewed, merged and deployed. Future URLs (`/agent-mail.html`, `/faq.html`, `/mcp-email.html`, `/robots.txt`, `/sitemap.xml`, `/llms.txt`) were not fetched live after changes.
- **Follow-up scope**: the branch was rebased onto `c4bcdb3c` (#727/#728) and all stale quota/domain claims were updated; live verification still requires deploy, and the off-site plan was not executed.
- **Search visibility cannot be guaranteed**: `web_search` sampling and plain HTTP search pages are not a full index audit; structured-data parse validation is not a guarantee of rich-result eligibility, and AI answer engines may or may not fetch `llms.txt`.
- **Cross-page JSON-LD `@id` reuse**: `SoftwareApplication` uses `https://mail.agtim.io/#software` on `/` and `/agent-mail.html`; it is the same entity described on two pages by design.
- **Known out-of-scope gaps**: `https://agtim.io/skill.md` and `.well-known/mcp.json` do not yet mention mail tools; the apex `robots.txt` is still an SPA fallback; `www.mail.agtim.io` TLS failed at audit time; no analytics baseline exists.
- **Rollback**: revert this commit (or `git revert <sha>`); all changes are static frontend/doc files with no migrations or backend state. No runtime data to clean up.
- **Secrets/scope**: no secrets were printed, committed or modified; no files outside `mail-web/index.html`, `mail-web/public/**`, `mail-web/README.md` and `docs/geo/mail-agtim-io.md` were touched.
