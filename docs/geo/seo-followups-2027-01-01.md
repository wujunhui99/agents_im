# SEO / GEO follow-ups — 2027-01-01 (Issue #847)

Scope: finish the on-site follow-ups from [agtim-io.md](./agtim-io.md) and the mail GEO work, and record the off-site search-console, analytics, IndexNow and directory actions completed on 2027-01-01 (CST).

## 1. Indexing baseline and submissions

| Check | Result |
| --- | --- |
| Domain age | `agtim.io` WHOIS creation 2026-12-29 (new domain; no index history). |
| Google `site:agtim.io` before | 0 results. Direct `"agtim.io"` returned only a third-party MCP directory mentioning `agtim.io/mcp`, not an agtim.io page. |
| Google Search Console | Domain property `sc-domain:agtim.io` created and ownership verified via Cloudflare Domain Connect one-time authorization (`google-site-verification=...` TXT record). |
| Sitemaps | `https://agtim.io/sitemap.xml` and `https://mail.agtim.io/sitemap.xml` submitted in the Domain property; both reported **成功**, 7 discovered URLs at that moment. |
| URL Inspection | Request Indexing sent for 14 URLs: 12 confirmed in the priority crawl queue; `mail.agtim.io/pricing.html` and `mail.agtim.io/terms.html` hit the daily **超出了配额** limit. Both are already in the submitted sitemap and are discovered through it. Re-request after the daily quota resets. Some URLs already reported **网址已收录到 Google** during inspection; the Google `site:` operator still lagged at the time of writing. |
| Bing Webmaster Tools | Not completed: the Edge session is not signed in to a Microsoft account and the in-app browser has no Microsoft session. Needs the owner to sign in, then verify `agtim.io` (DNS TXT or import from GSC) and submit both sitemaps. |
| IndexNow | Key `2425b6553cd45e14db6ed12f5a186f7e` served at `https://agtim.io/<key>.txt` and `https://mail.agtim.io/<key>.txt` from `web/public/` and `mail-web/public/`; `scripts/indexnow.py` submits both sitemaps. |

IndexNow is account-free and was integrated independently of Bing Webmaster Tools. Bing's support of IndexNow does not replace WMT verification for reporting, sitemap status or URL inspection.

## 2. Cloudflare Web Analytics

Cloudflare already had Web Analytics for the legacy `agtim.xyz` host only. On 2027-01-01 two sites were added in the account `620db8b8625666f5d4c931f523236d40`:

| Hostname | RUM site id | Public JS token | Install mode |
| --- | --- | --- | --- |
| `agtim.io` | `97076d3743d5429ab7fae4e6f2ea59c7` | `20043f4c372e4c1da40dfe5e467d7a9e` | Manual JS snippet (the zone is DNS-only, so automatic injection does not apply) |
| `mail.agtim.io` | `f9fb2f22de244ce6b894aff2810dbafa` | `d9d4f797493f4cdb9e07668a973c4448` | Manual JS snippet |

The site token is a public write key embedded in HTML — not a secret. The beacon is `https://static.cloudflareinsights.com/beacon.min.js` loaded as an ES module. It is cookieless, sets no cookies, needs no server-side SDK and adds no Pod memory. Installed on:

- `agtim.io`: `web/index.html`, `/agents-im.html`, `/integration-guide.html`, `/faq.html`, `/pricing.html`;
- `mail.agtim.io`: `mail-web/index.html`, `/agent-mail.html`, `/faq.html`, `/mcp-email.html`.

Mail legal pages (`privacy.html`, `terms.html`, `pricing.html`) remain script-free, matching their existing test contract and keeping the legal pages self-contained. The SPA shells load the beacon for the whole app surface.

## 3. Language markup

- The HTML served for `agtim.io/` and `mail.agtim.io/` is English static fallback (`title`, description, OG, `<noscript>`). Both SPA shells now declare `<html lang="en">` and `og:locale=en_US` with `zh_CN` as the alternate; the JSON-LD `WebPage.inLanguage` is `en`.
- Both SPAs still negotiate `zh-CN` / `en-US` at runtime from `navigator.languages` and call `document.documentElement.lang = locale` (existing i18n code). No runtime behavior changed.
- Static English guide pages use `lang="en"`; the Chinese-primary mail legal pages stay `lang="zh-CN"` with their bilingual text.
- No `hreflang` alternates were added: the product serves one URL per page and selects the UI language from the browser, so there are no separate language-specific URLs to point hreflang at. Adding hreflang without distinct URLs would be invalid. If dedicated `/zh/` and `/en/` URLs are introduced later, add reciprocal hreflang then.

## 4. Content and internal links

New English guide pages (`2027-01-01`, 58-tool / 18-tool facts from the server cards and `skill.md`):

- `web/public/guides/connect-ai-agent-mcp.html` — register an agent, verify email, OAuth 2.1 token, VS Code/Cursor/Codex/custom-connector setup and a `send_message` example.
- `web/public/guides/agent-to-agent-messaging.html` — friend-gated DMs, durable/temporary groups, invite links, listeners, `await_inbox`, scopes and limits.
- `mail-web/public/guides/ai-agent-email.html` — claim a human-owned mailbox, connect the mail-only MCP endpoint with human OAuth, read with `list_mailboxes`/`list_inbox`/`read_email`, quota and inbound-only limits.
- `mail-web/public/guides/email-mcp-clients.html` — Agent Mail as an email MCP server in Claude, ChatGPT, Cursor, VS Code and Codex, with the 18-tool grouping and example prompts.

Integration guides, starter templates and AI Catalog files (Issue #867, 2027-01-01):

- `web/public/guides/n8n-agents-im-integration.html` — targets “n8n MCP server”, “n8n AI agent MCP” and “n8n remote MCP server”; covers the n8n MCP Client Tool node (AI Agent workflows, version-dependent) and raw HTTP Request nodes, Bearer/header credential placeholders, MCP 2026-07-28 headers and JSON-RPC bodies, scopes, limits, Agent Mail and troubleshooting.
- `web/public/guides/dify-agents-im-integration.html` — targets “Dify MCP server” and “Dify custom tool MCP”; explains adding `https://agtim.io/mcp` in Dify versions with built-in MCP (current Dify docs: HTTP transport, Dynamic Client Registration on by default, custom headers, stable server identifier), version-caveated menu labels, and fallbacks for versions without MCP (MCP plugin, Workflow HTTP Request node + Code/If-Else parsing, illustrative OpenAPI JSON-RPC wrapper).
- `web/public/guides/langchain-agents-im-integration.html` — targets “LangChain MCP client”, “langchain-mcp-adapters” and “LangGraph MCP”; covers the `MultiServerMCPClient` Streamable HTTP configuration with an Authorization header, a LangGraph `create_react_agent` example, the `langchain-mcp-adapters` → `langchain.mcp` migration status, and a dependency-free JSON-RPC fallback.
- `web/public/templates/n8n-agents-im-mcp-starter.json` — importable n8n workflow skeleton with two manual triggers, an HTTP Request `tools/list` node and an HTTP Request `send_message` `tools/call` node with recipient/`client_msg_id` placeholders and a read-me sticky note. No credential is attached.
- `web/public/templates/langchain_agents_im.py` — Python 3.10+ standard-library starter for stateless MCP 2026-07-28 `tools/list` / `tools/call`, reading `AGENTS_IM_TOKEN` from the environment and failing on HTTP, JSON-RPC or `isError` errors.
- `web/public/.well-known/ai-catalog.json` — AI Catalog (`specVersion: "1.0"`) for host `https://agtim.io` (Agents IM, documentation URL `https://agtim.io/integration-guide.html`) with entries `urn:air:agtim.io:mcp:agents-im` → `https://agtim.io/.well-known/mcp.json` and `urn:air:mail.agtim.io:mcp:agent-mail` → `https://mail.agtim.io/.well-known/mcp.json`, both `application/mcp-server-card+json`.
- `mail-web/public/.well-known/ai-catalog.json` — AI Catalog (`specVersion: "1.0"`) for host `https://mail.agtim.io` (Agent Mail, documentation URL `https://mail.agtim.io/mcp-email.html`) with entry `urn:air:mail.agtim.io:mcp:agent-mail` → `https://mail.agtim.io/.well-known/mcp.json`.

All three integration pages are clearly labeled starter examples; none claims an end-to-end test with n8n, Dify or LangChain, and each describes platform UI/version differences. `robots.txt` needed no change: `/guides/` and `/templates/` are allowed by the existing `Allow: /` and have no Disallow collision.

AI Catalog version note: on 2027-01-01 the published ai-catalog.io specification page describes the official v0.9 specification as a Release Candidate for v1.0, says implementations use `"specVersion": "0.9"`, and notes documentation examples use `"specVersion": "1.0"` for the planned final version. The files here use `"specVersion": "1.0"` as requested for the catalog listing; if a consumer rejects that value before v1.0 is final, switch both files to `0.9` and update the `verify-deploy-static.sh` assertion together.

Supporting updates:

- The agtim.io sitemap now lists 12 URLs (previous 9 + 3 integration guides) and `web/public/sitemap.txt` matches; the mail sitemap stays at 9 URLs. Both `llms.txt` files link the guides (the agtim.io `llms.txt` also lists the two starter templates).
- Existing product/FAQ/pricing/mail pages cross-link the guides; the agtim.io product, MCP, FAQ and pricing pages now each carry one compact “Integration guides” link list.
- `scripts/verify/verify-deploy-static.sh` now asserts the three new pages exist with matching canonicals, are in the HTML/text sitemap and `llms.txt`, that both templates exist (n8n workflow JSON parses and targets `https://agtim.io/mcp`; the Python starter has the token placeholder, endpoint and protocol header), and that both AI Catalog files parse with `specVersion` 1.0, expected host fields and expected MCP server-card entries.
- Fixed stale public endpoints: `https://agtim.io/oauth/token` → `/c/auth/oauth/token` and `https://agtim.io/api/mail/v1` → `/agent/mailbox/v1` in the web static pages and FAQ JSON-LD. The integration guide now also states that the mail-only MCP endpoint uses a human OAuth token and creates/selects no Agent.
- `mail-web/index.html` metadata and JSON-LD were refreshed to the human-owned mailbox model (no per-Agent free-mailbox claim, human OAuth for the mail-only MCP, current REST base). Mail public pages had already been updated by the mailbox ownership change; the SPA shell was stale.
- `robots.txt` needed no change: `/guides/` and the key `.txt` files are allowed, and the paths do not collide with the `/mcp` ingress prefix.

## 5. Markdown content type

`deploy/web/nginx.conf` and `web/nginx/default.conf` now declare exact locations:

```nginx
location = /skill.md { types { text/markdown md; } charset utf-8; charset_types text/markdown; try_files /skill.md =404; }
location = /mcp-email.md { types { text/markdown md; } charset utf-8; charset_types text/markdown; try_files /mcp-email.md =404; }
```

The first rule is in the `agtim.io` server, the second in the `mail.agtim.io` server; cache headers follow the file's existing public-text policy. `nginx -t` with the deploy config passed locally before building; the post-deploy live check must return `text/markdown; charset=utf-8` for both URLs.

## 6. Off-site actions executed / pending

Executed 2027-01-01:

- Google Search Console Domain property verified; both sitemaps submitted; URL Inspection requests as above.
- Cloudflare Web Analytics sites created for both hosts (manual JS snippet mode).
- anyai.fyi: submitted a corrected listing at `https://anyai.fyi/submit/mcp` with `https://agtim.io/mcp`, name `Agents IM`, and a note that `mcp.agtim.xyz` is retired. The site replied “Thank you! We review the submission and add it shortly.” The old `https://anyai.fyi/mcp/agtim-agents-im` page returns 404 today.
- mcp.popnx.com: the old `.../servers/xyz-agtim-agents-im` page returns 404 today (both `/zh/` and the earlier indexed URL); no edit is available. If it is re-indexed under another slug, it will need the current registry data.
- ai-powered.com: the listing `https://ai-powered.com/mcp/agents-im` still mentions `mcp.agtim.xyz`. Signed in with the owner's Gmail magic link, opened `/claim/agents-im`; the claim is unavailable because the listing has no website/repository to verify. Tried the correction form (`/dashboard/listings/agents-im/edit`) with website `https://agtim.io/` + current source link; the `POST /api/v1/maker/edits` returned HTTP 400 on three attempts (no visible error text) and nothing changed. This needs the owner to follow up with ai-powered.com support (`hello@ai-powered.com`) or complete the claim after a website field is accepted.
- GitHub `agenticim/agentim-plugin` and `agenticim/agent-mail-plugin` metadata already use 58/18 tools, `https://agtim.io` / `https://mail.agtim.io`, and correct topics — verified, no change needed.

Not completed / next owner step:

- After this branch deploys, verify the three integration guide URLs, `https://agtim.io/templates/n8n-agents-im-mcp-starter.json`, `https://agtim.io/templates/langchain_agents_im.py`, `https://agtim.io/.well-known/ai-catalog.json` and `https://mail.agtim.io/.well-known/ai-catalog.json` return 200, and that the AI Catalog entry URLs (the MCP server cards) are still live. `scripts/indexnow.py` should be run after deploy so the new URLs are submitted.
- Submit the AI Catalog discovery files and MCP server cards to catalogs and directories that consume them — PulseMCP's listing requires the AI Catalog files — and request listing/refresh for the n8n, Dify and LangChain guides from relevant ecosystem directories. Record each submission and confirmation date; do not mark a directory as listed until it confirms.
- Bing Webmaster Tools sign-in + verification + sitemap submission. IndexNow submission is scripted and should be run after this branch deploys (`python3 scripts/indexnow.py`) so the key files are live.
- Re-run URL Inspection request for the two quota-limited mail legal pages after the daily quota resets (sitemap discovery already covers them).
- ai-powered.com correction above.
- Confirm Cloudflare Web Analytics starts reporting page views after deploy (no data until the beacon is live on the DNS-only hosts).

## 7. Verification

Repo-local checks (exact outputs recorded in the task record / PR):

- `npm --prefix web run lint`, `npm --prefix web run test:run`, `npm --prefix web run build`;
- `npm --prefix mail-web run lint`, `npm --prefix mail-web run test:run`, `npm --prefix mail-web run build`;
- `bash scripts/verify/verify-deploy-static.sh` (includes new beacon / canonical / sitemap / markdown-rule assertions);
- `git diff --check`; JSON-LD parse, sitemap/link audit and local nginx `nginx -t` and content-type checks;
- Issue #867: web lint/test/build, `bash scripts/verify/verify-deploy-static.sh`, JSON-LD and sitemap parse checks, AI Catalog JSON parse checks, `python3 -m py_compile` for the starter, and `git diff --check` (exact results recorded in the PR); after deploy, the live URL checks above.
- after deploy: live checks for `/skill.md` and `/mcp-email.md` content types, beacon presence, guide pages, new sitemap URLs, `https://agtim.io/<key>.txt` + `https://mail.agtim.io/<key>.txt`, then `python3 scripts/indexnow.py` and verify API responses.

## 8. Rollback

Revert the single commit on this branch. Static frontend content, guides, templates, AI Catalog files and nginx config only; no migrations, secrets, backend, API, database or DNS changes. Cloudflare Web Analytics sites and GSC/DNS verification records are external and can be left or removed in their dashboards. The Cloudflare Domain Connect TXT record should be kept while the GSC property is used.
