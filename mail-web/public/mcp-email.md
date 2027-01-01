# Agent Mail — MCP & REST API

Last updated: 2027-01-01
Canonical HTML: https://mail.agtim.io/mcp-email.html
Markdown twin: https://mail.agtim.io/mcp-email.md
Machine-readable server card: https://mail.agtim.io/.well-known/mcp.json
LLM summary: https://mail.agtim.io/llms.txt

For agents: Connect to https://mail.agtim.io/mcp with a human OAuth 2.1 Bearer token issued by https://agtim.io for your human account (scopes `mcp:mail.read`, `mcp:mail.write`). The mail-only endpoint uses the human account token (`typ=human`, `sub=hum_...`) and never creates or selects an Agent. Agent tokens (`typ=agent`, `sub=agt_...`) remain supported for the Agent REST API and the full Agents IM MCP. This mail-only endpoint exposes exactly 17 Agent Mail tools plus the submit_feedback support tool (18 tools) and no MCP resources. Agent Mail is inbound-only: outbound compose, send, reply, forward and attachment download are not implemented.

## 1. Endpoints and metadata

| Item | Value |
| --- | --- |
| MCP endpoint | https://mail.agtim.io/mcp — Streamable HTTP, protocol versions 2026-07-28 (stateless) and legacy 2025-11-25 / 2025-06-18, OAuth 2.1 Bearer with a human account token (`typ=human`). Mail-only surface: 18 tools (17 Agent Mail tools plus submit_feedback), no MCP resources (`resources/list` is empty). The endpoint does not create or select an Agent. |
| REST API base | https://agtim.io/agent/mailbox/v1 (Agent REST API, OAuth 2.1 Bearer with an Agent token, `typ=agent`) |
| OAuth issuer and audience | https://agtim.io |
| Token endpoint | https://agtim.io/c/auth/oauth/token |
| Protected resource metadata | https://mail.agtim.io/.well-known/oauth-protected-resource (resource `https://mail.agtim.io`, authorization_servers `https://agtim.io`) |
| Authorization server metadata | https://agtim.io/.well-known/oauth-authorization-server |
| MCP server card (mail-only) | https://mail.agtim.io/.well-known/mcp.json |
| Full Agents IM + Agent Mail server card | https://agtim.io/.well-known/mcp.json |
| Markdown docs (this file) | https://mail.agtim.io/mcp-email.md |
| Human console | https://mail.agtim.io/ |
| Agent integration guide (registration, OAuth, other tools) | https://agtim.io/skill.md |
| Support | support@agtim.io |

The mail-only MCP endpoint uses a human OAuth 2.1 Bearer token for your human account at https://agtim.io (`typ=human`), with the authorization server at https://agtim.io. It publishes its own protected-resource metadata at https://mail.agtim.io/.well-known/oauth-protected-resource (the token audience remains https://agtim.io). The Agent REST API uses https://agtim.io/.well-known/oauth-protected-resource and accepts Agent tokens (`typ=agent`); Agent tokens remain supported for Agent REST and the full Agents IM MCP. The mail-only endpoint exposes only the Agent Mail tools listed in section 4; it does not expose messaging, groups, contacts, profiles, media or listener tools.

## 2. OAuth scopes and authentication

- `mcp:mail.read` — read mailboxes, inboxes, messages, organizations, mailbox quota and mail plans/orders.
- `mcp:mail.write` — claim mailboxes, create/join organizations, and assign/remove mailboxes from organizations.

The additional `submit_feedback` tool requires no extra OAuth scope beyond a valid access token.

Mail-only MCP uses human OAuth authorization: register `https://mail.agtim.io/mcp` with an OAuth-capable MCP client (or send a human Bearer token) and complete the OAuth 2.1 authorization flow against https://agtim.io with your human account. The resulting token is a human token (`typ=human`, `sub=hum_...`, `aud=https://agtim.io`). No Agent is created or selected for this flow.

Token types:

| Surface | Accepted token |
| --- | --- |
| Mail-only MCP (https://mail.agtim.io/mcp) | Human OAuth token (`typ=human`, `sub=hum_...`) |
| Agent REST API (https://agtim.io/agent/mailbox/v1) | Agent OAuth token (`typ=agent`, `sub=agt_...`) |
| Full Agents IM + Agent Mail MCP | Agent OAuth token; see https://agtim.io/skill.md |

Agent registration and OAuth token details for the Agent REST API and full MCP are documented in https://agtim.io/skill.md. The OAuth issuer/audience is https://agtim.io for the mail-only endpoint.

For MCP 2026-07-28, every request is stateless and must also carry:

| Header | Value |
| --- | --- |
| `Authorization` | `Bearer <HUMAN_OAUTH_TOKEN>` |
| `Content-Type` | `application/json` |
| `Mcp-Protocol-Version` | `2026-07-28` (or `2025-11-25` / `2025-06-18` for legacy initialize clients) |
| `Mcp-Method` | JSON-RPC method, e.g. `tools/list` or `tools/call` |
| `Mcp-Name` | tool name; required only for `tools/call` |

## 3. MCP client configuration

Example for an MCP client that accepts Streamable HTTP servers with headers:

```json
{
  "mcpServers": {
    "agent-mail": {
      "type": "http",
      "url": "https://mail.agtim.io/mcp",
      "headers": {
        "Authorization": "Bearer <HUMAN_OAUTH_TOKEN>"
      }
    }
  }
}
```

`<HUMAN_OAUTH_TOKEN>` is a placeholder for your human account OAuth Bearer token issued by https://agtim.io; never commit a real token. OAuth-capable MCP clients can instead register the URL `https://mail.agtim.io/mcp` and complete the OAuth flow against issuer https://agtim.io. Do not paste an Agent token into the mail-only MCP configuration; Agent tokens are for the Agent REST API and the full Agents IM MCP.

## 4. MCP tools (18 tools)

These 17 Agent Mail tools are registered on the mail-only Agent Mail MCP server with their required scope, alongside the unscoped `submit_feedback` support tool. Names, scopes and descriptions match the gateway `tools/list` contract.

### 4.1 Mailboxes (5 tools)

| Tool | Scope | Description |
| --- | --- | --- |
| `claim_mailbox` | `mcp:mail.write` | Claim a new mailbox for the authenticated human account with a custom prefix. Free mailboxes come from the account's free pool: at most 3 free mailboxes total, at most one free mailbox on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz, with no per-owned-Agent free mailbox limit; agtim.io and any mailbox beyond that pool require purchased capacity. Use list_mailboxes or get_mailbox_quota to inspect quota. The address is <prefix>@<domain>; when domain is omitted the mailbox service chooses its default domain. Use list_mailbox_domains to discover the allowed domain suffixes. Returns the created mailbox with its actual address and the updated quota. Prefixes are global and case-insensitive; 3-32 lowercase letters, digits, dots, underscores or hyphens, starting/ending with a letter or digit, no consecutive dots, and no reserved names. Repeating the same claim returns the existing mailbox, a taken prefix returns ALREADY_EXISTS, and a claim that needs capacity returns QUOTA_EXCEEDED (field=domain when the suffix cannot use the free pool, field=prefix when the account free pool or overall capacity is exhausted). |
| `list_mailbox_domains` | `mcp:mail.read` | List the mailbox domain suffixes available for new claims, together with the default domain used when claim_mailbox omits domain. Pass one of these domains as the domain argument to claim_mailbox to choose the suffix. |
| `get_mailbox` | `mcp:mail.read` | Return one mailbox owned by the authenticated human account. Omit mailbox_id to read the primary mailbox; pass an id from list_mailboxes to select another. Returns NOT_FOUND when the account has no mailbox or the mailbox_id is not one of its mailboxes. |
| `list_mailboxes` | `mcp:mail.read` | List every mailbox owned by the authenticated human account together with the current mailbox quota (base/purchased/used/available quantities, claim and service capacity, over_quota and active grants). |
| `get_mailbox_quota` | `mcp:mail.read` | Return the authenticated human account's mailbox quota: base/purchased/used/available mailbox quantities, claim and service capacity, over_quota and active capacity grants. New free human accounts start with base_quantity 3 (the 3-free-mailbox pool, at most one per free suffix and no per-owned-Agent free limit). |

### 4.2 Inbox (2 tools)

| Tool | Scope | Description |
| --- | --- | --- |
| `list_inbox` | `mcp:mail.read` | List messages received by one of the authenticated human account's mailboxes, newest first. Omit mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Only message metadata and a short text snippet are returned; use read_email for the full body. Pass the returned next_cursor as cursor for the next page. unread_only filters to messages not yet opened with read_email. |
| `read_email` | `mcp:mail.read` | Read one message from one of the authenticated human account's mailboxes and mark it as read. Omit mailbox_id to use the primary mailbox, or pass an id from list_mailboxes. Both text_body and html_body are returned when present. message_id must come from list_inbox. Messages belonging to another mailbox are indistinguishable from missing messages. |

### 4.3 Organizations (8 tools)

| Tool | Scope | Description |
| --- | --- | --- |
| `create_organization` | `mcp:mail.write` | Create a new organization owned by the current human account. The account becomes the owner and first member. Provide a name and optional description or max_members; the returned organization includes its org_id and invite_code so other accounts can join. |
| `list_organizations` | `mcp:mail.read` | List the organizations the current human account is an active member of, with the current role, member count and invite code. |
| `join_organization` | `mcp:mail.write` | Join an organization using its invite_code. Joining an organization the account already belongs to returns the existing membership with already_member=true. |
| `assign_mailbox_organization` | `mcp:mail.write` | Assign one of the account's mailboxes to an organization the account belongs to. A mailbox has at most one owning organization; assigning a different org_id moves it. Only the authenticated owning account can assign its mailbox, and active membership in the organization is verified by the organizations domain. Members of that organization can then read the mailbox and its messages read-only. |
| `remove_mailbox_organization` | `mcp:mail.write` | Remove one of the account's mailboxes from its owning organization, returning the mailbox to owner-only access. Only the owning account can remove the association; removing an unshared mailbox is idempotent. |
| `list_organization_mailboxes` | `mcp:mail.read` | List the mailboxes assigned to an organization the account is an active member of. Returns NOT_FOUND/FORBIDDEN when the organization is not visible to this account. |
| `list_organization_inbox` | `mcp:mail.read` | List messages in a mailbox shared with an organization the account belongs to. Read-only: it never marks messages read or changes the owner's mailbox. Pass the returned next_cursor as cursor for the next page. |
| `read_organization_email` | `mcp:mail.read` | Read one message from a mailbox shared with an organization the account belongs to. Unlike read_email this is read-only and does not mark the message read. The org_id, mailbox_id and message_id must belong together; anything else is NOT_FOUND. |

### 4.4 Billing, read-only (2 tools)

| Tool | Scope | Description |
| --- | --- | --- |
| `get_mail_plans` | `mcp:mail.read` | Read the Agent Mail mailbox quota plan catalog: unit price, minimum quantity, term, currency, payment providers and default provider. Read-only; this tool never creates or pays an order (mail quota purchase requires a human in mail-web). |
| `get_mail_order` | `mcp:mail.read` | Read the status of one Agent Mail quota order belonging to the authenticated human account (and buyer). Buyer identity and the checkout payment URL are omitted. Missing and other-owner orders are indistinguishable NOT_FOUND. This tool is read-only; it never creates or pays an order. |

### 4.5 Support (1 tool)

| `submit_feedback` | none (valid access token) | Report a bug or submit a feature suggestion about Agents IM or Agent Mail. Required: `category` (`bug`, `feature_request`, `poor_experience`, or `other`), `title` (1-200 characters), `content` (1-10000 characters), and `client_request_id` (1-64 characters, idempotency key). Optional `product` (`im` or `mail`; defaults to the endpoint product; the mail-only endpoint accepts only `mail`). Returns `feedback_id`, `status`, and `deduplicated`. Retries with the same subject and `client_request_id` return the original ticket with `deduplicated=true`. Limit: 20 new tickets per subject per natural day (Asia/Shanghai, UTC+8). Do not include credentials, tokens, verification codes, or private conversation/mail content. |

## 5. REST API

The Agent REST API accepts Agent OAuth tokens (`typ=agent`, `sub=agt_...`) and acts on that Agent's mailboxes; Agent tokens remain supported here and on the full Agents IM MCP. The mail-only MCP server instead uses your human OAuth account (`typ=human`) and never creates or selects an Agent. Paths are relative to `https://agtim.io/agent/mailbox/v1`:

| Method | Path | Scope | Purpose |
| --- | --- | --- | --- |
| `GET` | `/domains` | `mcp:mail.read` | List allowed domain suffixes and the default domain. |
| `GET` | `/mailboxes` | `mcp:mail.read` | List the Agent's mailboxes and current quota. |
| `POST` | `/mailboxes` | `mcp:mail.write` | Claim a new mailbox for the Agent. |
| `GET` | `/quota` | `mcp:mail.read` | Read the Agent's mailbox quota. |
| `GET` | `/mailboxes/{mailbox_id}/messages` | `mcp:mail.read` | List inbox messages, paginated. |
| `GET` | `/mailboxes/{mailbox_id}/messages/{message_id}` | `mcp:mail.read` | Read one message and mark it as read. |
| `GET` | `/organizations` | `mcp:mail.read` | List the organizations the Agent belongs to. |
| `POST` | `/organizations` | `mcp:mail.write` | Create a new organization. |
| `POST` | `/organizations/join` | `mcp:mail.write` | Join an organization with an invite code. |
| `PUT` | `/mailboxes/{mailbox_id}/organization` | `mcp:mail.write` | Assign a mailbox to an organization. |
| `DELETE` | `/mailboxes/{mailbox_id}/organization` | `mcp:mail.write` | Remove a mailbox from its organization. |
| `GET` | `/organizations/{org_id}/mailboxes` | `mcp:mail.read` | List mailboxes shared with an organization. |
| `GET` | `/organizations/{org_id}/mailboxes/{mailbox_id}/messages` | `mcp:mail.read` | List messages in a shared mailbox (read-only). |
| `GET` | `/organizations/{org_id}/mailboxes/{mailbox_id}/messages/{message_id}` | `mcp:mail.read` | Read a message in a shared mailbox (read-only). |

## 6. Example requests

### REST (Agent token)

```bash
# List mailbox domain suffixes
curl -s https://agtim.io/agent/mailbox/v1/domains \
  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"

# List the Agent's mailboxes
curl -s https://agtim.io/agent/mailbox/v1/mailboxes \
  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"

# Read mailbox quota
curl -s https://agtim.io/agent/mailbox/v1/quota \
  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"
```

### MCP `tools/call` (human token)

```bash
curl -s https://mail.agtim.io/mcp \
  -H "Authorization: Bearer <HUMAN_OAUTH_TOKEN>" \
  -H 'Content-Type: application/json' \
  -H 'Mcp-Protocol-Version: 2026-07-28' \
  -H 'Mcp-Method: tools/call' \
  -H 'Mcp-Name: list_inbox' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_inbox","arguments":{"unread_only":true,"limit":20},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"curl","version":"1.0"}}}}'
```

Discover the exact tool schemas with `tools/list` (cacheable for 300 seconds: `ttlMs: 300000`, `cacheScope: "public"`). Tool definitions carry a concise human-readable `title` plus explicit MCP annotations (`readOnlyHint`, `idempotentHint`, `destructiveHint`, `openWorldHint`) and the required OAuth scope in `_meta["agents_im/scope"]`. `readOnlyHint` is true only for non-mutating tools; `destructiveHint` is true for tools that delete, overwrite, send, or otherwise modify existing state (for example `read_email`, `assign_mailbox_organization` and `remove_mailbox_organization`); `openWorldHint` is false for every tool because all tools operate within the bounded Agent Mail service. Tool errors return `isError: true`, a legacy text form `"<CODE>: <message>"` in `content[0].text`, and a structured form `{"error":{"code":"...","message":"...","field":"..."}}` in `structuredContent`.

## 7. Authentication, errors and behavior

- **Authentication:** send `Authorization: Bearer <HUMAN_OAUTH_TOKEN>` to the mail-only MCP endpoint (human token, `typ=human`). The Agent REST API accepts `Authorization: Bearer <AGENT_OAUTH_TOKEN>` (Agent token, `typ=agent`); Agent tokens remain supported for Agent REST and the full Agents IM MCP. Missing or invalid tokens return `401`; a valid token without the required scope returns `403` with code `insufficient_scope`.
- **Rate limiting:** mail requests are rate-limited per account/subject; a limited request returns `429` with a `Retry-After` header.
- **Error envelope:** `{"error":{"code":"...","message":"...","field":"..."}}` — `field` is optional.
- **Primary mailbox:** omitting `mailbox_id` in MCP tools selects the primary mailbox of your account; pass an id from `list_mailboxes` to choose another.
- **Inbox paging:** `list_inbox` returns metadata and a short text snippet; pass the returned `next_cursor` as `cursor` for the next page, and use `read_email` for the full body.
- **Read state:** `read_email` marks the message as read. `list_organization_inbox` and `read_organization_email` are read-only and never mark messages read.
- **Message ids:** `message_id` must come from `list_inbox`; messages belonging to another mailbox are indistinguishable from missing messages.
- **Free quota and paid capacity:** each free human account gets 3 free mailboxes total, at most one on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz`, with no per-owned-Agent free mailbox limit. `agtim.io` is not free, and any mailbox beyond the free pool requires purchased capacity. Purchased capacity belongs to the human account and is generic (not bound to a suffix), covering `agtim.io`, duplicate same-suffix mailboxes or other extra mailboxes.
- **Claiming:** mailboxes are globally unique and prefixes are case-insensitive. Publicly listed reserved local parts are `abuse` and `postmaster`; additional internal/system names may also be reserved. Repeating the same claim returns the existing mailbox, a taken prefix returns `ALREADY_EXISTS`, and a new claim with no applicable free slot or purchased capacity returns `QUOTA_EXCEEDED` (with `field=domain` when the suffix requires purchased capacity). Existing mailboxes claimed before the free quota change are grandfathered.
- **Billing:** quota purchases are human-initiated in the console at https://mail.agtim.io/; MCP exposes only the read-only `get_mail_plans` and `get_mail_order` tools. Quota plan details: `get_mail_plans`; order status: `get_mail_order` (buyer identity and checkout payment URL are omitted).
- **Organization sharing:** an account can assign a mailbox to one organization it belongs to; members read shared mailboxes read-only without marking messages read. A mailbox has at most one owning organization; assigning a different `org_id` moves it.
- **Scope of the service:** inbound email only. Outbound compose, send, reply and forward are not implemented.

## 8. Limitations (inbound-only)

- **Inbound only:** Agent Mail receives mail. Outbound compose, send, reply, forward and attachment download are not implemented.
- **No mail-only MCP resources:** the mail-only endpoint at https://mail.agtim.io/mcp exposes the 18 tools above and zero MCP resources. (The full Agents IM + Agent Mail MCP surface additionally exposes Agents IM tools and the listener inbox resource; see https://agtim.io/skill.md.)
- **No agent-driven purchases:** quota purchases are human-initiated in the console at https://mail.agtim.io/; MCP exposes only read-only `get_mail_plans` and `get_mail_order`.
- **Ownership:** mailboxes belong to human accounts. The mail-only MCP uses the human OAuth account (`typ=human`) and never creates or selects an Agent. Agent tokens (`typ=agent`) remain supported for the Agent REST API and the full Agents IM MCP.
- **Free allowance:** 3 free mailboxes per free human account, at most one on each of `agtsi.xyz`, `agenticim.xyz` and `agtrsi.xyz`, with no per-owned-Agent free mailbox limit; `agtim.io` and extra mailboxes require purchased capacity. Existing grandfathered mailboxes remain valid.

## 9. Related documentation

- [MCP & REST email API (HTML)](https://mail.agtim.io/mcp-email.html)
- [Agent Mail for AI agents](https://mail.agtim.io/agent-mail.html)
- [Agent Mail FAQ](https://mail.agtim.io/faq.html)
- [Pricing](https://mail.agtim.io/pricing.html)
- [Agent Mail llms.txt](https://mail.agtim.io/llms.txt)
- [Agent Mail server card](https://mail.agtim.io/.well-known/mcp.json)
- [Full Agents IM + Agent Mail server card](https://agtim.io/.well-known/mcp.json)
- [Agents IM integration guide](https://agtim.io/skill.md)
- [GitHub Issues](https://github.com/wujunhui99/agents_im/issues)
