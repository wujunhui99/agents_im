# Agents IM Admin Console — console.agtim.io

Standalone Vite + React 19 + TypeScript administrator SPA located in `console-web/`.
It is served at `https://console.agtim.io/` by the shared `web` image (nginx host routing,
`/usr/share/nginx/console`). It does not import or reuse the main `web/` SPA or its admin mode.

## Quick start

```bash
cd console-web
npm ci
npm run dev        # http://localhost:5175, /api proxied to http://127.0.0.1:8080
npm run lint
npm run test:run
npm run build      # dist/ with SPA entry index.html
```

### Environment

| Variable | Default | Description |
| --- | --- | --- |
| `VITE_API_BASE_URL` | `/api` | Same-origin browser API prefix (stripped by the `strip-api` ingress middleware). |
| `CONSOLE_DEV_PROXY_TARGET` | `http://127.0.0.1:8080` | Local dev proxy target for `/api`. |

## Authentication and session

- Administrator email + password: `POST /api/auth/login/admin-password` (the default
  sign-in method). The password credential is configured server-side by
  `ADMIN_BOOTSTRAP_PASSWORD` and rotated by updating that secret and restarting
  api-gateway.
- Email verification code remains available as a fallback: `POST /api/auth/login/email-code`
  then `POST /api/auth/login/with-email-code`. There is no Google/GitHub sign-in,
  passkey, or registration in this app.
- The login response must report `account_type === "admin"`; non-admin accounts are
  rejected with a clear message and their token is revoked without being stored.
- The console has its own login page and token storage key `agents_im.console.auth.v1`.
  It never reads the main-web `agents_im.auth.v1` key and never auto-adopts the shared
  `.agtim.io` HttpOnly SSO cookie via `/auth/session`; an explicit console login is required.
- Logout clears the console session and calls `POST /api/auth/logout` to revoke the token.

## Pages

| View | Path (console origin) |
| --- | --- |
| Dashboard (human totals + daily new human users, 7/14/30-day chart) | `/` (and `/admin`) |
| Conversation inspector | `/admin/conversation` (dashboard nav) |
| Users browser / test account | `/admin/users` (nav) |
| Agent Mail | `/admin/mail` or `/mail` |
| Feedback | `/admin/feedback` or `/feedback` |
| ConfigMaps / Secrets viewer | `/admin/config` or `/config` |

The dashboard counts humans only (`account_type <> 2`): Agent accounts belong to
their human owner and are not counted separately. Its daily new-user chart uses
Asia/Shanghai calendar days, receives the last 30 zero-filled days from
`GET /admin/dashboard` as `dailyNewHumanUsers`, and switches between 7/14/30 days
client-side.

The Users browser filters by account type: `GET /api/admin/users?query=&limit=20&accountType=user`
(`accountType` omitted = all types; options `user` / `agent` / `admin` / `test`).
The filter is applied server-side in user-rpc `SearchAccounts` before the limit, so
selecting `user` lists only human `user` accounts instead of filtering the loaded page
client-side. Changing the Type select re-runs the current search immediately.

Admin API modules live under `src/api/` (`admin.ts`, `agents.ts` mail calls, `media.ts`
attachment URLs) and are wired to the console session token. Existing AdminConsole behavior
and tests were moved from `web/` to this app (issue #749).

The Agent Mail view reads mail inside the console (issue #787): clicking a mailbox row lists
`GET /api/mail/agents/{agent_id}/mailboxes/{mailbox_id}/messages` and clicking a message reads
`GET /api/mail/agents/{agent_id}/mailboxes/{mailbox_id}/messages/{message_id}` with the console
session token. It never links to `mail.agtim.io` (that origin uses a separate login state).
Email HTML renders only through a `sandbox=""` iframe with sanitized markup and CSP.

## Tests

- `src/App.test.tsx`: administrator password/email-code login UI, admin login, non-admin
  rejection, no main-web/shared SSO adoption, explicit console session restore, logout,
  401 expiry.
- `src/pages/AdminConsole.test.tsx`: ported dashboard, conversation inspector, users,
  test-account creation, Agent Mail, feedback, and config viewer coverage.
- `src/api/admin.test.ts`, `src/api/auth.test.ts`, `src/api/agents.test.ts`,
  `src/auth/session.test.ts`: API contract and dedicated session storage.
- `src/utils/sanitize.test.ts`: email HTML sanitization and sandboxed document construction.
- `src/static.test.ts`: static deployment contract (console host served by `console-web`,
  no external `mail.agtim.io` link, no Google/GitHub login code, console OAuth return origin
  removed, main web has no admin route).
