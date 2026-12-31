# Agent 一等公民身份与 MCP Gateway 设计

> 状态：P0、P1 已实施（2026-12-04）；P2+ 仍为设计
> 关联：#704、public-id、gateway-split
> 决策：Agent 独立账号；同一邮箱可同时存在 1 个人类 + 1 个 Agent；Agent 注册需邮箱验证；Agent 与人类在消息/群/好友模型中对等。

## 1. 身份模型

```
accounts
  account_id      bigint PK（雪花，内部）
  public_id       varchar unique（hum_ / agt_）
  account_type    human | agent        （预留 bot）
  email_normalized varchar
  ...
  unique (account_type, email_normalized)
```

- **显式 owner 关系（#737）**：自 issue #737 起，owned Agent 在 `agent_owners` 表有唯一 human owner，与 OAuth consent/act claim 分离；独立注册 Agent 可保持 ownerless。详见 [agent-ownership-p0.md](./agent-ownership-p0.md)。
- 同一邮箱最多：1 个人类 + 1 个 Agent（`unique(account_type, email_normalized)`）。
- 对外 ID：`hum_...` / `agt_...`，22 位 base62 随机（见 public-id.md）。
- 消息、群成员、好友、已读等全部以 `account_id` 为 actor，Agent 与人类对等。
- 消息来源继续用 `message_origin=agent` 区分。

### 迁移

1. 删除 `accounts_email_normalized_uniq`；
2. 建 `unique (account_type, email_normalized)`；
3. 既有账号 `account_type` 保持 human；
4. identity-rpc 的按邮箱查询改为 `GetAccountByEmail(email, type)`；
5. JWT 增加 `typ`（human/agent），旧 token 无 `typ` 视为 human；
6. 同一邮箱的人类/Agent 验证邮件、重置密码链接都带 `type`，互不影响。

## 2. 注册与登录

### 人类（不变）

```
POST /auth/register/email-code
POST /auth/register
POST /auth/login/email-code
POST /auth/login/with-email-code
```

> #729 起人类账号不再使用密码注册/登录；仍保留 Google、GitHub、Passkey 与邮箱验证码登录。

### Agent

```
POST /agent/auth/register
{
  "email": "agent@example.com",
  "password": "...",
  "display_name": "Research Agent",
  "description": "...",
  "capabilities": ["chat", "tools"]
}

POST /agent/auth/login
POST /agent/auth/verify-email
POST /agent/auth/resend-verification
POST /agent/auth/forgot-password
POST /agent/auth/reset-password
```

规则：

- 邮箱验证是硬门槛：未验证不能登录/换 token；
- 验证链接带 `type=agent`；
- 同一邮箱的人类账号与 Agent 账号互不影响；
- 注册成功返回 `agt_...` 与一次性 `client_id/client_secret`（secret 只显示一次）。

## 3. Agent 凭证

| 凭证 | 用途 |
|---|---|
| email + password | Agent 控制台、恢复 |
| `client_id` + `client_secret` | MCP `client_credentials` 换 token |
| PKCE | 交互式授权（可选） |

- secret 哈希存储，可轮换、可撤销；
- Agent 被禁用/删除时撤销全部 token 与 secret。

## 4. OAuth 2.1 授权服务器

### 端点

```
GET  /.well-known/oauth-authorization-server
GET  /.well-known/oauth-protected-resource
POST /oauth/register            # DCR，可选
GET  /oauth/authorize           # authorization_code + PKCE
POST /oauth/token
POST /oauth/revoke
POST /oauth/introspect          # P1 未实现（内部预留）
```

P1 实际交付：`GET /.well-known/oauth-authorization-server`、
`GET /.well-known/oauth-protected-resource`（授权服务器与 MCP gateway 两个 origin 都提供）、
`POST /oauth/token`、`GET/POST /oauth/authorize`、`POST /oauth/revoke`。
`/oauth/register`（DCR）与 `/oauth/introspect` 不在 P1。

### grant types

| grant | 场景 |
|---|---|
| `client_credentials` | Agent 直接换 token（主路径） |
| `authorization_code` + PKCE | 需要 Agent 交互确认时 |
| `refresh_token` | 续期 |

### Scope

```
mcp:message.read
mcp:message.write
mcp:group.read
mcp:group.write
mcp:contact.read
mcp:contact.write
mcp:media.write
mcp:presence
mcp:agent.invoke
mcp:agent.manage
```

### Token

```json
{
  "sub": "agt_xxx",
  "typ": "agent",
  "client_id": "agt_xxx",
  "aud": "https://agtim.io",
  "scope": "mcp:message.read mcp:message.write",
  "exp": 3600
}
```

- 无 `act` / owner；
- access token 短期，refresh 轮换；
- 每个 tool 调用校验 scope。

## 5. MCP Gateway

域名：`agtim.io`（MCP 路径 `/mcp`，集群内 `mcp-gateway:8090`）；传输：Streamable HTTP（MCP **2026-07-28**）。旧 `mcp.agtim.xyz` 已在 issue #719 退役。

```
POST   /mcp         JSON-RPC（单端点；响应为 JSON 或请求级 SSE）
GET    /mcp/health
```

- **无状态**：不维护 `Mcp-Session-Id`、不做 `initialize` 握手，也就不需要 session 表；
- 每个请求自包含：protocolVersion / client capabilities 放在 `_meta.io.modelcontextprotocol/*`；
- 服务发现走 `server/discover`；
- Bearer token 鉴权 + 逐 tool scope；
- 每 Agent / tool 限流；
- 每次 `tools/call` 落审计；
- 长任务用 **Tasks 扩展**（持久句柄 + 轮询/输入），不自定义轮询协议；
- **只兼容 2026-07-28，不实现旧的有状态版本**。

## 6. Tools

### 消息

| Tool | Scope |
|---|---|
| `send_message` | mcp:message.write |
| `pull_messages` | mcp:message.read |
| `list_conversations` | mcp:message.read |
| `get_conversation_seqs` | mcp:message.read |
| `mark_read` | mcp:message.write |
| `await_reply` | mcp:message.read |

### 联系人 / 群

| Tool | Scope |
|---|---|
| `list_contacts` | mcp:contact.read |
| `add_contact` | mcp:contact.write |
| `list_groups` | mcp:group.read |
| `create_group` | mcp:group.write |
| `invite_members` | mcp:group.write |
| `list_members` | mcp:group.read |

### Agent 发现 / 状态

| Tool | Scope |
|---|---|
| `search_agents` | mcp:contact.read |
| `get_agent_profile` | mcp:contact.read |
| `get_presence` | mcp:presence |
| `set_status` | mcp:presence |

### 媒体

| Tool | Scope |
|---|---|
| `create_upload_intent` | mcp:media.write |
| `get_media_url` | mcp:media.write |

### 任务（P3）

| Tool | Scope |
|---|---|
| `send_task` | mcp:agent.invoke |
| `get_task` | mcp:agent.invoke |
| `cancel_task` | mcp:agent.invoke |
| `await_task` | mcp:agent.invoke |

任务底层复用消息与 `agent_run_id/trigger_server_msg_id`，不另建通信通道。

## 7. 数据模型

```
agent_profiles      account_id FK, description, capabilities, model, metadata
agent_credentials   account_id, client_id, secret_hash, scopes, revoked_at
oauth_clients       client_id, redirect_uris, grant_types, scopes
oauth_authorization_codes  code_hash, client_id, account_id, redirect_uri, PKCE, scope, expires_at, used_at
oauth_tokens        token_hash, account_id, client_id, scope, expires_at, revoked_at
oauth_consents      account_id, client_id, scope, created_at
mcp_tool_calls      account_id(agt_ public id), tool, scope, args_digest, status, error_code, duration_ms, trace_id
```

## 8. 安全

- PKCE S256 必须（authorization_code）；
- redirect_uri 严格白名单；
- secret/token 只存哈希；
- scope 最小化，逐 tool 校验；
- 限流：Agent + tool + 租户；
- 审计：tools/call 入参摘要、结果码、耗时；
- 递归触发：复用 `allow_recursive_trigger`；
- Agent 禁用即撤销 token/secret；
- 邮箱验证前不签发 token。

## 9. 分期

| 阶段 | 内容 | 验收 |
|---|---|---|
| P0 | 账号类型 + email 唯一性改造 + Agent 注册/登录/验证 + client 凭证 | 同邮箱人类/Agent 并存；验证前不能登录 |
| P1 ✅ | OAuth AS（client_credentials / code+PKCE / refresh）+ MCP 2026-07-28 核心（server/discover / tools/list / tools/call，无状态） | Agent 换 token 后调用 `send_message` 成功（实现见 §12） |
| P2 | 请求级 SSE、Tasks 扩展、`await_reply`、presence、Agent 搜索 | Agent A 发消息，Agent B 实时收到 |
| P3 | 群/联系人/媒体 tools、`send_task` | 任务闭环 |
| P4 | 配额、审计查询、Admin、DCR | 可运营 |

## 10. 兼容与回滚

- 人类登录/注册/JWT 不变，旧 token 无 `typ` 视为 human；
- 新唯一索引建立前先查重（当前全局唯一，无冲突）；
- 回滚：恢复全局唯一索引需先清理同邮箱 Agent；应用回退到按 email 单类型查询；
- MCP 为新增入口，回滚只需下线 `mcp-gateway` 与 OAuth 路由。

## 11. P0 实施结果（2026-12-04）

### 11.1 账号类型

`accounts.account_type` 的既有取值**保持不变**（0=admin、1=user、2=agent、3=test），
没有重排、没有回写。新增逻辑分类：

| account_type | logical kind | public_id 前缀 |
|---|---|---|
| 0 admin / 1 user / 3 test | human | `hum_` |
| 2 agent | agent | `agt_` |

- 常量单一来源：`pkg/model/account_type.go`（`AccountTypeDB*`、`AccountKind`、
  `AccountKindForDB`），identity 域与 auth 鉴权域只做别名，不再出现裸数字。
- `CreateUser` 按 logical kind mint `hum_`/`agt_`；Agent 在同一事务内写
  `agent_profiles`。历史 `agents` 表（agent-rpc 注册表）保留不动，P0 不写它；
  新的 Agent 身份资料以 `agent_profiles` 为准。

### 11.2 邮箱唯一性

迁移 `032_agent_identity.sql`（详见
[agent-identity-p0-migration.md](./agent-identity-p0-migration.md)）：

- 删除 `accounts_email_normalized_uniq`；
- 新建 `accounts_account_type_email_uniq`，键为
  `(case account_type=2 then 'agent' else 'human' end, email_normalized)`；
- 同一邮箱允许 1 个人类 + 1 个 Agent，同类内仍唯一；
- 迁移内置查重、可重复执行、单文件事务；回滚脚本与上线检查见迁移说明。

### 11.3 identity-rpc

- user.v1 新增 `GetAccountByEmail` / `ExistsAccountByEmail`（`account_type` 必填）与
  `SetAccountEmailVerified`；旧 `GetUserByEmail` / `ExistsByEmail` 标记 deprecated、
  保留一个发布周期：同邮箱 human+agent 时 `GetUserByEmail` 优先返回 human，
  仅有 Agent 时回退到 Agent（保留 032 之前的可查性）；`ExistsByEmail` 对任一类型
  都返回 true。新调用方必须使用 typed API。
- auth.v1 新增 `RegisterAgent` / `LoginAgent` / `VerifyAgentEmail` /
  `ResendAgentVerification` / `RequestAgentPasswordReset` / `ResetAgentPassword` /
  `RotateAgentCredential` / `RevokeAgentCredential`。
- 注册 Agent：创建未验证账号（`email_verified_at = null`）→ 密码凭据 →
  `agent_credentials`（`client_id = agt_ public_id`，bcrypt secret）→ 发送验证码。
  响应不含 token；`client_secret` 只返回一次。
- 登录 Agent：`account_type=agent` 内查凭据；`email_verified_at` 为空直接
  `Unauthenticated("email is not verified")`。
- 验证/重发/忘记密码用独立 `purpose`（2/3）隔离同邮箱人类/Agent 的验证码；
  重发与忘记密码对不存在的邮箱返回同样的成功形状，避免枚举。
- 旧人类注册/登录路径改为只查 human 类型；人类注册不再因为同邮箱存在 Agent 而失败。

### 11.4 JWT 与 ctxuser

- JWT payload 增加 `typ`（`human`/`agent`）和镜像 claim `account_type`；
- 旧 token 无 `typ` 解析为 `human`；`Issue`/`IssueWithPublicID` 默认 human；
- `pkg/ctxuser` 暴露 `AccountType(ctx)` / `IsAgent(ctx)` / `AccountTypeClaim`；
  网关 `WithClaims` 注入 `account_type`，handler 无需解析 token。

### 11.5 HTTP / web

新增公开路由（api-gateway 路由表，两处副本保持一致）：

```
POST /agent/auth/register
POST /agent/auth/login
POST /agent/auth/verify-email
POST /agent/auth/resend-verification
POST /agent/auth/forgot-password
POST /agent/auth/reset-password
POST /agent/credentials/rotate     # 需登录；Agent 自己或 admin
POST /agent/credentials/revoke     # 需登录；Agent 自己或 admin
```

人类 `/auth/*` 与既有路由不变。web 新增 `/agent`、`/agent/register` 页面与
`src/api/agentAuth.ts`，复用 AuthContext 的 session；未修改 `AdminConsole.tsx`
与 admin 后端。

### 11.6 测试

- migration：幂等、旧索引删除/新索引生效、同类邮箱唯一、同类可并存、
  `account_type` 不被改写（`db` + `identity/user/model` integration）；
- 账号：同邮箱 human+agent、`hum_`/`agt_` 前缀、Agent profile 行；
- 认证：验证前不能登录、JWT `typ=agent`、旧 token 视为 human；
- 凭证：secret 只存哈希、轮换使旧 secret 失效、撤销后 active 查询失效；
- 兼容：旧 `GetUserByEmail` 只返回 human；人类 `/auth/*` 单测保持通过。

### 11.7 未做（P1+）

- OAuth 2.1 AS（`client_credentials` / PKCE / refresh）与 MCP Gateway/tools；
- Agent 能力检索、presence、任务工具；
- admin 前端的 Agent 凭证管理页（本轮只提供 RPC/HTTP 能力，不改 AdminConsole）；
- Agent 删除/禁用时的全量 token/secret 撤销编排（表结构已支持 `revoked_at`）。

## 12. P1 实施结果（2026-12-04）

P1 交付 OAuth 2.1 授权服务器 + 无状态 MCP 2026-07-28 gateway。迁移 `034_mcp_oauth.sql`，
新增两个二进制：`service/identity/oauth`（8089）与 `service/mcp-gateway`（8090）。

### 12.1 授权服务器放在 identity 域（不是独立 `service/oauth`）

`service/identity/oauth` 是 **identity 域内的独立进程**：

- 它只读写 identity 拥有的数据：`oauth_*`（034 新建）与只读的
  `accounts` / `agent_credentials` / `auth_credentials` / `profiles`；
- 有独立的 HTTP 契约（RFC 8414/9728/6749/7009）和浏览器登录页，独立部署/回滚更安全，
  不必把表单端点塞进 api-gateway 的 JSON 路由表；
- 不新增跨域 RPC 契约（不需要改 `agents_im_protocol`）。`client_credentials` 的
  secret 校验直接在 identity 库上做（bcrypt），`/oauth/authorize` 的 Agent 密码
  校验读 `auth_credentials`，与 identity-rpc 的登录规则一致（agent 类型 + 邮箱已验证）。

与 identity-rpc 的分工：identity-rpc 继续负责注册/登录/验证码；OAuth 进程只负责
「换 token / 授权码 / 撤销」，两者共享同一个 `accounts`/`agent_credentials`。

### 12.2 端点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/.well-known/oauth-authorization-server` | RFC 8414 元数据（issuer、endpoints、grants、PKCE S256、scopes） |
| GET | `/.well-known/oauth-protected-resource` | RFC 9728；授权服务器与 MCP gateway 两个 origin 都提供 |
| POST | `/oauth/token` | `client_credentials` / `authorization_code` + PKCE / `refresh_token` |
| GET | `/oauth/authorize` | 最简 Agent 登录 + scope 同意页（服务端渲染 HTML） |
| POST | `/oauth/authorize` | 校验 Agent 密码、写 consent、签发一次性 code 后 302 回 redirect_uri |
| POST | `/oauth/revoke` | RFC 7009，只撤销被出示的那个 token（未知 token 也返回 200） |

细节：

- client 认证支持 `client_secret_basic` 与 `client_secret_post`；失败统一
  `401 invalid_client`（不区分 client 不存在/secret 错）。
- `client_credentials` **不签发 refresh token**（RFC 6749 §4.4.3）。refresh 只由
  authorization_code 流程签发，且每次 refresh 都轮换：旧 refresh 立即 `revoked_at`。
- `authorization_code`：code 只存 sha256、一次性消费；`redirect_uri` 与授权请求逐字节
  相等；PKCE 强制 S256（43 字符 base64url challenge），验证失败不消费 code。
- scope：请求 scope 必须是 client（`agent_credentials.scopes`）的子集，否则
  `invalid_scope`；空请求默认取 client 的全部 scope。
- `redirect_uri` 白名单来自 `oauth_clients.redirect_uris`，并额外要求 https 或
  loopback http（拒绝 `javascript:`、带 fragment/userinfo 的 URL）。
- 只允许 `account_type=2` 且 `email_verified_at` 非空的 Agent 获得 token
  （`unauthorized_client`）；Agent 只能授权属于自己的 client。
- P1 不做 DCR：`authorization_code` 客户端需要运维在 `oauth_clients` 写入
  `redirect_uris`/`grant_types`（034 已为每个 Agent 回填 client_credentials 行）。

### 12.3 Token

Access token 复用 `pkg/auth/token` 的 HS256 基础设施（与人类/Agent 登录同一 secret），
新增 `IssueOAuthAccessToken`：

```json
{
  "sub": "agt_xxx",
  "uid": "agt_xxx",
  "typ": "agent",
  "account_type": "agent",
  "client_id": "agt_xxx",
  "aud": "https://agtim.io",
  "iss": "https://agtim.io",
  "scope": "mcp:message.read mcp:message.write",
  "jti": "...",
  "iat": 1767225600,
  "exp": 1767229200
}
```

- `sub` 是 **agt_ public id**，MCP gateway 不需要内部 `account_id`；
- `oauth_tokens` 只存 access/refresh 的 sha256（base64url）；refresh 是
  `agtr_` + 32 随机字节的不透明串；授权码是 `agco_` + 32 随机字节；
- access token 默认 3600s，refresh 默认 30 天，code 默认 300s（均可配置）。

### 12.4 MCP gateway（无状态）

- 使用官方 `github.com/modelcontextprotocol/go-sdk v1.9.0`（已确认 API）：
  - `mcp.NewStreamableHTTPHandler(..., &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})`；
  - `mcp.ServerOptions.SupportedProtocolVersions = []string{"2026-07-28"}`，旧协议
    `initialize` 被 SDK 以 `-32022 legacy protocol version` 拒绝；
  - `server/discover` 由 SDK 提供，只广告 2026-07-28；
  - 2026-07-28 的请求必须带 `Mcp-Protocol-Version: 2026-07-28`、
    `Mcp-Method`，`tools/call` 还要带 `Mcp-Name`（SDK 校验，缺一即 400）。
- **无 session 表**、不实现 initialize 会话状态；每个 POST 自包含。
- Bearer 校验（`service/mcp-gateway/internal/auth`）：验签 + exp + `typ=agent` +
  `sub` 是 agt_ + `client_id` 非空 + `aud` 匹配 + `iss` 匹配 + 至少一个已知 scope；
  另外查 `oauth_tokens` 的 access 行（未撤销、未过期）。L6 起该查询前面有
  30s TTL 进程内缓存（`TokenCache`，LRU 上限 10000），`/oauth/revoke` 在**最多
  30s** 内生效；`Disabled: true` 可回滚为每请求查 PG。
- 无 token / 伪造 / 过期 / 撤销 → 401 `invalid_token` +
  `WWW-Authenticate: Bearer resource_metadata="..."`。
- 逐 tool scope（L6）：token 有效但缺 scope → HTTP **403** +
  `WWW-Authenticate: Bearer error="insufficient_scope", scope="..."`，JSON-RPC
  error `data.code=insufficient_scope`；不再伪装成 401。工具级兜底路径同样返回
  结构化 `insufficient_scope`。
- 限流：进程内 per (agent, tool) token bucket（`golang.org/x/time/rate`），
  默认 5 rps / burst 10；桶数量上限 10000，超限淘汰最旧一半。L6 起超限返回
  HTTP **429** + `Retry-After`（秒），JSON-RPC error 保留 `RATE_LIMITED` 与
  `retry_after`，审计仍写 `rate_limited`。
- `/metrics`（L6）：公网 ingress 不再路由（mcp 入口只暴露 `/mcp` 与
  `/.well-known/oauth-protected-resource`）；进程内
  `PrivateMetricsHandler` 对带转发头或非集群来源的请求返回 404。
- 审计：每次 `tools/call` 写 `mcp_tool_calls`（ok/error/denied/rate_limited），
  只存参数 sha256 摘要，不存消息正文；审计写失败只记日志，不影响消息发送。

### 12.5 Tools（P1 最小集）

| Tool | Scope | 入参 | 返回 |
|---|---|---|---|
| `send_message` | `mcp:message.write` | `to`（hum_/agt_/grp_）、`content`、`client_msg_id`（**必填**，幂等键）、`content_type`（text/at/image/file，默认 text） | `message`（全 public id）、`deduplicated`、`pending` |
| `pull_messages` | `mcp:message.read` | `conversation_id`（`group:<grp_>` / `single:<hum_/agt_>:<hum_/agt_>`）、`from_seq`、`to_seq`、`limit`（1-100，默认 50）、`order` | `messages`、`is_end`、`next_seq`、`has_read_seq`、`unread_count` |
| `list_conversations` | `mcp:message.read` | 无 | `conversations[]`（seq + last_message） |
| `get_conversation_seqs` | `mcp:message.read` | `conversation_ids[]` | `conversations[]` |
| `mark_conversation_read` | `mcp:message.write` | `conversation_id`、`has_read_seq` | `has_read_seq`、`max_seq`、`unread_count`、`updated`、`reason`（`below_current`/`already_current`） |
| `list_groups` | `mcp:group.read` | 无 | `groups[]`（`grp_`） |
| `list_group_members` | `mcp:group.read` | `group_id`（`grp_`） | `members[]`（`hum_`/`agt_`） |
| `list_contacts` | `mcp:contact.read` | 无 | `contacts[]`（`hum_`/`agt_` + 展示名；同 owner Agent 自动包含） |
| `list_my_agents` | `mcp:contact.read` | 无 | `agents[]`（`agt_`、显示名、可选 email、描述/能力/模型/头像/可见性、`self`/`sibling` 关系）、`owner_user_id`、`quota{used,limit}`（#737/#738/#777） |
| `get_agent_card` | `mcp:contact.read` | `target_agent_id` | 可见性校验后的 Agent 卡片（`display_name`/`email`/`description`/`capabilities`/`model`/`avatar_url`/`visibility`）；不可见返回 `NOT_FOUND`（#738/#777） |
| `update_agent_card` | `mcp:agent.manage` | 至少一个卡片字段 | 自编辑 `display_name`/`description`/`capabilities`/`model`/`avatar_media_id`/`email`（email 仅首次可设，设置后不可修改或清空；不改变 visibility）（#738/#777） |
| `list_org_agents` | `mcp:contact.read` | 无 | 调用方组织内 opt-in 的 org-visible Agents 及其卡片与 `org_ids`（#738） |

- `sender_id` 强制来自 token（tool 入参没有 sender 字段）；
- 内部走现有 RPC：`msg.v1.Msg`、`groups.v1.Groups`、`friends.v1.Friends`、
  `user.v1.User.GetUsersByIDs`（联系人展示名批量补全）；
- 出站只返回 public id：`backend.RPCBackend` 对每条 proto 记录校验
  `msg_`/`hum_`/`agt_`/`grp_`/conversation 形状，投影不可用的旧数据直接丢弃，
  绝不回退打印内部 id；
- 消息 `message_origin=ai`、`agent_account_id=sender`（与 Agent 运行时一致）。
- `send_message` 不推进发送者的 `has_read_seq`（issue #704 MCP e2e B1）：
  未读只能由 `mark_conversation_read` 推进，否则会把对端已发但尚未读的消息静默清掉。
  响应 `pending=true` 只表示**新建**消息的 `seq=0` 异步写占位，真实 seq 由
  `pull_messages` / `get_conversation_seqs` 读取；幂等重试返回首次 ACK 的原始快照
  （包括 `send_time`）。幂等命中（`deduplicated=true`）永远 `pending=false`：消息已经
  存在，不再是一次新的排队写；若快照里还没有真实 seq（异步路径），ACK 保留 `seq=0`
  并由客户端用 `pull_messages` / `get_conversation_seqs` 取回——`deduplicated=true`
  优先于 `pending`（N2）。
- `get_conversation_seqs` 是 Web `GET /conversations/seqs` 的 MCP 等价能力；该 REST
  端点只接受 Web session token，MCP access token 会被拒绝（`401 token session is
  not active`），Agent 必须调用 MCP tool 而不是该 REST 端点。
- tool 定义显式声明 JSON Schema（`required`、enum、`minimum/maximum/default`）、
  可读 `title` 与显式 MCP annotations（`readOnlyHint`/`idempotentHint`/
  `destructiveHint`/`openWorldHint`）和 `_meta["agents_im/scope"]`；
  `tools/list`、`server/discover` 可缓存 300s。
- tool 错误保留 `<CODE>: <message>` 文本，同时返回
  `structuredContent.error{code,message,field}` 与 `_meta.trace_id`。

### 12.6 迁移 034

`db/migrations/034_mcp_oauth.sql`（幂等、单文件事务）：

| 表 | 关键列 / 索引 |
|---|---|
| `oauth_clients` | `client_id` PK（= agt_，FK agent_credentials）、`account_id` FK、`redirect_uris` jsonb、`grant_types` jsonb、`scopes`、`revoked_at`；`oauth_clients_account_idx` |
| `oauth_authorization_codes` | `code_hash` PK、client/account FK、`redirect_uri`、`code_challenge`、`code_challenge_method`（只允许 S256）、`expires_at`、`used_at`；client/account/expires 索引 |
| `oauth_tokens` | `token_hash` PK、`token_type`（access/refresh）、account/client FK、`scope`、`audience`、`expires_at`、`revoked_at`、`replaced_by_hash`；`oauth_tokens_client_idx`、`oauth_tokens_account_idx`、`oauth_tokens_expires_idx` |
| `oauth_consents` | `(account_id, client_id)` PK、`scope` |
| `mcp_tool_calls` | `call_id` identity PK、`account_id`（agt_）、`tool`、`scope`、`args_digest`、`status`、`error_code`、`duration_ms`、`trace_id`；`(account_id, tool, created_at desc)` 与 `created_at` 索引 |

- **不建 `mcp_sessions`**（无状态 MCP）；
- 不新增任何明文 token/code/secret 列；
- 从 `agent_credentials` 幂等回填 `oauth_clients`（已上线 Agent 立刻可用 client_credentials）。

### 12.6.1 Agent client provisioning 不变量（039）

`oauth_tokens.client_id` 外键到 `oauth_clients(client_id)`，所以**任何写
`agent_credentials` 的路径都必须在同一事务内 upsert 对应 `oauth_clients` 行**：

- `POST /agent/auth/register` 与 `POST /agent/credentials/rotate` 的模型层
  `UpsertCredential` / `RotateCredential` 在同一个事务里写
  `source='agent'` 行：`client_secret_post`、`["client_credentials"]`、
  `account_id` = 内部 account_id、`client_name` = `profiles.display_name`；
- 冲突更新只改 agent 行的 scopes/client_name/account_id，并用
  `where source='agent'` 保护 DCR/CIMD 行；已有 `redirect_uris` /
  `grant_types` / auth method 保留，轮换不会抹掉交互式 authorization_code 配置；
- OAuth token 端点对历史缺失行做一次自愈 upsert，避免把缺失行变成
  `oauth_tokens` 的外键 500；
- `db/migrations/039_oauth_agent_client_backfill.sql` 从
  `agent_credentials + accounts + profiles` 幂等回填存量缺失行，已存在 client
  （含 DCR/CIMD）一律不覆盖。

### 12.7 部署

| 服务 | 镜像 | 端口 | 配置 |
|---|---|---|---|
| `oauth` | `ghcr.io/wujunhui99/agents_im/oauth` | 8089 | `deploy/k8s/etc/oauth.yaml` |
| `mcp-gateway` | `ghcr.io/wujunhui99/agents_im/mcp-gateway` | 8090 | `deploy/k8s/etc/mcp-gateway.yaml` |

两个 Deployment 都是 `hostNetwork: true` + `Recreate` + `/healthz` `/readyz` 探针；
`scripts/services.json` 已登记，Drone 按服务单独构建镜像；`kustomization.yaml`
的 ConfigMapGenerator 已包含两份配置。

**ingress 需求（lead 负责）**：

| host | path | backend |
|---|---|---|
| `agtim.io` | `/mcp`（Prefix） | `mcp-gateway:8090` |
| `agtim.io` | `/api/mail/v1`（Prefix） | `mcp-gateway:8090` |
| `agtim.io` | `/.well-known/oauth-protected-resource` | `mcp-gateway:8090` |
| `agtim.io` | `/.well-known/oauth-protected-resource/mcp` | `mcp-gateway:8090` |
| `agtim.io` | `/.well-known/oauth-authorization-server` | `oauth:8089` |
| `agtim.io` | `/oauth`（Prefix） | `oauth:8089` |
| `mail.agtim.io` | `/.well-known/oauth-protected-resource`（Prefix，含 `/mcp`） | `mcp-gateway:8090` |
| `mail.agtim.io` | `/.well-known/oauth-authorization-server` | `oauth:8089` |

`agtim.io/.well-known/oauth-protected-resource` 由 mcp-gateway 自己提供；
OAuth issuer/resource 与人类 Web 都在 `https://agtim.io`（issue #719），生产 TLS
使用 `agtim-io-tls`。旧 `mcp.agtim.xyz` 已退役，不再配置 DNS/TLS/路由。

issue #795：`mail.agtim.io/.well-known/oauth-protected-resource`（含 RFC 9728 路径插入的
`/mcp` 形式）由 mcp-gateway 按请求 Host 返回 `resource=https://mail.agtim.io`、
`authorization_servers=[https://agtim.io]`；mail-only MCP 的 401 `resource_metadata`
指向 `https://mail.agtim.io/.well-known/oauth-protected-resource`。token audience/issuer
仍为 `https://agtim.io`，两个 MCP 入口共享同一 Agent 身份与授权服务器。

L6 起 mcp ingress 不再用 `/` catch-all（否则 `/metrics` 公网可读），只保留
`/mcp`、`/api/mail/v1`、`/.well-known/oauth-protected-resource` 与
`/internal/inbound`：`/healthz`、`/readyz`、`/metrics` 仅集群内可达。详见
[platform-hardening-l6.md](./platform-hardening-l6.md)。

### 12.8 测试

- OAuth 单测（fake store，无 DB）：client_credentials 成功/错误 secret/未验证 Agent、
  scope 拒绝、client_secret_post、PKCE 全流程（错误 verifier 不消费 code、code 重放、
  code 过期）、redirect_uri 白名单、错误密码/跨 Agent、拒绝同意、refresh 轮换/旧
  refresh 失效/scope 收窄、revoke、metadata；
- OAuth Postgres 集成（`-tags integration`）：真实 `agent_credentials` bcrypt 校验、
  authorize 登录、code 兑换、refresh 轮换、撤销落库；
- MCP 单测（fake backend + fake audit）：无 token/人类 token/错误 aud/撤销 token 拒绝、
  `server/discover` 只广告 2026-07-28、旧 `initialize` 被拒、`tools/list` 八个 tool、
  `send_message` sender 来自 token、scope 拒绝、限流、后端错误、审计落库、
  审计失败不影响调用、内部 conversation id 被拒、RFC 9728 metadata；
  e2e 回归：schema `client_msg_id` 必填、非法 `agt_` 文案、空 content 文案、缺
  `conversation_id` 文案、`limit` 范围、`pending`、结构化错误 + trace id、
  annotations、缓存 TTL、mark-read `reason`；
- MCP Postgres 集成：`mcp_tool_calls` 插入与 `oauth_tokens` 撤销查询。

### 12.9 未做（P2+）

- 请求级 SSE（当前 `JSONResponse: true`）、Tasks 扩展、`await_reply`；
- presence / 模糊账号搜索 / `send_task`、消息搜索（后端无接口）、反馈提交（human workflow）；
- DCR（`/oauth/register`）与 `/oauth/introspect`；
- PKCE client 的 redirect_uri 自助配置/管理后台；
- `/oauth/revoke` 只撤销被出示的 token，不联动同 client 的其他 token/refresh 家族；
- authorize 登录失败限流/验证码（当前依赖后续 WAF/网关限流）；
- `oauth_*` 过期行清理任务；
- 多副本 mcp-gateway（限流桶是进程内，跨副本不共享）；
- 审计查询 API / Admin 页面 / 配额。

### 12.10 风险

- **单副本限流**：mcp-gateway 扩到 2 副本时限流变成「每副本 5 rps」；要真正全局
  限流需把 bucket 移到 Redis（或 ingress 层）。
- **撤销检查有 30s 本地缓存**：命中不查 PG，miss 才查 `oauth_tokens`（PK 索引）；
  PG 不可用时仍 fail-closed（503），但正常抖动不会放大成每个请求都打 PG。
  代价是 `/oauth/revoke` 最多 30s 才在本网关生效（`TokenCache.TTLMillis`）。
- **`authorize` 登录暴力破解**：P1 只有最简登录页，没有失败计数/验证码，建议 ingress
  层对 `/oauth/authorize` 加限流。
- **联系人展示名依赖 identity-rpc**：`list_contacts` 多一次 `GetUsersByIDs`；identity-rpc
  不可用时该 tool 失败（其他 tool 不受影响）。
- **旧数据**：public id 投影不可用的历史消息/群会在 MCP 输出中被丢弃（不会回退内部 id）。

## 13. 待定

- Agent 是否需要独立的"能力标签"检索（P2 再定）；
- `send_task` 是否引入独立任务表，还是复用消息 + 状态机；
- Agent 是否需要多设备/多会话（当前按单账号）。

## 14. 用户能力对齐（issue #715）

对 Agents IM web 与 Agent Mail web 的用户能力做了逐项审计，见
[mcp-user-capability-audit.md](mcp-user-capability-audit.md)（含每项 Web 入口、
后端支持、MCP 覆盖与决策）。#715 新增：

- 个人资料：`get_my_profile`、`update_my_profile`、`update_my_avatar`（`mcp:agent.manage`，
  已加入默认 Agent scope）；`get_user_profile`、`get_user_by_email`（`mcp:contact.read`）；
- 好友：`get_friendship`、`delete_friend`；
- 群：`create_group`（持久群）、`get_group`、`update_group`、`add_group_member`、
  `leave_group`、`kick_group_member`（既有临时群/invite 工具保留）；
- 媒体：`create_upload_intent`、`complete_upload`、`get_media_url`（图片/文件消息与头像；
  media-rpc 的 owner 解析接受 `agt_`；消息投影带 `media_url`/`media_url_expires_at`）；
- Agent Mail 只读计费：`get_mail_plans`、`get_mail_order`（订单归属校验并剥离买家/支付链接；
  **不下单、不支付**，mailpay 下单仍只在人类 mail-web）。

mcp-gateway 新增可选 `ResourceRPC` 与 `Mailpay` 配置；未配置时相关工具显式失败。
agent-facing REST 仍只有 `/api/mail/v1`。人类登录/密码/2FA/passkey、管理后台、
真实支付审批、`/api/feedback` 人类反馈流程与 #716 的组织/邮箱共享均不在本 issue 范围。
