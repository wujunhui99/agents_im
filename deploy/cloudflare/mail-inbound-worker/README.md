# Cloudflare inbound mail worker

This worker is the Cloudflare Email Routing adapter for agents_im's agent
mailboxes. It does not store mail and is not exposed over HTTP (`workers_dev =
false`).

It forwards the original RFC 822 bytes to:

```text
POST https://agtim.io/internal/inbound
```

with:

```text
X-Mailbox-Timestamp: <unix seconds>
X-Mailbox-Signature: <hex HMAC-SHA256(secret, "<timestamp>." + rawMimeBytes)>
```

The mailbox service rejects signatures that are missing, invalid, or older /
newer than 5 minutes.

## Deploy

```bash
npx wrangler deploy \
  --config deploy/cloudflare/mail-inbound-worker/wrangler.toml

npx wrangler secret put MAILBOX_INBOUND_SECRET \
  --config deploy/cloudflare/mail-inbound-worker/wrangler.toml
```

The same secret must be stored in the Kubernetes `agents-im-secrets` Secret as
`MAILBOX_INBOUND_SECRET`. After the worker exists, enable Email Routing for
every mailbox domain (currently `agtim.io`, `agenticim.xyz`, `agtrsi.xyz` and
`agtsi.xyz`, plus the legacy `agtim.xyz` zone) and point each zone's catch-all rule at
`agents-im-mail-inbound`. The worker is domain-agnostic: it forwards the
original envelope and raw RFC 822 bytes, and the mailbox service resolves the
exact `prefix@domain` address in PostgreSQL.
