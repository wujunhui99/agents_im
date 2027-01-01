# mailbox

Independent, inbound-only mailbox bounded context. It is a standard Go
`net/http` service backed by PostgreSQL (`pgx/v5`), listens on `:8091` by
default, and owns only the `mail` schema; it reads `public.accounts` and
`public.agent_owners` read-only to resolve mailbox ownership (see "Owner
lookup" below). Inbound mail arrives through a signed Cloudflare Email Worker
webhook. An Agent can own several mailboxes.

Since issue #830 / migration 059 mailboxes belong to **human accounts**:
`mail.mailboxes.owner_account_id`, `quota_subjects.owner_account_id` and
`quota_grants.owner_account_id` store the internal
`public.accounts.account_id` of the human owner. Mail-only MCP
(`https://mail.agtim.io/mcp`) authenticates the human directly with OAuth and
operates on that human's mailboxes without creating or selecting an Agent. A
human without any Agent can claim and use mailboxes. Legacy ownerless Agents
keep their own account id as the owner key; orphan agent ids are mapped
through `mail.owner_aliases` (migration 059).

Free mailboxes follow the human pool: at most 3 free mailboxes total per human
owner, at most one free mailbox on each of `agtsi.xyz`, `agenticim.xyz` and
`agtrsi.xyz`, and no per-owned-Agent free mailbox limit; `agtim.io` and any
mailbox beyond the free pool require purchased capacity.
A human base quantity of at least 3 is stored on first use; migrated owners
preserve the sum of their former per-Agent base quantities when that is
higher. Active payment grants and subscription plan seats (`POST
/internal/owner-plan`) are pooled by owner.
`agtsi.xyz` is an inbound-only claimable suffix like the other domains; there
is no outbound SMTP/sending path. A mailbox can optionally be
assigned to one organization (issue #716); organization members get read-only
visibility through the BFF after the organizations domain verifies membership.
**Sending is deliberately not implemented.**

## Layout

- `main.go` — composition root, configuration, graceful shutdown.
- `internal/config` — environment-only configuration and validation.
- `internal/mailmessage` — pure RFC 822/MIME parser (no storage or HTTP).
- `internal/service` — use cases, validation, quota derivation, grants, cursor
  and ownership rules.
- `internal/store` — PostgreSQL adapter implementing `service.Store`.
- `internal/httpapi` — routing, bearer/owner/grant auth, HMAC verification, JSON
  envelopes.
- `internal/http/mail` — human-authenticated mail BFF under `/c/mailbox/*`;
  routes are declared in embedded `routes.yaml` and served through
  `pkg/domainhttp` (identity claims come from edge-gateway headers).

Validation and state rules live in `internal/service`, not in handlers. The HTTP
adapter is thin and every SQL statement is parameterized and scoped to a
mailbox resolved from the authenticated owner (or from a legacy Agent subject
resolved to its owner).

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `MAILBOX_ADDR` | `:8091` | HTTP listen address. |
| `DATABASE_URL` | required | PostgreSQL DSN, passed to pgx. Never logged. |
| `MAILBOX_DOMAIN` | `agtim.xyz` | Legacy/default mailbox domain. Lowercased; one trailing root dot is stripped. |
| `MAILBOX_ALLOWED_DOMAINS` | unset → only `MAILBOX_DOMAIN` | Optional CSV of domains allowed for **new** claims. Each entry is lowercased, trailing root dot stripped and validated; duplicates and empty CSV segments are ignored. |
| `MAILBOX_DEFAULT_DOMAIN` | unset → `MAILBOX_DOMAIN` | Domain used when a claim omits `domain`. Must be in the allowed list. |
| `MAILBOX_FREE_QUOTA` | `3` | Free mailbox base for legacy ownerless Agents, fixed into their `quota_subjects` row on first claim/grant. Human-owned mailboxes use the human pool: base quantity at least 3 (migrated owners may keep a higher sum), at most 3 free mailboxes total with no per-owned-Agent free limit and one free mailbox per free suffix; `agtim.io` is always paid. Positive integer. |
| `MAILBOX_INTERNAL_TOKEN` | required | Bearer token for Agent-scoped internal APIs. Never logged. |
| `MAILBOX_INBOUND_SECRET` | required | HMAC-SHA256 secret for `/internal/inbound`. Never logged. |
| `MAILBOX_GRANT_TOKEN` | required | Separate bearer token for `POST /internal/grants` and `POST /internal/owner-plan`. Must be distinct from `MAILBOX_INTERNAL_TOKEN`. Never logged. |
| `MAILBOX_MAX_RAW_BYTES` | `10485760` (10 MiB) | Maximum raw MIME request body. |
| `IDENTITY_RPC_ENDPOINT` | `127.0.0.1:9090` | auth endpoint used by `/c/mailbox` BFF handlers (`user.v1.User` and `agentownersv1.AgentOwners`). Non-blocking client; outages surface as 503. |
| `SOCIAL_RPC_ENDPOINT` | `127.0.0.1:9092` | social RPC endpoint used by `/c/mailbox` organization BFF handlers (`organizationsclient.Organizations`). Non-blocking client; outages surface as 503. |
| `MAILBOX_URL` | `http://mailbox:8091` | Internal mailbox HTTP base URL called by the `/c/mailbox` BFF. Must point at a reachable mailbox `/internal/*` endpoint (local runs can set `http://127.0.0.1:8091`). |
| `MAILPAY_URL` | `http://payment:8788` | Payment service internal base URL used by the `/c/mailbox` plans/orders BFF (`/internal/mailpay/catalog`, `/internal/mailpay/orders*`). |
| `MAILPAY_INTERNAL_TOKEN` | unset → 503 | Bearer token for payment internal API calls from the BFF. Never logged. |

There is no config file. Missing required variables, an invalid domain, a
default domain outside the allowed list, a reused grant/internal token, or an
invalid free quota/raw limit fail startup and name the offending variable
without echoing secret values. The connection pool is bounded (max 10, min 2
connections). The database must have migrations `044_mailbox.sql`,
`045_mailboxes_quota.sql`, `047_mailbox_organizations.sql`,
`048_mailbox_free_quota_three.sql`, `049_agent_ownership.sql`,
`051_mailbox_user_free_pool.sql`, `053_mailbox_admin_reserved_exception.sql`,
`056_mailbox_owner_plan.sql` and `059_mail_human_owner.sql` applied; the service does not run migrations
itself. If migrations run as a different role from the service, grant the runtime role
`USAGE` on schema `mail` and `SELECT`/`INSERT`/`UPDATE` on `mailboxes`,
`mail_messages`, `quota_subjects`, `quota_grants` and
`owner_plan_entitlements`, plus read-only
`USAGE` on schema `public` and `SELECT` on `public.accounts`,
`public.agent_owners`, `public.organizations` and
`public.organization_members` (migration-time mapping) and on
`mail.owner_aliases` for legacy owner resolution. Missing read access to those
identity tables fails claims/grants visibly (no fallback to the legacy rule).

Example production-style domain configuration:

```sh
MAILBOX_DOMAIN=agtim.xyz
MAILBOX_ALLOWED_DOMAINS=agtim.io,agenticim.xyz,agtrsi.xyz,agtsi.xyz
MAILBOX_DEFAULT_DOMAIN=agtim.io
MAILBOX_FREE_QUOTA=3
```

Legacy `@agtim.xyz` addresses remain deliverable, and an existing same-Agent
address stays idempotently re-claimable even after the domain is removed from
the allowed list. Inbound delivery never checks the allowed list (it resolves
the exact full address in the database), so removing a domain from the allowed
list stops new claims without dropping mail for existing addresses.

## Owner lookup

The mailbox service is the single quota authority for both the full MCP
gateway at `https://agtim.io/mcp` and the dedicated Agent Mail MCP endpoint at
`https://mail.agtim.io/mcp`; no entry point may bypass it. The BFF passes the
logged-in human's public `hum_...` id in `X-Mail-Owner-ID`; mail-only MCP
uses the human OAuth token subject; full MCP / Agent REST pass an Agent subject.
`ResolveMailOwner` resolves a `hum_` subject to that human's internal
`accounts.account_id` (rejecting non-human accounts), an `agt_` subject to its
human owner via `agent_owners` when one exists, and otherwise falls back to the
Agent's own internal id or `mail.owner_aliases` (for orphan ids). The mailbox
tables store the resulting internal owner id. A claim transaction takes a
transaction-scoped advisory lock keyed by the owner account id, so concurrent
claims for one owner are serialized while unrelated owners are not.

## Business rules

- **Human mailbox pool (issue #830):** a human owner gets at most **3 free
  mailboxes total**, one free mailbox per free suffix (`agtsi.xyz`,
  `agenticim.xyz`, `agtrsi.xyz`), with no per-owned-Agent free mailbox limit.
  `agtim.io` and duplicate same-suffix mailboxes require purchased capacity. The owner's free base quantity is at
  least 3; migration 059 preserves a larger sum of migrated per-Agent base
  quantities for grandfathered owners. Active payment grants and owner-plan
  seats are pooled by the human owner. "Mailbox" means the Agent Mail address
  (`prefix@domain`), not an Agent account login email. Claiming remains manual;
  the service does not auto-provision a mailbox.
- **Legacy ownerless Agents:** Agents without an `agent_owners` row keep the
  legacy per-Agent rule: base free quota `MAILBOX_FREE_QUOTA` (default 3), one
  free mailbox per free suffix up to the base, `agtim.io` paid-only, duplicate
  same-suffix mailboxes paid. They are addressed by their own agent public id.
- **Paid capacity stays per Agent.** Grants are generic time-bounded capacity
  owned by one Agent, not bound to a suffix: one Agent may have several
  mailboxes if paid, and a grant can cover `agtim.io`, duplicate same-suffix
  mailboxes, or any extra mailbox. Existing free/paid grant semantics are
  unchanged. The default behaviour does **not** create a mailbox; it only
  provisions free eligibility.
- **Grandfathering and migration:** migration `048_mailbox_free_quota_three.sql`
  upgraded existing `quota_subjects` rows frozen at the historical base 2 to 3.
  Migration `051_mailbox_user_free_pool.sql` adds
  `mail.mailboxes.is_free` and backfills existing rows deterministically: for
  each Agent, the oldest mailbox on each free-eligible suffix (capped by that
  Agent's stored `base_quantity`, fallback 3) is marked free; all other
  existing rows are marked paid. Existing mailboxes (including `agtim.io`,
  legacy-domain, duplicate same-suffix or multi-free-suffix mailboxes) are
  never deleted, rewritten or downgraded, and existing `quota_subjects` rows
  keep their stored `base_quantity` (for example 3). Their derived status
  still follows the retention order against `service_capacity = base_quantity +
  active grants`, so previously active mailboxes stay active. Re-claiming an
  existing address stays idempotent and consumes no capacity. Unused old free
  eligibility does **not** grant new free claims: any new free claim must
  satisfy the owner-level rule (suffix unused by the owner's free mailboxes,
  owner free total < 3); otherwise it requires an unused active purchased
  grant. Grandfathered owned Agents with a stored
  base_quantity above 1 count only mailboxes beyond that stored base against
  purchased grants, preserving their old capacity.
- **Owner plan seats (issue #767).** `mail.owner_plan_entitlements` stores one
  row per human owner (internal `accounts.account_id`, resolved from the public
  `hum_...` id). Effective plan seats count only while `status = active` and
  `starts_at <= now < expires_at`. Per owned Agent, the first
  `base_quantity + active Agent grants` mailboxes (primary first, then
  `created_at, id`) stay active; all remaining overflow mailboxes across the
  owner's owned Agents are sorted globally by `(created_at, id)` and the first
  N = effective plan seats are active, the rest `read_only`. With no effective
  plan (no row, `revoked`, `expired`, future `starts_at`, or 0 seats) behavior
  is identical to the per-Agent rules above. At claim time, existing free-pool
  rules are unchanged; a paid claim uses unused active Agent grants first, and
  otherwise is allowed as `is_free = false` while the owner has a remaining
  plan seat (`total owner mailboxes < sum of every owned Agent's dedicated
  capacity + effective plan seats`). Plan seats never modify or delete mailbox
  or message rows.
- All claimable domains, including `agtsi.xyz`, are inbound-only for receiving
  mail; there is no outbound SMTP or send API.
- An Agent may own several mailboxes. Full addresses (`prefix@domain`) are
  globally unique; the same prefix on different domains is a different address.
- Additional capacity is bought per year and entered through the payment
  service's grant call. Minimum quantity and pricing are validated by the
  payment side; mailbox only accepts a positive integer `quantity`, `starts_at`
  and `expires_at`.
- Multiple grants accumulate. Each grant has its own validity window starting at
  payment success; there is **no** automatic renewal. Capacity counts only for
  non-revoked grants with `starts_at <= now < expires_at`.
- Capacity is derived on every read, never stored as a mutable `used` counter:
  - `service_capacity = base_quantity + active grant quantity`
  - `claim_capacity = service_capacity`
  - `used_quantity` = all mailboxes owned by the Agent (including read-only)
- `available_quantity = max(0, claim_capacity - used)`
  - `over_quota = max(0, used - service_capacity)`
- `available_quantity` is total remaining capacity. Free-pool/suffix
  eligibility is enforced separately at claim time: for a human owner, at most
  one free mailbox per free suffix and at most 3 free mailboxes total apply
  (there is no per-owned-Agent free limit), and `agtim.io` or any mailbox
  beyond that pool requires a purchased slot. Capacity still includes
  grandfathered base slots and active grants.
- Retention order is deterministic: the primary mailbox first, then the rest by
  `(created_at, id)` oldest first. The first `service_capacity` mailboxes are
  `active`; the rest are `read_only`. A read-only mailbox still keeps its
  history, still counts toward `used`, keeps its address reserved and is never
  deleted. Inbound storage still accepts mail for read-only mailboxes so their
  history is preserved, while the API reports them as read-only. When capacity
  returns (a new grant or active plan seats), the retained mailboxes become
  active again.
- Every Agent with mailboxes has exactly one permanent `is_primary` mailbox.
  Existing single mailboxes were backfilled as primary; the first mailbox a new
  Agent claims becomes primary. The primary mailbox cannot be deleted or
  transferred (this version has no delete/transfer/release/unsubscribe/renew/send
  operation at all). When `mailbox_id` is omitted, old APIs continue to operate
  on the primary mailbox.
- Domains of new claims come from `MAILBOX_DEFAULT_DOMAIN` /
  `MAILBOX_ALLOWED_DOMAINS`/`MAILBOX_DOMAIN`. Inbound delivery uses only the
  database lookup by full address, not the current domain allow-list.
- **Organization sharing (issue #716):** a mailbox may optionally belong to
  exactly one organization via `org_id` (public `org_...` id); null means
  owner-only. Assigning a different organization moves the mailbox. Only the
  mailbox owner may assign/remove: in mail-web the human must be the verified
  paired Agent owner, and in MCP/REST the authenticated Agent is the owner.
  The owner must be an active member of the target organization; the BFF
  verifies that through the organizations domain before calling this service.
  Organization members get read-only listing/inbox/message visibility; shared
  message reads are non-mutating (they never set `read_at`) and shared views
  never change mailbox status, quota or owner paths. Removal is owner-only and
  remains available after the owner leaves the organization, so a mailbox can
  never stay shared by accident.

## Authentication

Owner-scoped `/internal/*` routes (everything except `POST /internal/inbound`
and `POST /internal/grants`) require both:

```http
Authorization: Bearer <MAILBOX_INTERNAL_TOKEN>
X-Mail-Owner-ID: hum_... | agt_... | <internal account id>
```

Missing/invalid credentials or an invalid owner id return `401 UNAUTHENTICATED`.
Token comparison is constant-time.

`POST /internal/grants` and `POST /internal/owner-plan` accept **only**
`Authorization: Bearer <MAILBOX_GRANT_TOKEN>`; they do not require or trust
`X-Mail-Owner-ID` (the owner or legacy Agent id is validated from the JSON body).
Internal-token credentials are not accepted there, and the grant token is not
accepted on Agent-scoped routes.

`GET /internal/owner-plan/quota?owner_account_id=hum_...` requires **only**
`Authorization: Bearer <MAILBOX_INTERNAL_TOKEN>` and does **not** require
`X-Mail-Owner-ID`: the BFF calls it for the logged-in human owner rather than
acting as an Agent. A missing or invalid token returns `401 UNAUTHENTICATED`.

Organization-shared read routes under `/internal/organizations/{org_id}/...`
require the internal bearer token but **not** `X-Mail-Owner-ID`: the reader is an
organization member, not necessarily the owning owner. The BFF verifies active
organization membership through the organizations domain before calling them.
The owner assignment/removal routes (`PUT/DELETE
/internal/mailboxes/{id}/organization`) still require `X-Mail-Owner-ID` and are
scoped to that owner's own mailbox.

`/internal/inbound` ignores bearer tokens and is protected only by its request
signature. `/healthz` and `/readyz` need no authentication.

## HTTP API

In addition to the `/internal/*`, `/healthz` and `/readyz` endpoints below, the
service itself serves the public `/c/mailbox/*` human BFF routes from
`internal/http/mail/routes.yaml`. At this layer routes are public; the edge
gateway enforces browser authentication and injects `X-Agents-*` identity
headers that `domainhttp.TrustedIdentity` restores. Routes:

- `GET /c/mailbox/plans` (`mail.get_plans`)
- `POST /c/mailbox/orders` (`mail.create_order`)
- `GET /c/mailbox/orders/:order_id` (`mail.get_order`)
- `GET /c/mailbox/summary` (`mail.get_summary`)
- `POST /c/mailbox/mailboxes` (`mail.claim_mailbox`)
- `GET /c/mailbox/domains` (`mail.list_domains`)
- `GET /c/mailbox/mailboxes/:mailbox_id/messages` (`mail.list_messages`)
- `GET /c/mailbox/mailboxes/:mailbox_id/messages/:message_id` (`mail.get_message`)
- `GET /c/mailbox/organizations/:org_id/mailboxes` (`mail.list_organization_mailboxes`)
- `GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages` (`mail.list_organization_messages`)
- `GET /c/mailbox/organizations/:org_id/mailboxes/:mailbox_id/messages/:message_id` (`mail.get_organization_message`)
- `PUT /c/mailbox/mailboxes/:mailbox_id/organization` (`mail.assign_mailbox_organization`)
- `DELETE /c/mailbox/mailboxes/:mailbox_id/organization` (`mail.remove_mailbox_organization`)

The BFF's own calls to `/internal/*` stay on the existing internal handlers;
routing `/internal/*` never enters the public BFF route table. Missing identity,
social, mailbox or payment configuration/dependencies fail explicitly with 503
rather than degrading to fake success.

API responses are JSON. Timestamps are UTC RFC 3339 (nanosecond precision when
present). Request bodies for normal internal JSON endpoints are limited to 1 MiB.
Errors use:

```json
{"error":{"code":"INVALID_ARGUMENT","message":"limit must be an integer between 1 and 50","field":"limit"}}
```

`field` is omitted when empty. Codes/statuses: `INVALID_ARGUMENT` 400,
`UNAUTHENTICATED` 401, `NOT_FOUND` 404, `ALREADY_EXISTS` 409,
`QUOTA_EXCEEDED` 409, `INTERNAL` 500.

### Common JSON shapes

Mailbox (old fields `address`, `prefix`, `domain`, `created_at` retained):

```json
{
  "id": "11111111-1111-4111-8111-111111111111",
  "address": "x@agtim.io",
  "prefix": "x",
  "domain": "agtim.io",
  "is_primary": true,
  "status": "active",
  "created_at": "2026-01-02T03:04:05.123456789Z"
}
```

`status` is derived per read: `active` or `read_only` (capacity and retention
order above); it is never stored. `org_id` (public `org_...` id) is included
only when the mailbox is assigned to an organization; owner-only mailboxes omit
it.

Quota:

```json
{
  "base_quantity": 3,
  "purchased_quantity": 20,
  "used_quantity": 2,
  "available_quantity": 21,
  "claim_capacity": 23,
  "service_capacity": 23,
  "over_quota": 0,
  "owner_plan_quantity": 12,
  "owner_plan_allocated": 1,
  "grants": [
    {
      "grant_id": "22222222-2222-4222-8222-222222222222",
      "quantity": 20,
      "starts_at": "2026-01-02T03:04:05Z",
      "expires_at": "2027-01-02T03:04:05Z",
      "status": "active"
    }
  ]
}
```

`purchased_quantity` counts active Agent grants with
`starts_at <= now < expires_at` plus owner plan seats allocated to this Agent
(`owner_plan_allocated`); `owner_plan_quantity` is the owner's effective plan
seats (0 when no plan is effective). `grants` lists all grants (active, expired or
revoked) with `status` `active`, `expired` or `revoked`; status is derived (a
revoked grant is reported revoked; a future or ended window is reported expired).
`base_quantity` reports the value stored in `quota_subjects`: a new human owner
gets 3 (the 3-free-mailbox pool, at most one per free suffix and no
per-owned-Agent free limit), while ownerless Agents freeze the configured
legacy `MAILBOX_FREE_QUOTA` (default 3). Existing rows keep their stored value
(for example 3 from migration 048, or a larger migrated sum), and existing
mailboxes are grandfathered and never lose their address or active status
because of the human-pool rule. The per-Agent quota numbers report mailbox
capacity; free-pool eligibility also depends on the owner's other mailboxes
and the per-suffix rule, which is enforced at claim time and reported through
`QUOTA_EXCEEDED`.

### `POST /internal/mailboxes/claim`

Request: `{"prefix":"x","domain":"agtim.io"}` (`domain` optional; omitted uses
`MAILBOX_DEFAULT_DOMAIN`). Prefix validation is unchanged: trimmed, 3–32
characters of lowercase letters, digits, `.`, `_`, `-`; must start and end with
a letter or digit; no `..`; reserved names rejected. A non-empty domain must have
valid domain shape; creating a **new** address in a domain outside the allowed
list returns `INVALID_ARGUMENT` (`field: "domain"`). Re-claiming an existing
same-Agent address remains idempotent even after its domain is removed from the
allowed list.

**Reserved-prefix policy.** The only publicly listed reserved local parts are
Gmail's publicly named reserved usernames: `abuse` and `postmaster`.
Additional internal/system names are reserved as private anti-abuse rules and
are not enumerated publicly. Validation rejects the union of the public and
private sets with `INVALID_ARGUMENT` (`field: "prefix"`, message
`prefix is reserved`), after trimming and the existing lowercase/shape checks.
The database CHECK constraint and the exact operator-provisioned
`admin@agenticim.xyz` exception (migration 053) are unchanged.

Semantics:

- Same Agent + same full address: idempotent, returns the original mailbox
  (original id/created_at/is_primary/status) without consuming capacity, even at
  capacity or when the mailbox is read-only.
- Same full address owned by another Agent: `409 ALREADY_EXISTS` with
  `field: "prefix"` (checked before this Agent's capacity).
- Free-slot rules for a new address:
  - **Human-owned mailbox:** a free mailbox is allowed only when the requested
    suffix is free-eligible (`agtsi.xyz`, `agenticim.xyz`, `agtrsi.xyz`), no
    mailbox of the same owner has a free mailbox on that suffix, the owner has
    fewer than 3 free mailboxes total, and `used < claim_capacity`; there is no
    per-owned-Agent free mailbox limit. Any other new address (`agtim.io`, a
    duplicate suffix across the owner, or a 4th free claim) needs an unused
    active purchased slot.
  - **Ownerless Agent (legacy):** the first mailbox on an unused free-eligible
    suffix while the Agent has fewer than `base_quantity` free slots used is
    allowed without purchased capacity as long as `used < claim_capacity`.
    Any other new address needs an unused active purchased slot.
- New address denied by quota: `409 QUOTA_EXCEEDED`. An ineligible suffix or a
  suffix whose free slot is already used by the owner's Agents with no
  purchased capacity returns `field: "domain"` and a message naming the suffix
  (for example, `domain agtim.io is not eligible for the free mailbox quota ...`
  or `the free mailbox quota for agtsi.xyz is already used ...`). An exhausted
  owner free pool or overall capacity exhaustion returns `field: "prefix"`.
- Otherwise creates the mailbox with `is_free = true` (free-pool allocation)
  or `false` (paid). The Agent's `quota_subjects` row is lazily created
  (freezing 3 for a new human owner, `MAILBOX_FREE_QUOTA` for a new ownerless
  Agent) and locked (`SELECT ... FOR UPDATE`); owned Agents additionally take
  a transaction-scoped advisory lock per owner so concurrent claims across the
  owner's Agents cannot exceed the user-level pool or duplicate a free suffix.
  The address unique constraint is the final arbiter across owners.
- The first mailbox for an Agent becomes `is_primary: true`; later ones false.

`200` response:

```json
{"mailbox":{...},"quota":{...}}
```

### `GET /internal/mailbox`

Returns `{"mailbox":<primary>,"quota":<quota>}`. An Agent without a mailbox
returns `404 NOT_FOUND` with message `"mailbox not claimed"`.

### `GET /internal/mailboxes`

Returns `{"mailboxes":[...],"quota":<quota>}` ordered primary first then
`(created_at, id)` oldest first (the same retention order). An Agent without
mailboxes returns `{"mailboxes":[],"quota":{...}}`.

### `GET /internal/quota`

Returns `{"quota":<quota>}`. GET endpoints never create a `quota_subjects` row;
for a new Agent the quota reports the current `MAILBOX_FREE_QUOTA` as its base.

### `GET /internal/domains`

Returns the claimable domains in `MAILBOX_ALLOWED_DOMAINS` order and the default
claim domain:

```json
{"domains":["agtim.io","agenticim.xyz","agtrsi.xyz","agtsi.xyz"],"default_domain":"agtim.io"}
```

The list is configuration-driven; the BFF and MCP/REST adapters read it from the
mailbox service instead of hard-coding suffixes.

### `PUT /internal/mailboxes/{id}/organization`

Owner-only assignment of a mailbox to one organization. Authentication is the
normal internal credentials plus the owning account's `X-Mail-Owner-ID`. Request:
`{"org_id":"org_<22 base62>"}`. The account must own the mailbox (`where
owner_account_id = $1 and id = $2`); unknown/foreign mailboxes return `404 NOT_FOUND`
(`"mailbox not found"`). Invalid ids return `400 INVALID_ARGUMENT` with
`field: "mailbox_id"` or `"org_id"`. Assigning the same organization again is
idempotent; assigning another replaces the single owning organization. Returns
`{"mailbox":{...}}` with the updated `org_id` and derived status. The BFF is
responsible for verifying that the acting owner is an active member of the
organization and for passing the canonical public organization id.

### `DELETE /internal/mailboxes/{id}/organization`

Owner-only removal of the owning organization from a mailbox. Uses the same
internal credentials and `X-Mail-Owner-ID`; scoped to the owning account. Idempotent
when the mailbox is already owner-only. Returns `{"mailbox":{...}}`.

### `GET /internal/organizations/{org_id}/mailboxes`

Returns `{"mailboxes":[...]}` for mailboxes assigned to the organization, in
retention order (primary first, then `created_at, id`). Each mailbox's derived
status is computed from its owning Agent's current quota. An empty result is
`{"mailboxes":[]}`. Membership is verified by the BFF; this service only checks
the organization id shape and filters `org_id = $1`.

### `GET /internal/organizations/{org_id}/mailboxes/{mailbox_id}/messages`

Read-only inbox listing for one mailbox assigned to the organization. Query
parameters, cursor binding, ordering and response shape match
`GET /internal/inbox` (`limit`, `cursor`, `unread_only`, default 20, range
1–50). A mailbox that is unknown, malformed or assigned to another organization
returns `404 NOT_FOUND` (`"mailbox not found"`). Listing never mutates read
state.

### `GET /internal/organizations/{org_id}/mailboxes/{mailbox_id}/messages/{message_id}`

Read-only full message read for one mailbox assigned to the organization. The
mailbox must belong to `org_id` and the message must belong to that mailbox;
all missing/malformed/foreign combinations return `404 NOT_FOUND`
(`"message not found"`). Unlike `GET /internal/messages/{id}`, this does
**not** update `read_at`, so organization members cannot change the owner's
unread state.

### `GET /internal/inbox`

Query parameters: `limit` (default 20, range 1–50), `cursor` (opaque),
`unread_only=true|false` (default false), and optional `mailbox_id` (one of the
calling Agent's mailboxes; default primary). Invalid `limit`/`cursor`/
`unread_only`/`mailbox_id` values return `INVALID_ARGUMENT` with `field` set.
A `mailbox_id` that is unknown or owned by another Agent returns
`404 NOT_FOUND` (`"mailbox not found"`); omitting it with no primary mailbox
returns `404 NOT_FOUND` (`"mailbox not claimed"`).

Newest messages first. The cursor is `base64url("seq:<mail_seq>")`; the next page
uses `mail_seq < cursor_seq`. Treat it as opaque. It is bound to the selected
mailbox: a cursor whose sequence does not belong to that mailbox is rejected as
`INVALID_ARGUMENT` (`field: "cursor"`), so a cursor from one mailbox cannot be
used on another. `next_cursor` is non-empty only when an older page may exist.

```json
{
  "messages": [
    {
      "id": "msg_<32 hex UUID>",
      "from": "sender@example.com",
      "from_name": "Sender",
      "to": ["x@agtim.io"],
      "subject": "hello",
      "snippet": "message preview",
      "received_at": "2026-01-02T03:04:05.123456789Z",
      "is_read": false,
      "has_attachments": true
    }
  ],
  "next_cursor": ""
}
```

### `GET /internal/messages/{id}`

`id` is the `msg_...` value from the inbox. Optional query `mailbox_id` selects
one of the Agent's mailboxes; omitted means primary. When given, it must belong
to the Agent and the message must belong to that mailbox. Unknown, malformed,
foreign mailbox and other-mailbox ids all return the same `404 NOT_FOUND`
(`"message not found"`), so foreign ids cannot be probed.

Reading atomically marks the message read (`read_at` set once if it was null) and
returns the full message. Reading an already-read message succeeds and leaves
`read_at` unchanged.

```json
{
  "message": {
    "id": "msg_<32 hex UUID>",
    "from": "sender@example.com",
    "from_name": "Sender",
    "to": ["x@agtim.io"],
    "cc": [],
    "subject": "hello",
    "text_body": "message text",
    "html_body": "<p>message html</p>",
    "received_at": "2026-01-02T03:04:05.123456789Z",
    "is_read": true,
    "attachments": [{"filename":"report.pdf","content_type":"application/pdf","size":123}]
  }
}
```

Message ids are generated from PostgreSQL `gen_random_uuid()` and are not
guessable. Attachment entries are metadata only; bytes remain in the raw MIME.

### `POST /internal/grants`

Authentication: `Authorization: Bearer <MAILBOX_GRANT_TOKEN>` only (see
Authentication). This endpoint records paid capacity; it does not validate
price, payment status or minimum quantity — the payment service owns those.

Request:

```json
{
  "agent_id": "agt_...",
  "quantity": 20,
  "source": "mailpay",
  "order_id": "mord_...",
  "order_line_id": "line_1",
  "buyer_account_id": "hum_...",
  "starts_at": "2026-01-02T03:04:05Z",
  "expires_at": "2027-01-02T03:04:05Z",
  "idempotency_key": "waffo:evt_..."
}
```

Validation (`INVALID_ARGUMENT` with `field`): `agent_id` has the `agt_` shape;
`quantity` is a positive integer; `source`, `order_id`, `order_line_id`,
`idempotency_key` are non-empty after trimming; `buyer_account_id` is optional
but when present must have the `hum_` shape; `starts_at`/`expires_at` are valid
RFC 3339 timestamps and `expires_at > starts_at`. A missing `quota_subjects` row
is created lazily with the current free quota.

Idempotency/conflicts:

- Retrying the same `idempotency_key` with the same payload returns the original
  grant and the current quota without stacking capacity.
- Reusing the same `idempotency_key` with a different payload returns
  `409 ALREADY_EXISTS` (`field: "idempotency_key"`).
- Reusing the same `(source, order_id, order_line_id)` under a new key returns
  `409 ALREADY_EXISTS` (`field: "order_line_id"`).
- Database unique constraints on `idempotency_key` and
  `(source, order_id, order_line_id)` are the final arbiter; conflicts never add
  a second grant.

`200` response: `{"grant":{...},"quota":<quota>}`. The grant object includes
`grant_id`, `agent_id`, `quantity`, `source`, `order_id`, `order_line_id`,
optional `buyer_account_id`, `starts_at`, `expires_at`, derived `status`
(`active`/`expired`/`revoked`), optional `reason`, `idempotency_key` and
`created_at`.

### `POST /internal/owner-plan`

Authentication: `Authorization: Bearer <MAILBOX_GRANT_TOKEN>` only (see
Authentication). This endpoint records the mailbox-seat entitlement written by
`service/subscription`; it does not validate plan tiers/prices or payment
status.

Request (unknown JSON fields, trailing data and malformed JSON are rejected
with `400 INVALID_ARGUMENT`):

```json
{
  "owner_account_id": "hum_...",
  "subscription_id": "sub_...",
  "mailbox_seats": 12,
  "status": "active",
  "starts_at": "2026-01-02T03:04:05Z",
  "expires_at": "2027-01-02T03:04:05Z",
  "idempotency_key": "subscription:evt_..."
}
```

Validation (`INVALID_ARGUMENT` with `field`): `owner_account_id` has the `hum_`
shape and resolves through `public.accounts.public_id` to a non-Agent account
(`account_type <> 2`); an unknown owner returns `404 NOT_FOUND`.
`subscription_id` and `idempotency_key` are non-empty after trimming;
`mailbox_seats` is required and must be an integer in `0..100000`; `status` is
`active` or `revoked`; `starts_at`/`expires_at` are valid RFC 3339 timestamps
with `expires_at > starts_at`.

Idempotency/conflicts: retrying the same `idempotency_key` with the same owner
and payload returns the stored entitlement without changing it; reusing the
same key with a different owner or payload returns `409 ALREADY_EXISTS`
(`field: "idempotency_key"`). A new key upserts the single row for that owner
(one active subscription per human owner). The unique constraint on
`idempotency_key` is the final arbiter.

`200` response: `{"entitlement":{...}}` with `owner_account_id` (public hum_...),
`subscription_id`, `mailbox_seats`, `status`, `starts_at`, `expires_at`,
`idempotency_key` and `updated_at`.

### `GET /internal/owner-plan/quota`

Query: `owner_account_id=hum_...` (required; invalid/missing returns
`400 INVALID_ARGUMENT` with `field: "owner_account_id"`; unknown owner returns
`404 NOT_FOUND`). Authentication: `Bearer MAILBOX_INTERNAL_TOKEN`, no
`X-Mail-Owner-ID`.

Returns exactly:

```json
{
  "owner_account_id": "hum_...",
  "plan": {"seats": 12, "status": "active", "expires_at": "2027-01-02T03:04:05Z"},
  "quota": {
    "base_quantity": 3,
    "purchased_quantity": 14,
    "used_quantity": 20,
    "service_capacity": 17,
    "available_quantity": 0,
    "over_quota": 3
  }
}
```

`plan.seats` is the effective plan seat count (0 unless `status = active` and
`now` is within `[starts_at, expires_at)`); `plan.status` is `active`,
`revoked`, `pending` (future `starts_at`), `expired` (outside the window) or
`none` when the owner has no row (`expires_at` is then `""`). `base_quantity`
is the owner's pooled base capacity (at least 3 for a human owner);
`purchased_quantity` is all active owner grants plus effective plan seats;
`service_capacity` is their sum; `used_quantity` counts every mailbox of the
owner;
`available_quantity = max(0, service_capacity - used_quantity)` and
`over_quota = max(0, used_quantity - service_capacity)`. Mailboxes beyond
`service_capacity` are `read_only`.

### `POST /internal/inbound` (Cloudflare Email Worker webhook)

The request body is the raw RFC 822/MIME byte stream (`Content-Type` may be
`message/rfc822` or `application/octet-stream`; the body is not JSON). Required
headers:

- `X-Mailbox-Timestamp`: Unix seconds as a decimal string. The absolute
  difference from the server clock must be at most 300 seconds.
- `X-Mailbox-Signature`: hexadecimal HMAC-SHA256 over
  `strings.TrimSpace(timestamp) + "." + rawBody` using
  `MAILBOX_INBOUND_SECRET`.

The signature is calculated and compared over the **original raw body bytes**,
never over a parsed or re-serialized message. Comparison is constant-time.

Responses:

- `202` `{"accepted":true,"delivered":N,"ignored":M}` — accepted for processing.
  `delivered` counts mailboxes that received a copy; `ignored` counts unique
  recipient addresses that were unresolved (unknown, external/unclaimed).
  Addresses are not returned (and are not logged by the service).
- `401 UNAUTHENTICATED` — missing, malformed, expired or wrong signature.
- `413` — raw body exceeds `MAILBOX_MAX_RAW_BYTES`.
- `400 INVALID_ARGUMENT` — empty body or unreadable top-level headers.

Recipients come only from the `To` and `Cc` headers. Local parts and domains are
lowercased; duplicates across both headers are deduplicated. Each unique address
is resolved by its exact full address in `mail.mailboxes` — the current
allowed-domain list is **not** consulted, so a disabled domain still receives
mail for existing addresses. Missing/unknown addresses are ignored. For an
existing mailbox, delivery happens regardless of derived status; a `read_only`
mailbox still stores the message so its history is preserved. One raw
message may create one row per resolved recipient mailbox (each with its own id,
`mail_seq` and read state). A malformed body still gets stored if the top-level
headers are readable. The original raw MIME is always stored; parsed fields are
best-effort.

#### Worker signing example

`rawBody` must be the exact raw RFC 822 bytes received by the Worker:

```js
async function deliverInbound(env, rawBody) {
  const timestamp = Math.floor(Date.now() / 1000).toString();
  const body = rawBody instanceof Uint8Array ? rawBody : new Uint8Array(rawBody);
  const prefix = new TextEncoder().encode(timestamp + ".");
  const signed = new Uint8Array(prefix.length + body.length);
  signed.set(prefix, 0);
  signed.set(body, prefix.length);

  const key = await crypto.subtle.importKey(
    "raw",
    new TextEncoder().encode(env.MAILBOX_INBOUND_SECRET),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const mac = new Uint8Array(await crypto.subtle.sign("HMAC", key, signed));
  const signature = Array.from(mac, (b) => b.toString(16).padStart(2, "0")).join("");

  return fetch(`${env.MAILBOX_URL}/internal/inbound`, {
    method: "POST",
    headers: {
      "Content-Type": "message/rfc822",
      "X-Mailbox-Timestamp": timestamp,
      "X-Mailbox-Signature": signature,
    },
    body,
  });
}
```

### Health and unsupported send

- `GET /healthz` — `200`, liveness JSON; no auth.
- `GET /readyz` — pings PostgreSQL and returns `200` when ready, otherwise `503`;
  no auth.
- `POST /internal/messages/send` — authenticated with the normal internal
  credentials, then returns `501` with `error.code = "NOT_IMPLEMENTED"`. It never
  reports success.

## Data model

Migration [`db/migrations/044_mailbox.sql`](../../db/migrations/044_mailbox.sql)
creates schema `mail` and the original one-mailbox/messages tables. Migration
[`db/migrations/045_mailboxes_quota.sql`](../../db/migrations/045_mailboxes_quota.sql)
adds multi-mailbox and quota; both are safe to re-run (`IF NOT EXISTS` and
existence checks throughout) and the migration runner wraps each file in one
transaction.

045 changes:

- `mail.mailboxes`: adds `is_primary boolean not null default false`; backfills
  the single existing mailbox per Agent to primary; creates partial unique index
  `(agent_id) where is_primary`; drops the old `mailboxes_agent_id_unique`;
  creates index `(agent_id, created_at, id)`. Address unique constraint,
  `address = prefix || '@' || domain` and lowercase checks remain, so full
  addresses stay globally unique.
- `mail.quota_subjects`: one row per Agent with `base_quantity` (positive,
  default 2 as introduced by 045, historical), `created_at`, `updated_at`;
  existing Agents with mailboxes were backfilled with base 2 (later upgraded to
  3 by 048). New human-owned quota subjects get base 3 on first claim/grant
  (the human free pool; the 051 column default of 1 is only a fallback); new
  ownerless Agents freeze `MAILBOX_FREE_QUOTA` (default 3). No mutable used
  counter.
- `mail.quota_grants`: per-grant `quantity > 0`, source/order/line, optional
  buyer account, `starts_at`/`expires_at` with `expires_at > starts_at`,
  `revoked_at`, `reason`, unique `idempotency_key`, unique
  `(source, order_id, order_line_id)`, and indexes on
  `(agent_id, starts_at, expires_at)` and `(agent_id, created_at, grant_id)`.
  There are no cross-service foreign keys.
- `mail.mail_messages` is unchanged; its `mailbox_id` FK already supports
  multiple mailboxes.

Migration `047_mailbox_organizations.sql` adds the optional single owning
organization to mailboxes:

- `mail.mailboxes` gains nullable `org_id varchar(32)` with check
  `org_id is null or org_id ~ '^org_[0-9A-Za-z]{22}$'`; no backfill is done, so
  existing mailboxes stay owner-only.
- Partial index `mailboxes_org_id_idx (org_id, created_at, id) where org_id is
  not null` supports organization listings while keeping owner-only mailboxes
  out of the index.
- No cross-service foreign key or new table: the organizations domain owns
  membership and the BFF enforces it; `org_id` is an opaque public id.
- Rollback (after application code stops reading/writing `org_id`):
  `drop index if exists mailboxes_org_id_idx; alter table mail.mailboxes drop
  constraint if exists mailboxes_org_id_shape; alter table mail.mailboxes drop
  column if exists org_id;` Mailbox/message data is not deleted, but
  organization assignments are lost.

Migration `048_mailbox_free_quota_three.sql` raises the default free quota from
2 to 3 for issue #727:

- sets `mail.quota_subjects.base_quantity` column default to 3;
- updates existing `quota_subjects` rows where `base_quantity = 2` to 3
  (conditional, so re-running is a no-op; rows with other values are untouched);
- inserts a base 3 row for mailbox owners missing a `quota_subjects` row with
  `on conflict (agent_id) do nothing`;
- does not update `mail.mailboxes`, `mail.mail_messages` or `mail.quota_grants`,
  so existing mailboxes, messages and grants are preserved and grandfathered;
  previously active mailboxes remain active under the retained capacity.
- Rollback: the previous service binary reads the stored base value and keeps
  working with base 3, so a code-only rollback requires no SQL. To restore the
  old column default explicitly:
  `alter table mail.quota_subjects alter column base_quantity set default 2;`
  Rows already upgraded to 3 cannot be distinguished from rows created after
  048 by value alone; snapshot affected `agent_id` values before applying if you
  need to revert specific rows back to 2 individually.

Migration `051_mailbox_user_free_pool.sql` adds the user-level free pool for
issue #740:

- adds `mail.mailboxes.is_free boolean not null default false` and a partial
  index `mailboxes_free_slots_idx (agent_id, domain) where is_free`;
- inside a one-time `DO` block guarded by the absence of the column, marks
  existing mailboxes deterministically as free (for each Agent, the oldest
  mailbox on each free-eligible suffix up to its stored `base_quantity`,
  fallback 3); all other existing mailboxes stay paid. Existing rows,
  `quota_subjects.base_quantity` values, grants and derived active/read-only
  status are untouched, so grandfathered mailboxes keep their status;
- lowers the `quota_subjects.base_quantity` column default from 3 to 1 (at the
  time owned Agents were frozen at 1; current code explicitly inserts 3 for a
  new human owner via `defaultBaseQuantity` and the legacy
  `MAILBOX_FREE_QUOTA` value for ownerless Agents, so the column default is
  only a fallback);
- rerunning the file is a no-op: once `is_free` exists the one-time block skips
  the backfill, so post-migration paid rows on free suffixes are never
  re-marked free;
- rollback (stop the mailbox service first; no data is deleted):
  `alter table mail.quota_subjects alter column base_quantity set default 3;`
  `drop index if exists mail.mailboxes_free_slots_idx;`
  `alter table mail.mailboxes drop column if exists is_free;`
  Rolling back the column with an upgraded
  service is not safe because it reads/writes `is_free`; an old service binary
  ignores the column but would restore the #727 per-Agent rule, so prefer
  forward-fix.

Migration `053_mailbox_admin_reserved_exception.sql` (issue #743) narrows
`mailboxes_prefix_not_reserved` to allow ONLY the exact operator-provisioned
admin console address `admin@agenticim.xyz` (`prefix=admin`,
`domain=agenticim.xyz`); every other reserved prefix/address stays blocked.
Service-side prefix validation and the global reserved-prefix policy are
unchanged, so this address is not claimable through the normal flow. The
migration drops and re-adds the constraint idempotently and does not insert
any row; the operator provisions the mailbox explicitly. Rollback requires
deleting that mailbox row first, then restoring the 044 check constraint.

Migration `056_mailbox_owner_plan.sql` (issue #767) adds
`mail.owner_plan_entitlements`:

- columns `owner_account_id` (primary key, internal human account id),
  `subscription_id`, `mailbox_seats` (0..100000), `status` (`active`|`revoked`),
  `starts_at`, `expires_at` (`expires_at > starts_at`), unique
  `idempotency_key`, `updated_at`, plus an index on `subscription_id`;
- no cross-service foreign key and no mailbox/message rows are modified; the
  migration uses `create table/index if not exists` and guarded comments, so it
  is safe to re-run;
- rollback (stop the mailbox service first): `drop table if exists
  mail.owner_plan_entitlements;`. Rolling back the service binary while keeping
  the table is safe (the old binary ignores it); rolling back the table while
  the new service runs makes quota/list/claim reads fail visibly rather than
  silently degrading.

Rollback: stop the mailbox service first. Full cleanup is
`drop schema if exists mail cascade;` (destroys mailboxes, messages, quota
subjects and grants). Keeping data requires leaving the new schema/tables in
place and continuing to run a version that understands them: the previous
service does not, and 044's one-mailbox-per-Agent constraint is intentionally not
restored because Agents may already own several mailboxes. A code-only rollback
would require confirming every Agent still has at most one mailbox before
re-adding that constraint. The public schema and other services' tables are
unaffected.

Every query uses fully qualified `mail.*` names. Message queries always include
the selected `mailbox_id` resolved from `X-Mail-Owner-ID`; mailbox lookups use
`owner_account_id` (scoped) or the normalized address (global claim/inbound resolution).

## Tests

```bash
go test ./service/mailbox/... -count=1
```

The default test suite uses in-memory fakes for the store and an injected
clock/secret; **no test connects to a database by default**. Coverage includes
prefix/Agent/domain validation, claim idempotency and capacity/QUOTA_EXCEEDED,
multi-domain claims, multi-mailbox retention ordering and derived read-only/
active/over-quota state, grant accumulation/idempotency/conflicts/expiry and
recovery, lazy frozen free quota, human-owner free pool (at most 3 free
mailboxes total per human owner, one free mailbox per free suffix, no
per-owned-Agent free limit, paid-only `agtim.io`, purchased
duplicate-suffix claims, paid mailbox on a free suffix not consuming the free
slot, grandfathered existing mailboxes and old base 2 responses), ownerless
legacy per-Agent per-suffix allocation, primary-mailbox backward compatibility,
inbox/read mailbox isolation and cursor binding, MIME text/html/attachments/
encoded headers/multiple recipients, HMAC missing/wrong/expired/valid cases,
unclaimed recipient ignoring and read-only mailbox delivery, read isolation and unread marking,
organization mailbox assign/remove owner scoping and idempotency, single-org
moves, organization mailbox status derivation, read-only shared inbox/message
isolation and non-mutating reads, plus HTTP route/auth/shape coverage.
Owner-plan coverage includes 0-seat/no-plan parity, partial plan seats, global
overflow allocation across owned Agents, stacking with Agent grants (grants
used first), expiry/revocation status derivation, owner-level quota, endpoint
auth/validation/idempotency and read-only inbound delivery.

An opt-in PostgreSQL end-to-end test is excluded by the `integration` build tag
and skips unless the dedicated variable is set. Point it only at a disposable
database that has all migrations through 051 applied (including 049
`agent_owners`):

```bash
MAILBOX_TEST_DATABASE_URL='postgres://...' \
  go test -tags=integration ./service/mailbox/internal/store \
    -run 'TestPostgres' -count=1
```

That suite includes the original end-to-end store test, the user-level free
pool claims/concurrency/grandfathering test, and a migration test that
simulates the pre-051 schema inside a transaction, verifies the backfill, and
re-applies migration 051 to prove the rerun changes nothing (all rolled back).

## Known limitations (MVP)

- No send/outbound path, no SMTP/IMAP, no web UI, no SSE/push notifications.
- No deletion, transfer, release, unsubscribe or automatic renewal. The primary
  mailbox is permanent. No mailbox rename/alias/catch-all.
- No webhook retry deduplication: a Cloudflare retry creates another delivered
  copy.
- Organization sharing is single-organization per mailbox and read-only for
  members; there is no per-member sharing toggle, transfer of ownership, or
  member-specific read state. Organization membership checks are performed by
  the BFF (API gateway / MCP gateway) against the organizations domain, not by
  this leaf service.
- Grant prices/minimum quantities/payment-status checks live in the payment
  service; this service trusts `MAILBOX_GRANT_TOKEN` and only stores grants.
- Attachments are metadata-only; raw MIME is the only place their bytes exist.
- HTML bodies are returned as received; clients must sanitize before rendering.
- The service verifies the Worker HMAC only; it does not itself evaluate
  SPF/DKIM/DMARC.
