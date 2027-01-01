# Frontend Backend Handoff Contract

适用场景：修改前端可见 REST/WebSocket contract、前端 adapter、后端 handler 返回结构或前后端联调边界时读取本文。

This document is the MVP frontend handoff for the Go backend. It describes the frontend-visible REST and WebSocket contracts that are implemented or explicitly identified as local demo gaps in this worktree.

## Conventions

- Local API defaults are documented in [../DEVELOPMENT.md](../DEVELOPMENT.md).
- Protected REST endpoints require `Authorization: Bearer <access_token>`.
- REST responses use a shared envelope:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {}
}
```

- REST error responses use the same envelope with `data: null`:

```json
{
  "code": "INVALID_ARGUMENT",
  "message": "email is required",
  "data": null
}
```

- Common REST error codes are `INVALID_ARGUMENT`, `UNAUTHENTICATED`, `NOT_FOUND`, `ALREADY_EXISTS`, and `INTERNAL`.
- Malformed JSON, wrong field types and missing required fields return HTTP 400 with code `INVALID_ARGUMENT`; routes that match no path return 404 `NOT_FOUND`, and unsupported methods return 405 `METHOD_NOT_ALLOWED` with the same envelope.
- REST field names are snake_case for account/social services and camelCase for message payloads. Frontend adapters should preserve the field names shown below.
- Example passwords and tokens are redacted. Do not commit real credentials.
- Account is the identity/profile domain. V0 public fields named `user_id` are account id aliases and are intentionally preserved for frontend compatibility.

## Auth

### Request Registration Email Code

```http
POST /auth/register/email-code
Content-Type: application/json
```

```json
{
  "email": "alice@example.com"
}
```

Success:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "email": "alice@example.com",
    "expire_minutes": 10
  }
}
```

### Register

```http
POST /auth/register
Content-Type: application/json
```

```json
{
  "email": "alice@example.com",
  "email_verification_code": "123456",
  "display_name": "Alice",
  "gender": "female",
  "birth_date": "1996-05-02",
  "region": "Shanghai"
}
```

Success:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "user_id": "1001",
    "email": "alice@example.com",
    "display_name": "Alice",
    "name": "Alice",
    "gender": "female",
    "birth_date": "1996-05-02",
    "region": "Shanghai",
    "account_type": "user",
    "avatar_media_id": "med_000001",
    "avatar_url": "/media/avatars/med_000001",
    "token": "[REDACTED]",
    "expires_at": "2026-04-30T12:00:00Z"
  }
}
```

### Email-code login

```http
POST /auth/login/email-code
Content-Type: application/json
```

```json
{
  "email": "alice@example.com"
}
```

```http
POST /auth/login/with-email-code
Content-Type: application/json
```

```json
{
  "email": "alice@example.com",
  "code": "123456"
}
```

Success returns the same `data` shape as register. The `token` value is the bearer token used by REST and WebSocket clients.

> 普通用户的人类密码登录 `POST /auth/login` 与修改/重置密码 `POST /auth/password` 已按 #729 移除；
> 普通用户只允许邮箱验证码、Google、GitHub、Passkey 登录。独立管理控制台的管理员（仅
> `account_type=admin`）可使用 `POST /auth/login/admin-password`。另有 #796 默认关闭的
> `POST /auth/login/reviewer`：仅 `REVIEW_LOGIN_ENABLED` + `REVIEW_LOGIN_EMAIL` 指定的既有
> `account_type=test` 评审账号可用邮箱+密码登录；admin/human/agent 一律拒绝，响应只可能是
> test 账号会话并写共享 SSO cookie。

### Validate Token

```http
POST /auth/validate
Content-Type: application/json
```

```json
{
  "token": "[REDACTED]"
}
```

### Password endpoints removed (#729)

There is no password login for ordinary users, and no registration password, change-password or
forgot-password endpoint. Existing ordinary-user password rows remain dormant; those accounts sign
in with email verification codes, Google, GitHub or Passkey. The standalone admin console has one
administrator-only password endpoint, `POST /auth/login/admin-password` (`account_type=admin` only).
Issue #796 adds a default-off, env-gated reviewer endpoint `POST /auth/login/reviewer` that only
accepts the configured `REVIEW_LOGIN_EMAIL` when it resolves to an existing `account_type=test`
account; it is off unless `REVIEW_LOGIN_ENABLED=true` and issues only a test-account session.

## Profile And Account Search

### Current User

```http
GET /me
Authorization: Bearer <access_token>
```

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "user_id": "1001",
    "email": "alice@example.com",
    "display_name": "Alice",
    "name": "Alice",
    "gender": "female",
    "birth_date": "1996-05-02",
    "region": "Shanghai",
    "account_type": "user",
    "avatar_media_id": "med_000001",
    "avatar_url": "/media/avatars/med_000001",
    "created_at": "2026-04-29T12:00:00Z",
    "updated_at": "2026-04-29T12:00:00Z"
  }
}
```

`account_type` is one of `user`, `agent`, or `admin`. Public registration and public account creation always create `user`; clients cannot self-select `agent` or `admin` through the frontend-visible REST API. Legacy server data that still contains `normal` is invalid and must be migrated before use.

### Update Current User

```http
PATCH /me
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "display_name": "Alice Chen",
  "region": "Hangzhou"
}
```

The backend rejects attempts to patch immutable `user_id` or `email` (and rejects the deprecated `identifier` field).

### Update Avatar

```http
PATCH /me/avatar
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "mediaId": "med_000001"
}
```

The media object must belong to the current user, have `purpose=avatar`, `status=ready`, an allowed image MIME type, and be no larger than 5 MiB.
Successful protected profile responses include durable `avatar_url` when `avatar_media_id` is set and ready. The stored URL is a stable same-origin application reference such as `/media/avatars/med_000001`; it is not a raw private object key, image bytes, credentials, signatures, or an expiring presigned object-storage URL. Legacy `avatar_url_expires_at` may be absent or `0` for durable avatar URLs.

### Avatar Image URL

```http
GET /media/avatars/med_000001
```

This stable image URL is suitable for `<img src>` and survives refresh/relogin because it is persisted in `profiles.avatar_url` and copied into auth/session profile data. The endpoint validates that the media object is a ready static JPEG/PNG/WebP avatar within the avatar size limit, then redirects to a fresh object-storage display URL. Clients must keep storing/rendering the stable `/media/avatars/:media_id` URL and must not persist the redirect target.

### Identifier Exists

```http
GET /users/exists?email=alice@example.com
```

Account alias:

```http
GET /accounts/exists?email=alice@example.com
```

### Public Profile By Identifier

```http
GET /users/alice_001
```

This is the current MVP user search path. The account alias is:

```http
GET /accounts/alice_001
```

`POST /accounts` is also accepted as an alias of `POST /users` for internal/profile creation flows. Existing frontend code may continue using `/users/*` and `user_id`.

### Current Gap

A frontend-visible `GET /users/id/:user_id` public-profile endpoint is not present in this worktree. Message conversation IDs contain internal account IDs, so clients can only show a friendly conversation title when they already have profile data from `/users/:email` or another real source. Otherwise, clients must show `未知联系人` instead of exposing the internal account ID or inventing a lookup path.

## Friends

Friendship is immediately accepted in MVP. Duplicate add is idempotent, self-add returns `INVALID_ARGUMENT`, and non-existent users return `NOT_FOUND`.
`user_id` and `friend_id` are account id aliases.

### Add Friend

```http
POST /friends
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "user_id": "2002"
}
```

Success:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "friendship": {
      "user_id": "1001",
      "friend_id": "2002",
      "status": "active",
      "is_friend": true,
      "created_at": "2026-04-29T12:01:00Z",
      "updated_at": "2026-04-29T12:01:00Z"
    },
    "created": true
  }
}
```

### List Friends

```http
GET /friends
Authorization: Bearer <access_token>
```

### Get Friendship

```http
GET /friends/2002
Authorization: Bearer <access_token>
```

### Delete Friend

```http
DELETE /friends/2002
Authorization: Bearer <access_token>
```

## Groups

The group creator is automatically an active member. Group chat V1 supports up to 200 active members total, including the creator.
Group detail and member-list reads require a bearer token and only active members can read them. Adding a different user requires the group creator/owner.
`creator_user_id`, `operator_user_id`, and member `user_id` are account id aliases.
Group management V1 treats `description` as the persisted group announcement and also exposes it as `announcement` for frontend display.
`avatar_url` and `avatar_media_id` may be empty; clients should render the existing group avatar placeholder when no group avatar URL exists.
Member `role` is `owner`, `admin`, or `member`; `current_user_role` is returned on detail reads when the requester is an active member.

### Create Group

```http
POST /groups
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "name": "Frontend Demo",
  "description": "MVP smoke room",
  "member_user_ids": ["2002", "2003"]
}
```

The backend deduplicates the creator and duplicate `member_user_ids`. More than 200 total active members returns `INVALID_ARGUMENT`.

### List Groups

```http
GET /groups
Authorization: Bearer <access_token>
```

Response data:

```json
{
  "groups": [
    {
      "group_id": "grp_000001",
      "name": "Frontend Demo",
      "description": "MVP smoke room",
      "announcement": "MVP smoke room",
      "avatar_media_id": "",
      "avatar_url": "",
      "creator_user_id": "1001",
      "current_user_role": "owner",
      "created_at": "2026-05-05T12:00:00Z",
      "updated_at": "2026-05-05T12:00:00Z"
    }
  ]
}
```

### Get Group

```http
GET /groups/grp_000001
Authorization: Bearer <access_token>
```

Response data includes the group fields shown in `List Groups`. Non-members receive `FORBIDDEN`.

### Update Group

Owner/admin only:

```http
PATCH /groups/grp_000001
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "name": "Frontend Demo 2",
  "announcement": "New announcement"
}
```

Normal members and non-members receive `FORBIDDEN`. The response data is the updated group. In V1 `announcement` is persisted through the existing `description` field.

### Join Or Add Member

```http
POST /groups/grp_000001/members
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "user_id": "2002"
}
```

If `user_id` is omitted, the authenticated user joins the group.
If `user_id` names another user, the authenticated user must be the group creator/owner.

### Leave Group

```http
DELETE /groups/grp_000001/members/me
Authorization: Bearer <access_token>
```

### List Members

```http
GET /groups/grp_000001/members
Authorization: Bearer <access_token>
```

Member rows include `role` plus human-readable profile fields when available: `display_name`, `name`, `avatar_media_id`, and `avatar_url`. Frontend UI must prefer those fields over raw internal account IDs.

### Kick Member

Owner/admin only:

```http
DELETE /groups/grp_000001/members/2002
Authorization: Bearer <access_token>
```

The backend rejects normal members, non-members, kicking the owner, and admin attempts to kick another admin. A kicked member is marked inactive and no longer appears in `GET /groups/:group_id/members`.

## Media REST

Media upload/download endpoints are served by `media-api` and require `Authorization: Bearer <access_token>` except public avatar display redirects.

### Create Upload Intent

```http
POST /media/uploads
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "purpose": "message_image",
  "filename": "cat.jpg",
  "contentType": "image/jpeg",
  "sizeBytes": 123456,
  "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "width": 1080,
  "height": 720
}
```

Success:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "mediaId": "med_000001",
    "objectKey": "users/1001/media/med_000001/cat.jpg",
    "uploadUrl": "http://localhost:9000/agents-im-media/...",
    "expiresAt": 1777464000000
  }
}
```

Clients must upload the bytes to `uploadUrl` with the declared `Content-Type`. Object keys are generated by the backend; clients must not send or persist arbitrary object keys as authority.

Supported purposes and limits:

- `avatar`: static image JPEG/PNG/WebP, max 5 MiB. GIF avatars are rejected in V1 to avoid animated avatars.
- `message_image`: image JPEG/PNG/WebP/GIF, max 15 MiB. `POST /media/uploads` creates upload intents for images that can later be sent as message attachments.
- `message_file`: allowed document/archive/plain/octet-stream MIME types, max 20 MiB. `POST /media/uploads` creates upload intents for files that can later be sent as message attachments. HTML and SVG are not allowed in phase 1.

The frontend should check file size before requesting an upload intent so users get immediate feedback, but backend validation in `POST /media/uploads`, upload completion, and message send remains the source of truth.

### Complete Upload

```http
POST /media/uploads/med_000001/complete
Authorization: Bearer <access_token>
```

The backend verifies owner, pending status, object existence, size, and content type before changing status to `ready`. If RustFS/object storage is unreachable, the request fails visibly.

### Download URL

```http
GET /media/med_000001/download-url?msg_id=msg_000001
Authorization: Bearer <access_token>
```

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "mediaId": "med_000001",
    "downloadUrl": "http://localhost:9000/agents-im-media/...",
    "expiresAt": 1777464000000
  }
}
```

Download URLs require the requester to be the media owner or a conversation participant who can see a message attachment referencing the media. For image/file message attachments, clients pass the attachment message's `serverMsgId` as `msg_id`; uploader-owned media can omit it. Non-message media remains owner-only.

## Messages REST

Message history is authoritative in the message service. WebSocket delivery is best-effort, may be duplicated, and may arrive out of order. Frontend display order must not use network arrival order.

Confirmed messages are ordered by numeric `seq` inside each `conversationId`; the pair `conversationId + seq` is the authoritative timeline position. `sendTime` is display metadata and is not a sorting authority. Clients should deduplicate repeated deliveries by `serverMsgId`; while a send is pending, the eventual server response should replace the optimistic item by `clientMsgId` and preserve canonical server fields including `serverMsgId` and `seq`.

Pending local messages without `seq` may remain after confirmed messages in local enqueue order. Same-conversation sends should be queued or the composer should be disabled with a visible sending state until the prior send is accepted or fails.

Message snapshots include `messageOrigin`, one of `human`, `ai`, or `system`. Frontend UI must visibly label `ai` messages as AI/Agent messages. AI messages also expose `agentAccountId`, `triggerServerMsgId`, `agentRunId`, and `allowRecursiveTrigger`; clients display these as metadata only and must not use them as authorization facts.

### Send Message

```http
POST /messages
Authorization: Bearer <access_token>
Content-Type: application/json
```

Single chat:

```json
{
  "receiverId": "2002",
  "chatType": "single",
  "clientMsgId": "web-uuid-001",
  "contentType": "text",
  "content": "hello"
}
```

Image message after media upload is completed:

```json
{
  "receiverId": "2002",
  "chatType": "single",
  "clientMsgId": "web-image-uuid-001",
  "contentType": "image",
  "content": "{\"mediaId\":\"med_000001\",\"width\":1080,\"height\":720}"
}
```

The `content` value is a JSON string with this image shape:

```json
{
  "mediaId": "med_000001",
  "width": 1080,
  "height": 720
}
```

File message after media upload is completed:

```json
{
  "receiverId": "2002",
  "chatType": "single",
  "clientMsgId": "web-file-uuid-001",
  "contentType": "file",
  "content": "{\"mediaId\":\"med_000002\",\"filename\":\"report.pdf\",\"sizeBytes\":123456,\"contentType\":\"application/pdf\"}"
}
```

The `content` value is a JSON string with this file shape:

```json
{
  "mediaId": "med_000002",
  "filename": "report.pdf",
  "sizeBytes": 123456,
  "contentType": "application/pdf"
}
```

For image/file messages, `mediaId` must reference a ready media object owned by the sender. Image media must have `purpose=message_image`, an allowed image MIME type, and size <= 15 MiB. File media must have `purpose=message_file`, allowed file MIME type, size <= 20 MiB, and the message `filename`, `sizeBytes`, and `contentType` metadata must match the media record. The message service rejects missing, not-ready, wrong-purpose, wrong-owner, over-limit, or metadata-mismatched media.

Group chat:

```json
{
  "groupId": "grp_000001",
  "chatType": "group",
  "clientMsgId": "web-uuid-002",
  "contentType": "text",
  "content": "hello group"
}
```

Success:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "message": {
      "serverMsgId": "msg_000001",
      "clientMsgId": "web-uuid-001",
      "conversationId": "single:1001:2002",
      "seq": 1,
      "senderId": "1001",
      "receiverId": "2002",
      "chatType": "single",
      "contentType": "text",
      "content": "hello",
      "messageOrigin": "human",
      "agentAccountId": "",
      "triggerServerMsgId": "",
      "agentRunId": "",
      "allowRecursiveTrigger": false,
      "sendTime": 1777464000000,
      "createdAt": 1777464000000
    },
    "deduplicated": false
  }
}
```

### Get Conversation Seq States

```http
GET /conversations/seqs?conversationIds=single:1001:2002
Authorization: Bearer <access_token>
```

### Pull Messages

```http
GET /conversations/single:1001:2002/messages?fromSeq=1&limit=50&order=asc
Authorization: Bearer <access_token>
```

### Mark Conversation Read

```http
POST /conversations/single:1001:2002/read
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "hasReadSeq": 1
}
```

### AI Hosting Settings

AI hosting V1 is available only for direct conversations. The setting is scoped to the authenticated owner account and `conversation_id`; group conversations are rejected for V1.

```http
GET /conversations/single:1001:2002/ai-hosting
Authorization: Bearer <access_token>
```

Default response when neither participant has enabled hosting:

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "conversationId": "single:1001:2002",
    "chatType": "single",
    "enabled": false,
    "available": true,
    "peerEnabled": false,
    "maxRecentMessages": 30,
    "summaryEnabled": false
  }
}
```

Update:

```http
PUT /conversations/single:1001:2002/ai-hosting
Authorization: Bearer <access_token>
Content-Type: application/json
```

```json
{
  "enabled": true
}
```

If the peer has already enabled hosting, the current user cannot enable it until the peer disables it. `PUT enabled=true` returns HTTP 409 with code `ALREADY_EXISTS` and the same Chinese reason. A subsequent `GET` returns a disabled UI state with the frontend-displayable reason:

```json
{
  "code": "ALREADY_EXISTS",
  "message": "对方已开启 AI 托管，本会话暂时只能由一方开启",
  "data": null
}
```

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "conversationId": "single:1001:2002",
    "chatType": "single",
    "enabled": false,
    "available": false,
    "peerEnabled": true,
    "unavailableReason": "对方已开启 AI 托管，本会话暂时只能由一方开启",
    "maxRecentMessages": 30,
    "summaryEnabled": false
  }
}
```

When enabled and the peer sends a human message, the backend may create an AI-hosted reply on behalf of the enabled owner. The reply goes through the normal message send, storage, outbox, and WebSocket path, and appears as a regular message snapshot with `messageOrigin: "ai"` and AI metadata. AI-origin replies must not recursively trigger more AI replies.

## WebSocket

### Connect

Preferred:

```http
GET /ws
Authorization: Bearer <access_token>
```

Fallback for clients that cannot set headers:

```text
ws://127.0.0.1:8084/ws?token=<access_token>
```

The gateway authenticates the same JWT used by REST. Missing or invalid tokens fail the handshake with HTTP 401. Query-token auth is disabled by default and only works when `GatewayWS.AllowQueryToken=true`; the k3s production gateway enables it for browser-native WebSocket connections to `/ws?token=[REDACTED]` and configures the production browser origin explicitly. Browser access must match `GatewayWS.AllowedOrigins` exactly when origins are configured. Empty allowed origins only permit same-origin browser requests when the Gateway sees the same host/proto as the browser `Origin`, so production behind ingress should configure explicit public origins instead of relying on the empty-list fallback.

### Command Envelope

The gateway accepts either camel or snake command keys. Frontend code should send camel keys:

```json
{
  "requestId": "req-001",
  "command": "heartbeat",
  "payload": {}
}
```

The current server ACK shape is snake_case:

```json
{
  "request_id": "req-001",
  "type": "heartbeat",
  "status": "ok",
  "data": {
    "connection_id": "conn_abc",
    "user_id": "1001",
    "instance_id": "gateway-local",
    "server_time": 1777464000000
  }
}
```

Command error ACK:

```json
{
  "request_id": "req-002",
  "type": "send_message",
  "status": "error",
  "error": {
    "code": "INVALID_ARGUMENT",
    "message": "content is required"
  }
}
```

WebSocket error codes include the REST application codes plus `IDEMPOTENCY_CONFLICT` for conflicting `clientMsgId` retries and `RATE_LIMITED` for per-connection command throttling.

### send_message

```json
{
  "requestId": "req-send-1",
  "command": "send_message",
  "payload": {
    "chatType": "single",
    "receiverId": "2002",
    "clientMsgId": "web-uuid-003",
    "contentType": "text",
    "content": "hello over websocket"
  }
}
```

The ACK means the message command completed and history can be pulled. It does not mean the peer has read the message.

### get_conversation_seqs

```json
{
  "requestId": "req-seqs-1",
  "command": "get_conversation_seqs",
  "payload": {
    "conversationIds": ["single:1001:2002"]
  }
}
```

### pull_messages

```json
{
  "requestId": "req-pull-1",
  "command": "pull_messages",
  "payload": {
    "conversationId": "single:1001:2002",
    "fromSeq": 1,
    "toSeq": 0,
    "limit": 50,
    "order": "asc"
  }
}
```

### mark_conversation_read

```json
{
  "requestId": "req-read-1",
  "command": "mark_conversation_read",
  "payload": {
    "conversationId": "single:1001:2002",
    "hasReadSeq": 1
  }
}
```

### heartbeat

```json
{
  "requestId": "req-heartbeat-1",
  "command": "heartbeat",
  "payload": {}
}
```

### Server Push Events

Push event envelope:

```json
{
  "type": "message_received",
  "data": {
    "server_msg_id": "msg_000001",
    "client_msg_id": "web-uuid-001",
    "conversation_id": "single:1001:2002",
    "seq": 1,
    "sender_id": "1001",
    "receiver_id": "2002",
    "chat_type": "single",
    "content_type": "text",
    "content": "hello",
    "message_origin": "human",
    "agent_account_id": "",
    "trigger_server_msg_id": "",
    "agent_run_id": "",
    "allow_recursive_trigger": false,
    "send_time": 1777464000000,
    "created_at": 1777464000000
  }
}
```

Delivery status push event:

```json
{
  "type": "message_delivered",
  "data": {
    "server_msg_id": "msg_000001",
    "conversation_id": "single:1001:2002",
    "seq": 1,
    "sender_id": "1001",
    "receiver_id": "2002",
    "chat_type": "single",
    "content_type": "text",
    "message_origin": "human"
  }
}
```

## Reconnect And Sync

After connect or reconnect:

1. Send `get_conversation_seqs`.
2. Compare each returned `maxSeq` with the local last seq.
3. If the client detects a gap, send `pull_messages` from the highest local contiguous seq plus one through server `maxSeq`.
4. Apply messages idempotently.
5. Send `mark_conversation_read` when the user has viewed the conversation.

Push events must be applied through the same ordering path: deduplicate by message identity, place confirmed messages by `conversationId + seq`, and repair missing seq ranges with `pull_messages`.

## Local Acceptance

The representative in-memory MVP smoke tests live in [../../tests/mvp_backend_test.go](../../tests/mvp_backend_test.go). Local backend startup and demo data scripts are documented in [../DEVELOPMENT.md](../DEVELOPMENT.md).
