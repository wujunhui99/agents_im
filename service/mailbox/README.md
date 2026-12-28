# mailbox

Independent, inbound-only mailbox bounded context for Agents. It is a standard
Go `net/http` service backed by PostgreSQL (`pgx/v5`), listens on `:8091` by
default, and owns only the `mail` schema. Inbound mail arrives through a signed
Cloudflare Email Worker webhook; an Agent claims one address, lists its inbox,
and reads messages. **Sending is deliberately not implemented.**

## Layout

- `main.go` — composition root, configuration, graceful shutdown.
- `internal/config` — environment-only configuration and validation.
- `internal/mailmessage` — pure RFC 822/MIME parser (no storage or HTTP).
- `internal/service` — use cases, validation, cursor and ownership rules.
- `internal/store` — PostgreSQL adapter implementing `service.Store`.
- `internal/httpapi` — routing, bearer/Agent auth, HMAC verification, JSON envelopes.

Validation and state rules live in `internal/service`, not in handlers. The HTTP
adapter is thin and every SQL statement is parameterized and scoped to a
mailbox resolved from the authenticated Agent.

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `MAILBOX_ADDR` | `:8091` | HTTP listen address. |
| `DATABASE_URL` | required | PostgreSQL DSN, passed to pgx. Never logged. |
| `MAILBOX_DOMAIN` | `agtim.xyz` | Lowercased; one trailing root dot is stripped. Addresses are `<prefix>@<domain>`. |
| `MAILBOX_INTERNAL_TOKEN` | required | Bearer token for internal APIs. Never logged. |
| `MAILBOX_INBOUND_SECRET` | required | HMAC-SHA256 secret for `/internal/inbound`. Never logged. |
| `MAILBOX_MAX_RAW_BYTES` | `10485760` (10 MiB) | Maximum raw MIME request body. |

There is no config file. Missing required variables, an invalid domain, or an
invalid raw limit fail startup. Startup logs contain the listen address and
domain only; they never contain tokens, secrets or the DSN. The connection pool
is bounded (max 10, min 2 connections). The database must already have migration
`044_mailbox.sql` applied; the service does not run migrations itself. If
migrations run as a different role from the service, grant the runtime role
`USAGE` on schema `mail` and `SELECT`/`INSERT`/`UPDATE` on its two tables.

## Authentication

All `/internal/*` routes except `POST /internal/inbound` require both:

```http
Authorization: Bearer <MAILBOX_INTERNAL_TOKEN>
X-Agent-ID: agt_...
```

Missing/invalid credentials or an invalid Agent id return `401 UNAUTHENTICATED`.
The token comparison is constant-time. `/internal/inbound` ignores the bearer
token and is protected only by its request signature. `/healthz` and `/readyz`
need no authentication.

## HTTP API

API responses are JSON. Timestamps are UTC RFC 3339 (nanosecond precision when
present). Request bodies for normal internal JSON endpoints are limited to
1 MiB. Errors use:

```json
{"error":{"code":"INVALID_ARGUMENT","message":"limit must be an integer between 1 and 50","field":"limit"}}
```

`field` is omitted when empty. Codes/statuses: `INVALID_ARGUMENT` 400,
`UNAUTHENTICATED` 401, `NOT_FOUND` 404, `ALREADY_EXISTS` 409, `INTERNAL` 500.

### `POST /internal/mailboxes/claim`

Request: `{"prefix":"clink-test"}`. The prefix is trimmed and must be 3–32
characters of lowercase letters, digits, `.`, `_`, `-`; it must start and end
with a letter or digit, must not contain `..`, and cannot be a reserved name
(`admin`, `administrator`, `postmaster`, `abuse`, `noreply`, `no-reply`, `root`,
`support`, `mailer-daemon`, `security`, `hostmaster`, `webmaster`, `www`, `mail`,
`system`, `daemon`).

Each Agent has at most one mailbox. Claiming the same prefix again returns the
original mailbox idempotently (including its original `created_at`). A different
prefix for the same Agent returns `409 ALREADY_EXISTS` with `field: "prefix"`;
an address owned by another Agent also returns `409 ALREADY_EXISTS` with
`field: "prefix"`. Database unique constraints are the final arbiter.

`200` response:

```json
{"mailbox":{"address":"clink-test@agtim.xyz","prefix":"clink-test","domain":"agtim.xyz","created_at":"2026-01-02T03:04:05.123456789Z"}}
```

### `GET /internal/mailbox`

Returns the same `{"mailbox":{...}}` object, or `404 NOT_FOUND` with
`{"error":{"code":"NOT_FOUND","message":"mailbox not claimed"}}`.

### `GET /internal/inbox`

Query parameters: `limit` (default 20, range 1–50), `cursor` (opaque), and
`unread_only=true|false` (default false). Invalid values return
`INVALID_ARGUMENT` with `field` set to `limit`, `cursor`, or `unread_only`.

Newest messages first. The cursor is `base64url("seq:<mail_seq>")`; the next page
uses `mail_seq < cursor_seq`. Treat it as opaque. `next_cursor` is non-empty only
when an older page may exist. Only the calling Agent's mailbox is queried.

```json
{
  "messages": [
    {
      "id": "msg_<32 hex UUID>",
      "from": "sender@example.com",
      "from_name": "Sender",
      "to": ["clink-test@agtim.xyz"],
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

`id` is the `msg_...` value from the inbox. The lookup includes the caller's
`mailbox_id`; unknown, malformed and other-mailbox ids all return the same
`404 NOT_FOUND` (`"message not found"`), so foreign ids cannot be probed.

Reading atomically marks the message read (`read_at` set once if it was null) and
returns the full message. Reading an already-read message succeeds and leaves
`read_at` unchanged.

```json
{
  "message": {
    "id": "msg_<32 hex UUID>",
    "from": "sender@example.com",
    "from_name": "Sender",
    "to": ["clink-test@agtim.xyz"],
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
  recipient addresses that were external or not claimed. Addresses are not
  returned (and are not logged by the service).
- `401 UNAUTHENTICATED` — missing, malformed, expired or wrong signature.
- `413` — raw body exceeds `MAILBOX_MAX_RAW_BYTES`.
- `400 INVALID_ARGUMENT` — empty body or unreadable top-level headers.

Recipients come only from the `To` and `Cc` headers. Local parts and domains are
lowercased; duplicates across both headers are deduplicated. Only addresses in
the configured domain with an existing mailbox receive a copy; domain-external
and unclaimed addresses are ignored. One raw message may create one row per
recipient mailbox (each with its own id, `mail_seq` and read state). A malformed
body still gets stored if the top-level headers are readable. The original raw
MIME is always stored; parsed fields are best-effort.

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
creates schema `mail` and is safe to re-run (`IF NOT EXISTS` throughout). The
migration runner wraps the file in one transaction; rollback is
`drop schema if exists mail cascade;` after stopping the service.

- `mail.mailboxes`: `id uuid` pk, `agent_id` unique, `address` unique, `prefix`,
  `domain`, `created_at timestamptz`. Addresses are stored lowercase
  (`address = lower(address)`), so uniqueness is case-insensitive without
  `citext`. Prefix shape/reserved names and Agent id shape are also CHECKed.
  `agent_id` intentionally has no cross-service foreign key.
- `mail.mail_messages`: `id uuid` pk, `mailbox_id` FK with
  `on delete cascade`, `mail_seq bigserial unique`, `direction` CHECK
  (`inbound`/reserved `outbound`), message headers, from/to/cc, subject,
  text/html/snippet, headers JSON, attachments metadata JSON, `raw_mime bytea`,
  `raw_size_bytes`, `received_at`, `read_at`, `created_at`. The current service
  only inserts `inbound`.
- Indexes: `(mailbox_id, mail_seq desc)` for the inbox cursor and
  `(mailbox_id, read_at)` for read/unread state.

Every query uses fully qualified `mail.*` names. Message queries always include
the `mailbox_id` resolved from `X-Agent-ID`; mailbox lookups use `agent_id` or
the normalized address.

## Tests

```bash
go test ./service/mailbox/... -count=1
go test ./service/mailbox/... ./pkg/...
```

The default test suite uses in-memory fakes for the store and an injected
clock/secret; **no test connects to a database by default**. Coverage
includes prefix/Agent validation, claim idempotency and uniqueness conflicts,
cursor pagination, MIME text/html/attachments/encoded headers/multiple
recipients, HMAC missing/wrong/expired/valid cases, unclaimed-recipient ignoring,
read isolation and unread marking.

An opt-in PostgreSQL end-to-end test is excluded by the `integration` build tag
and skips unless the dedicated variable is set. Point it only at a disposable
database that already has migration 044 applied:

```bash
MAILBOX_TEST_DATABASE_URL='postgres://...' \
  go test -tags=integration ./service/mailbox/internal/store \
    -run TestPostgresStoreEndToEnd -count=1
```

## Known limitations (MVP)

- No send/outbound path, no SMTP/IMAP, no web UI, no SSE/push notifications.
- No webhook retry deduplication: a Cloudflare retry creates another delivered
  copy. No mailbox rename/delete/alias/catch-all.
- Attachments are metadata-only; raw MIME is the only place their bytes exist.
- HTML bodies are returned as received; clients must sanitize before rendering.
- The service verifies the Worker HMAC only; it does not itself evaluate
  SPF/DKIM/DMARC.
