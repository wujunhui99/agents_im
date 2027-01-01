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

Supporting updates:

- Both sitemaps now list 9 URLs (7 old + 2 guides); `web/public/sitemap.txt` matches; both `llms.txt` files link the guides.
- Existing product/FAQ/pricing/mail pages cross-link the guides.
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
- after deploy: live checks for `/skill.md` and `/mcp-email.md` content types, beacon presence, guide pages, new sitemap URLs, `https://agtim.io/<key>.txt` + `https://mail.agtim.io/<key>.txt`, then `python3 scripts/indexnow.py` and verify API responses.

## 8. Rollback

Revert the single commit on this branch. Static frontend/nginx content only; no migrations, secrets, backend or DNS changes. Cloudflare Web Analytics sites and GSC/DNS verification records are external and can be left or removed in their dashboards. The Cloudflare Domain Connect TXT record should be kept while the GSC property is used.
