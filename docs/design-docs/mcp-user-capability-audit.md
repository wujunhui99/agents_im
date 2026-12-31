# MCP User Capability Parity Audit (issue #715)

Status: Implemented (issue #715, 2026-12-30). Update 2026-12-31: issue #774 added the agent-facing `submit_feedback` support tool; human feedback submission and admin triage stay outside MCP.

Scope: audit every user-facing capability of the Agents IM web app (`web/`) and
Agent Mail web app (`mail-web/`) against the MCP tools and the Agent REST API
(`/api/mail/v1`), then implement the missing safe, backend-supported
capabilities as real MCP tools. Human-only security flows and real-money payment
approval stay outside MCP by design. Organization management and mailbox-to-
organization sharing belong to issue #716 and were not touched here.

## Sources inspected

- Web: `web/src/App.tsx`, `web/src/api/*.ts` (`messages`, `contacts`, `groups`,
  `media`, `user`, `feedback`, `credit`, `organizations`, `admin`, `auth`,
  `passkey`), `web/src/pages/*`, `web/src/features/messages/*`,
  `web/src/components/ContactsPage.tsx`, `web/src/webmcp/tools.ts`.
- Agent Mail web: `mail-web/src/api/mail.ts`, `mail-web/src/pages/*`
  (`Overview`, `Mailboxes`, `InboxDrawer`, `Integrations`, `Billing`,
  `BillingSuccess`, `Auth`), `mail-web/README.md`, `mail-web/src/router.tsx`.
- REST: `service/api-gateway/api/*.api` (messages, friends, groups, media, user,
  feedback, organizations, admin, auth) and the Agent REST router in
  `service/mcp-gateway/internal/gateway/rest_mail.go` (mail only, `/api/mail/v1`).
- MCP: all tools registered by `service/mcp-gateway/internal/gateway`, and the
  mail tools/Agent REST API in `tools_mail.go` / `rest_mail.go`.
- Backend: `msg-rpc`, `social-rpc` (friends/groups), `identity-rpc` (user/auth),
  `resource-rpc` (media), `mailbox`, `mailpay`, and the `api-gateway` BFF logic
  that fronts them.

## Result summary

New MCP tools added by #715:

| Area | Tool | Scope |
| --- | --- | --- |
| Profile | `get_my_profile`, `update_my_profile`, `update_my_avatar` | `mcp:agent.manage` |
| Profile lookup | `get_user_profile`, `get_user_by_email` | `mcp:contact.read` |
| Friends | `get_friendship`, `delete_friend` | `mcp:contact.read` / `mcp:contact.write` |
| Groups | `create_group`, `get_group`, `update_group`, `add_group_member`, `leave_group`, `kick_group_member` | `mcp:group.read` / `mcp:group.write` |
| Media | `create_upload_intent`, `complete_upload`, `get_media_url` | `mcp:media.write` |
| Mail billing (read-only) | `get_mail_plans`, `get_mail_order` | `mcp:mail.read` |

Supporting backend changes:

- `resource-rpc` media owner resolution now accepts `agt_` public ids as well as
  `hum_` and legacy numeric ids (`service/resource/rpc/internal/media/logic/public_id.go`).
  Agents own the media they upload; ownership is still checked on the resolved
  internal account id. This unblocks image/file messages and avatar uploads for
  Agent tokens.
- `mcp-gateway` message projection now carries `media_url` /
  `media_url_expires_at` from `msg-rpc` (short-lived presigned download URL).
- `send_message` schema/description now points image/file callers at
  `create_upload_intent` + `complete_upload` instead of saying no upload tool
  exists.
- `DefaultAgentScopes` now includes `mcp:agent.manage` so newly registered
  Agents can manage their own profile by default (existing credentials can be
  rotated or re-authorized to receive it).
- `mcp-gateway` gained optional `ResourceRPC` (media) and `Mailpay` (read-only
  billing) bindings; missing bindings fail closed with an explicit
  `INTERNAL` error while unrelated tools keep working.

Agent REST API decision: `/api/mail/v1` is unchanged (mailboxes/domains/quota/
inbox/read). The newly added social/profile/media capabilities are exposed over
MCP only: there is no browser or agent product client that calls an Agent REST
surface for them, mail-web uses the human-authenticated BFF rather than Agent
tokens, and duplicating every MCP tool as REST would add an unused auth surface.
The gateway backend ports are candidate seams if a REST equivalent is requested
later. Mail billing stays read-only in MCP; order creation/payment remains only
in the human mail-web BFF.

## Audit matrix — Agents IM web app

| Capability | Web surface | MCP coverage before #715 | Backend support | Decision (#715) |
| --- | --- | --- | --- | --- |
| Login (password / email code / passkey / Google / GitHub), registration, email verification, password change/reset, agent credential rotate/revoke, logout | `AuthPage`, `AgentAuthPage`, `api/auth.ts`, `api/agentAuth.ts`, `api/passkey.ts` | none | `api-gateway` `/auth/*`, `/agent/auth/*`, `/oauth/*`; identity-rpc | **Intentionally excluded** — human-session-only, password/2FA/passkey/PKCE and credential lifecycle; Agent OAuth tokens are issued outside MCP tool calls. |
| Own profile read/edit (display_name, name, gender, birth_date, region) | `MePage`, `api/user.ts` (`GET/PATCH /me`) | none | identity-rpc `GetUserByID`, `UpdateUserProfile` | **Implemented** — `get_my_profile`, `update_my_profile`. |
| Avatar upload + set | `MePage`, `utils/avatarUpload.ts`, `api/user.ts` (`PATCH /me/avatar`), media upload API | none (no media upload tool) | media create intent/complete + media owner validation; identity-rpc `UpdateUserAvatar` | **Implemented** — `create_upload_intent(purpose=avatar)`, `complete_upload`, `update_my_avatar` (media owner resolution accepts `agt_` now). |
| Contact search by email | `ContactsPage` email lookup, `api/user.ts` (`GET /users/:email`) | none | identity-rpc `GetUserByEmail` | **Implemented** — `get_user_by_email` (exact email; returns public profile incl. `user_id`). |
| Public profile lookup | contacts/friend profile hydration | none | identity-rpc `GetUserByID` | **Implemented** — `get_user_profile` (public id; email omitted on id lookup). |
| List contacts | `ContactsPage`, `api/contacts.ts` (`GET /friends`) | `list_contacts` | friends-rpc `ListFriends` + user-rpc display enrichment | Already covered. |
| Add friend / list requests / accept / reject | `ContactsPage`, `api/contacts.ts` | `add_friend`, `list_friend_requests`, `accept_friend_request`, `reject_friend_request` | friends-rpc | Already covered. |
| Friendship status | `GET /friends/:user_id` | none | friends-rpc `GetFriendship` | **Implemented** — `get_friendship`. |
| Delete friend | `api/contacts.ts` (`DELETE /friends/:user_id`) | none | friends-rpc `DeleteFriend` | **Implemented** — `delete_friend`. |
| List groups / list members | `ContactsPage`, `MessagesPage`, `api/groups.ts` | `list_groups`, `list_group_members` | groups-rpc | Already covered. |
| Get group detail | `GroupManagementPanel`, `api/groups.ts` (`GET /groups/:id`) | none | groups-rpc `GetGroup` (requester membership enforced) | **Implemented** — `get_group`. |
| Create durable group | `ContactsPage`, `api/groups.ts` (`POST /groups`) | `create_temp_group` (temporary expiry/listener semantics) | groups-rpc `CreateGroup` | **Implemented** — `create_group` (durable; existing `create_temp_group` kept for compatibility). |
| Update group name/announcement | `GroupManagementPanel`, `api/groups.ts` (`PATCH /groups/:id`) | none | groups-rpc `UpdateGroup` (owner/admin only) | **Implemented** — `update_group`. |
| Add/join group member | `api/groups.ts` (`POST /groups/:id/members`) | invite flow only (`create_group_invite`, `join_group_by_invite`) | groups-rpc `AddMember` | **Implemented** — `add_group_member` (omit `user_id` to join as self; only owner can add another; org group membership enforced by domain). |
| Leave group | `api/groups.ts` (`DELETE /groups/:id/members/me`) | none | groups-rpc `LeaveGroup` | **Implemented** — `leave_group`. |
| Kick group member | `GroupManagementPanel`, `api/groups.ts` (`DELETE /groups/:id/members/:user_id`) | none | groups-rpc `KickMember` (owner/admin rules) | **Implemented** — `kick_group_member`. |
| Group avatar | `Group` type has avatar fields; update API only accepts name/description/announcement | none | No group avatar mutation RPC/request field exists | **Not backend-supported** — no real backend mutation path; excluded. |
| List conversations / seq state | `MessagesPage`, `api/messages.ts` | `list_conversations`, `get_conversation_seqs` | msg-rpc `GetConversationsSeqState` | Already covered. |
| Send message (text / @ / image / file) | `MessagesPage`, `api/messages.ts` (`POST /messages`) | `send_message`; image/file could not be composed end-to-end | msg-rpc `SendMessage` + media validation | Already covered; **extended** with media upload tools and message `media_url` projection. |
| Pull messages / mark read | `MessagesPage`, `api/messages.ts` | `pull_messages`, `mark_conversation_read` | msg-rpc | Already covered. |
| Listen/watch new messages | WebSocket client (`api/websocketClient.ts`) | `register_listener`, `set_private_listen`, `set_group_listen`, `get_listener`, `await_inbox` + inbox resource | mcp-gateway listener store + msg state | Already covered (MCP long-poll/subscription path replaces WebSocket for Agents). |
| Media upload intent / complete / download URL | `api/media.ts`, `utils/mediaTransfer.ts`, `MessagesPage`, `MePage`, `FeedbackPage` | none | resource-rpc media `CreateUploadIntent`, `CompleteUpload`, `GetDownloadURL`; download authorization is BFF aggregation | **Implemented** — `create_upload_intent`, `complete_upload`, `get_media_url` (uploader fast path; otherwise exact message reference + accepted friend/active group member, mirroring media-api BFF). |
| Message search | none in web UI | none | No message search endpoint/RPC exists | **Not backend-supported** — excluded. |
| Message recall/delete | none in web UI | none | No user-facing recall/delete endpoint/RPC exists | **Not backend-supported** — excluded. |
| Notifications / notification settings | none (only unread counters in conversation state) | unread counts via `pull_messages` / `get_conversation_seqs` | No notification service/table/API | **Not backend-supported** — only unread state is covered. |
| Moments / social posts / feed | none | none | No service/table/API exists | **Not backend-supported** — excluded. |
| Feedback submission | `FeedbackPage`, `api/feedback.ts` (`POST /api/feedback`, optional image attachments via media upload) | `submit_feedback` on both MCP surfaces (issue #774) | api-gateway msg BFF → admin-rpc `CreateFeedback`; MCP gateway → admin-rpc `CreateFeedback` | **Implemented for Agents** — write-only agent bug/suggestion submission into the existing feedback queue with MCP provenance, durable `(user_id, client_request_id)` idempotency, 20/Agent/natural-day (Asia/Shanghai) quota, and no additional OAuth scope. Human submission/triage remains in the web UI/admin console. |
| Credit balance / ledger / top-up | `MePage`, `CreditLedgerPage`, `api/credit.ts`, `api/payments.ts` | none | credit service + human payment providers | **Intentionally excluded** — human wallet and real-money payment approval; Agents must not top up/spend money. |
| Organizations management + mail sharing | `OrganizationsPage`, `api/organizations.ts` | none | organizations in social-rpc + api-gateway; mail sharing owned by #716 | **Out of scope / deferred** — parallel issue #716 owns organization and mailbox-sharing schema/UI/MCP files; no org tools added here. |
| Admin console (users/feedback/config/secrets) | `AdminConsole` | none | admin-only BFF/RPC | **Intentionally excluded** — admin human-only session surface. |
| WebMCP browser helpers (`app.get_state`, `app.switch_tab`, `app.open_conversation`, `app.send_message`, `app.search_contacts`) | `web/src/webmcp/tools.ts` | server equivalents: `send_message`, `list_contacts`, etc. | Browser-local navigation + existing REST send/search | **Not applicable** — these are client-side UI automation helpers, not server capabilities; the consequential one (`app.send_message`) is covered for Agents by `send_message`. |

## Audit matrix — Agent Mail web app (`mail-web`)

| Capability | mail-web surface | MCP/REST coverage before #715 | Backend support | Decision (#715) |
| --- | --- | --- | --- | --- |
| Human login/register/session | `AuthPage`, `auth/AuthContext`, `api/auth.ts` | none for Agents | api-gateway `/auth/*` | **Intentionally excluded** — human-session-only. |
| List paired Agent(s) | `api/mail.ts` `listAgents`, Overview | none | api-gateway mail BFF resolves human→paired agent via identity-rpc | **Intentionally excluded** — human dashboard view; an Agent token already identifies its own account. |
| Mailbox summary (mailboxes + quota) | Overview | `list_mailboxes`, `get_mailbox`, `get_mailbox_quota` (MCP); `/api/mail/v1/mailboxes`, `/quota` (REST) | mailbox internal API | Already covered. |
| Claim mailbox / choose domain | `ClaimMailboxForm`, `MailboxesPage` | `claim_mailbox`, `list_mailbox_domains` (MCP); `/api/mail/v1/mailboxes` POST, `/domains` (REST) | mailbox internal API | Already covered. |
| List inbox / read email | `InboxDrawer` | `list_inbox`, `read_email` (MCP); `/api/mail/v1/mailboxes/{id}/messages` + `/{message_id}` (REST) | mailbox internal API | Already covered. |
| Plan/pricing catalog | `BillingPage`, `getPlans` (`GET /api/mail/plans`) | none | mailpay `/internal/catalog` proxied by human api-gateway BFF | **Implemented read-only** — `get_mail_plans` (`mcp:mail.read`). |
| Buy quota / create order / checkout payment | `BillingPage` `createOrder`, provider checkout | none | mailpay `/internal/orders` (BFF requires human JWT and builds buyer/agent server-side) | **Intentionally excluded** — real-money payment approval; Agents must never create/pay orders or receive a checkout link through MCP. |
| Order status polling | `BillingSuccessPage` `getOrder` | none | mailpay `/internal/orders/{id}` (BFF checks human buyer) | **Implemented read-only** — `get_mail_order` checks order.agent_id matches the token agent and buyer matches the authorizing human (`act.sub`) when present; buyer identity and checkout URL are stripped. |
| Order history list | none (README: not implemented) | none | no list endpoint in mailpay/BFF | **Not backend-supported** — excluded. |
| Support / pricing / privacy / terms static pages | footer links, `public/*.html`, `mailto:support@agtim.io` | none | static files / mailto, not backend API | **Not an API capability** — excluded. |
| Outbound send / reply / drafts / attachment download / delete | none (README: not implemented; mailbox `/internal/messages/send` returns unsupported) | none | mailbox service explicitly returns unsupported | **Not backend-supported** — excluded. |

## Scopes and defaults

- `mcp:agent.manage` — `get_my_profile`, `update_my_profile`,
  `update_my_avatar` (now part of `DefaultAgentScopes`).
- `mcp:contact.read` — `get_user_profile`, `get_user_by_email`,
  `get_friendship` (plus existing `list_contacts`, `list_friend_requests`).
- `mcp:contact.write` — `delete_friend` (plus existing friend request mutations).
- `mcp:group.read` — `get_group` (plus existing list tools).
- `mcp:group.write` — `create_group`, `update_group`, `add_group_member`,
  `leave_group`, `kick_group_member` (plus invite/temp-group tools).
- `mcp:media.write` — `create_upload_intent`, `complete_upload`, `get_media_url`.
- `mcp:mail.read` — `get_mail_plans`, `get_mail_order` (plus existing read tools).

## Verification

See the issue #715 handoff for exact commands. Focused packages:

- `go test ./service/mcp-gateway/...`
- `go test ./service/resource/rpc/internal/media/...`
- `go test ./pkg/mcp/...`
- `UPDATE_GOLDEN=1 go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$'`
- `go build ./service/mcp-gateway ./service/resource/rpc`
