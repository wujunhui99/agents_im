# Shared login SSO between agtim.io and mail.agtim.io (issue #730)

## Outcome

`agtim.io` and `mail.agtim.io` share one browser login session. Signing in on
either origin signs the other in automatically (on load, on focus/visibility,
or within the 30-second poll), and logging out on either origin signs both out.
`mail-web` keeps email-verification-code login, supports Google and GitHub, and
links to `agtim.io` for Passkey login; password login/register/reset UI and API
calls are removed from `mail-web`. Registration and password policy remain
owned by the main web / issue #729 and are unchanged here.

## Mechanism

The existing human JWT session cookie `agents_im_session` becomes a shared
site cookie when `SSO_COOKIE_DOMAIN` is set (`agtim.io` in production;
normalized from `.agtim.io`). Attributes stay fixed:

- `HttpOnly` (JavaScript can never read the token),
- `Secure`,
- `SameSite=Lax`,
- `Path=/`,
- `Domain=agtim.io` only when `SSO_COOKIE_DOMAIN` is configured; otherwise the
  cookie remains host-only (local dev, UAT on `uat.agtim.xyz`).

Alongside it, a non-secret JavaScript-readable marker cookie `agents_im_sso=1`
uses the same Domain/Path/Secure/SameSite attributes. SPAs only probe the
shared session or look for cross-origin logout while this marker exists, which
also keeps unit tests and non-SSO local deployments from issuing extra
requests. When a shared-domain login is written, the legacy host-only
`agents_im_session` cookie is expired in the same response so the browser can
never hold two tokens with the same name.

Two cookie-backed endpoints on api-gateway complete the contract:

| Method | Path | Auth | Behavior |
| --- | --- | --- | --- |
| `GET` | `/auth/session` | public (cookie or explicit Bearer session token is the credential) | Validates the JWT signature + active Redis jti session + human account type, hydrates the profile through auth, and returns the same `data` shape as `/auth/login` including the token and `expires_at`. With the cookie path, missing/invalid cookies answer 401 and clear the shared cookies. An explicit `Authorization: Bearer <session token>` takes precedence and, when valid, writes the shared session + hint cookies so a browser with a localStorage-only session can repair its shared cookie. |
| `POST` | `/auth/logout` | public + same-origin guard | Reads the Bearer token or shared cookie, overwrites the active `(user, device)` jti with a random revoked value (only if the presented token is the currently active one), and clears both shared-domain and host-only session/hint cookies only when the request authenticated via the shared cookie or a token from the shared `web` device slot. A console-slot token (device `console`) revokes only its own console session and leaves the shared cookies alone. Idempotent: a missing or already-stale token still answers 200. Cross-origin `Origin` or non-same-origin `Sec-Fetch-Site` is rejected with 403. |

`/auth/session` clears the shared cookies only for authentication-invalid errors
(`apperror` `UNAUTHENTICATED`: invalid/expired token, inactive session, or
non-human session). Transient/config/RPC failures (`SERVICE_UNAVAILABLE`,
`INTERNAL`, 5xx) keep the cookies intact so one failed probe cannot sign both
origins out.

Every human browser login/register/passkey flow on `agtim.io` sends
`device: "web"` (native register/email-code/reviewer/passkey login in `web`,
`mail-web` email-code login, and OAuth exchange server-side). The auth HTTP
handlers write the shared SSO cookie only for that `web` slot. The standalone
admin console uses its own `console` device slot and dedicated storage key, so
admin login never overwrites the shared cookie and console logout never clears
it.

Both SPAs keep their existing Bearer-token BFF calls and localStorage session
shape for compatibility. `agtim.io` uploads the shared SSO state through the
shared `web` device slot; `mail-web` sends `device: "web"` (was `mail-web`) and
the OAuth flow already used `web`. On mount/focus/visibility/30-second poll:

1. marker present -> `GET /auth/session`; 200 adopts the returned token/profile
   (without the post-login passkey prompt or navigation), 401 clears the local
   session when one exists, network/5xx errors keep the local session;
2. marker absent after having been observed -> local session is cleared (logout
   on the other origin);
3. logout in either SPA clears local state immediately and posts
   `/auth/logout` with the current Bearer token so the server-side jti and both
   browser origins lose the session. API calls with the revoked token return
   401 and clear that SPA anyway.

Auth-failure handling and sync races:

- An API/WebSocket auth failure only clears the local session when the failed
  request's token exactly matches the current session token. The comparison is
  strict even for a null/tokenless failed token, so a late 401 from before a
  newer login cannot clear that newer session. Console auth failure uses the
  same token-aware guard.
- When the `agents_im_sso` hint is present, a matching auth failure triggers a
  `/auth/session` resync and only clears the local session if that probe also
  fails with 401.
- Both SPAs keep a monotonic auth epoch bumped on local login/logout, session
  adoption and storage sync. Shared-session probes capture the epoch (and the
  requesting token) before the request and ignore stale 200 adoptions and
  stale 401 clears when the generation changed meanwhile.
- `mail-web` resets the logout SSO suppression in `finally` (and shows a
  notice when the revoke request fails), so a failed logout never leaves SSO
  sync disabled until reload.

The server-side jti overwrite means all existing JWT/session protections still
apply on HTTP and WebSocket; the positive session cache may accept a revoked
jti for up to its configured 2 s (capped 3 s) window.

When `/login?return_to=/oauth/authorize...` already has a localStorage session,
the SPA calls `GET /auth/session` with that token before navigating back to
`/oauth/authorize`. It only returns when the shared-session hint cookie is
present after the sync; if the sync fails or the browser refuses the cookie, it
renders the normal login form instead of bouncing between `/login` and
`/oauth/authorize`. This prevents the redirect loop previously shown as a stuck
loading page.

`GET /auth/session` and `POST /auth/logout` are routed through the existing
gateway route table in both `deploy/k8s/routes.yaml` and
`deploy/k8s/etc/routes.yaml`. `auth.session` and `auth.logout` are registered in
`service/api-gateway/http_routes.go`; `main.go` injects the shared
Authenticator and identity user RPC into the auth service context.

## OAuth for mail.agtim.io

Google and GitHub authorize/callback URLs stay on the existing `agtim.io`
origins. The externally registered values (no new provider console URLs are
required) are:

- Google Authorized redirect URI: `https://agtim.io/auth/google/callback`
- GitHub OAuth App Authorization callback URL: `https://agtim.io/auth/github/callback`

`mail.agtim.io` ingresses `/auth/google/{start,exchange}` and
`/auth/github/{start,exchange}` to the oauth service and
`/auth/{google,github}/complete` to the web SPA (mail-web). OAuth
`start` accepts `return_to=<origin>/`:

- only exact allowlisted origins are accepted: `WebBaseURL` (`https://agtim.io`),
  `MailWebBaseURL` (`https://mail.agtim.io` via `MAIL_WEB_BASE_URL`), configured
  `CompleteURL` origins, and local-dev `ExtraReturnOrigins`;
- the value must be an absolute http(s) origin with no userinfo, path, query or
  fragment; anything else (`https://evil.example`, `//evil.example`,
  `https://mail.agtim.io.evil.example`, `https://mail.agtim.io/path`) is
  rejected at `start` with 400 `INVALID_ARGUMENT` before any state/cookie is set;
- the validated origin is stored server-side in the one-time Redis state
  (Google `LoginState.ReturnOrigin`, GitHub `StateData.ReturnOrigin`). The
  callback builds `<origin>/auth/<provider>/complete` with a fixed path and
  redirects there with the same one-time login code; error redirects also use
  that origin when state was consumed;
- the OAuth state cookie (`agtim_google_state` / `agtim_github_state`) now uses
  `SSO_COOKIE_DOMAIN` too, so a flow started on `mail.agtim.io` is still bound
  to the browser at the `agtim.io` callback. It stays HttpOnly + Secure +
  SameSite=Lax and is single-use via Redis.

The callback and exchange responses now also write the shared
`agents_im_session` + `agents_im_sso` cookies from the freshly issued login
payload (`gatewayauth.SetSessionToken`), so mail-web can render its completion
page, exchange its code on the `mail.agtim.io` origin (ingress -> oauth), and
bootstrap/return to mail-web. Existing web flow continues to exchange on
`agtim.io`.

`mail-web` no longer calls `/auth/login`, `/auth/register`, `/auth/register/email-code`
or password reset endpoints. It keeps `/auth/login/email-code` and
`/auth/login/with-email-code` (through `/api` gateway), adds
`/auth/{google,github}/exchange`, and renders `/auth/{google,github}/complete`
pages plus Google/GitHub/Passkey links on its login page. Passkey login itself
remains on `agtim.io` (shared `PASSKEY_RP_ID=agtim.io`; `PASSKEY_ORIGINS` now
includes `https://mail.agtim.io`). `mail-web` links to
`https://agtim.io/login?return_to=https://mail.agtim.io/`; the main web
`safeReturnTo` now allows exactly the `https://mail.agtim.io/` home page in
addition to same-origin `/oauth/authorize`, so after Passkey (or password/email
code) login the browser returns to mail-web and is already signed in via SSO.

## Configuration

- `deploy/k8s/configmap.yaml` (production): `SSO_COOKIE_DOMAIN: ".agtim.io"`,
  `MAIL_WEB_BASE_URL: "https://mail.agtim.io"`, `PASSKEY_ORIGINS` includes
  `https://mail.agtim.io`.
- `deploy/k8s/uat.yaml`: `api-gateway-uat` and `auth-uat` override
  `SSO_COOKIE_DOMAIN=""` and `MAIL_WEB_BASE_URL=""` because UAT serves
  `uat.agtim.xyz`, not a `.agtim.io` subdomain.
- `etc/oauth.yaml` (local): `MailWebBaseURL: http://127.0.0.1:5174` and
  loopback `ExtraReturnOrigins`; `SSO_COOKIE_DOMAIN` stays empty locally.
- Invalid `SSO_COOKIE_DOMAIN` fails gateway/oauth startup;
  invalid `MailWebBaseURL`/`ExtraReturnOrigins` fail oauth config validation.

## Security properties

- No token ever appears in a URL: OAuth redirects carry only a 60-second
  single-use login code; `/auth/session` returns the token only as a same-origin
  JSON response; the shared cookie remains HttpOnly.
- No open redirect: OAuth `return_to` is an exact-origin allowlist stored in
  server-side state; the completion path is fixed. Main web `return_to` still
  only permits same-origin `/oauth/authorize` plus the exact mail home origin,
  rejecting protocol-relative, userinfo, path, query and suffix tricks.
- CSRF: cookies are SameSite=Lax; `/auth/logout` is POST-only and additionally
  checks same-origin `Origin`/`Sec-Fetch-Site`; `/auth/session` is read-only.
- Logout only revokes the currently active token's jti, so a stale token cannot
  sign out a newer login; the revocation reaches HTTP and WebSocket checks.
- `mail.agtim.io` password UI/API calls are gone; backend password endpoints are
  untouched here and remain owned by #729. The #728 own-mail-domain registration
  policy is untouched; OAuth account creation continues through the shared
  `resolveSocialAccount` path.

## Limitations / follow-ups

- A pre-SSO localStorage session without the marker cookie is left alone rather
  than force-logging users out after deploy; those sessions become SSO once the
  user signs in again or expires.
- Cross-origin logout propagation to an already-open tab is event/poll based
  (focus/visibility/30 s), not a live push channel; any authenticated API call
  with the revoked jti fails immediately with 401.
- Live browser E2E across the two real domains is not run in this branch and
  must be checked after deploy/infra apply.
