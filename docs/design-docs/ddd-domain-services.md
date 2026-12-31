# DDD domain services and /c + /agent API namespaces

Status: implemented (issue #792, 2027-01-01).

One DDD service owns both its HTTP API adapter and its gRPC adapter in the same
process. The edge gateway only authenticates, rate-limits, logs and proxies
requests. Old `*-rpc` service names, `/api` stripping and root-level domain
APIs are retired.

## Services

| Service | Entrypoint | Ports | Owns |
| --- | --- | --- | --- |
| `auth` | `service/auth` | HTTP 8089 / gRPC 9090 | identity user/auth + OAuth 2.1 + Google/GitHub login + user/auth HTTP BFF |
| `social` | `service/social` | HTTP 8093 / gRPC 9092 | friends, groups, organizations |
| `messages` | `service/messages` | HTTP 8094 / gRPC 9098 | conversations, messages, seq, feedback |
| `resource` | `service/resource` | HTTP 8095 / gRPC 9096 | media objects + legacy mail RPC |
| `admin` | `service/admin` | HTTP 8096 / gRPC 9097 | admin read-only projections + console BFF |
| `credit` | `service/credit` | HTTP 8092 / gRPC 9099 | credit ledger |
| `mailbox` | `service/mailbox` | HTTP 8091 | Agent Mail + human mail BFF |
| `payment` | `service/payment` | HTTP 8788 / gRPC 9095 | mailbox capacity orders, entitlement subscriptions, credit top-ups |
| `api-gateway` | `service/api-gateway` | HTTP 8080 | edge proxy: JWT/jti auth, roles, rate limit, timeout, logs/probes |
| `msg-gateway` | `service/msg-gateway` | HTTP/WS 8084 / gRPC 9101 | WebSocket, presence, push fanout |
| `mcp-gateway` | `service/mcp-gateway` | HTTP 8090 | `/mcp`, Agent Mail REST auth, RFC 9728 metadata |
| `web` | web image | HTTP 80 | web + mail-web + console-web SPAs |

## Public paths

- Customer/browser API: `https://agtim.io/c/<domain>/...`
- Agent REST: `https://agtim.io/agent/<domain>/...`
  - Agent auth: `/agent/auth/*`, `/agent/credentials/*`
  - Agent messages: `/agent/messages/...`
  - Agent Mail REST: `/agent/mailbox/v1/...`
- MCP: `/mcp` (unchanged)
- WebSocket: `/ws` (unchanged)
- OAuth discovery: `/.well-known/oauth-authorization-server` and
  `/.well-known/oauth-protected-resource` (unchanged)
- OAuth protocol endpoints: `/c/auth/oauth/{authorize,token,register,revoke}`
- Human social login: `GET /c/auth/{google,github}/start` returns JSON
  `{authorization_url, expires_at}` and sets a transaction cookie; provider
  redirect URI is the SPA page `/c/auth/{google,github}/complete`; the SPA
  posts `{code,state,error}` to `POST /c/auth/{google,github}/exchange`.
  Provider tokens are not persisted.
- Old `/api`, `/oauth/*`, `/auth/*`, root domain APIs, `/payment-api` and
  `/api/mail/v1` are retired.

## Gateway trust boundary

`api-gateway` validates JWT/jti sessions, role policies and rate limits from
`deploy/k8s/routes.yaml`, strips client-supplied `X-Agents-*` headers, then
reverse-proxies to the domain HTTP service with trusted identity headers.
Domain services restore those headers into the request context with
`pkg/domainhttp.TrustedIdentity`; they do not re-validate JWTs.

Domain services host their own HTTP route tables (embedded YAML) with
`pkg/domainhttp.NewHandler`; `pkg/httproute` is the shared route table
compiler. Do not add business handlers back to `api-gateway`.

## Payment merge

- `service/payment` merges `mailpay`, `subscription`, and the Go rewrite of
  the Node `payment-bff` (credit top-up, Creem/Waffo/Alipay).
- Legacy credit subscription is retired (`/api/payments/subscription` returns
  410); the entitlement subscription plans remain.
- Mailpay/subscription schemas stay separate (`mailpay`, `subscription`);
  top-up tables are added by migration `058_payment_consolidation.sql`.
- Creem/Waffo credentials are namespaced per module
  (`MAILPAY_CREEM_*`, `SUBSCRIPTION_CREEM_*`, top-up bare `CREEM_*`).
- Old payment webhook paths remain service-level aliases; the public canonical
  paths are `/c/payment/webhook/{mailpay,subscription,topup}/...`.
