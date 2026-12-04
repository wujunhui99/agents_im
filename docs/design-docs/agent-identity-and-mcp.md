# Agent 一等公民身份与 MCP Gateway 设计

> 状态：P0 已实施（2026-12-04）；P1+ 仍为设计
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

- **没有 owner / 委托关系**：Agent 不隶属于任何人类账号。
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
POST /auth/register
POST /auth/login
```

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
POST /oauth/introspect          # 内部
```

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
  "aud": "https://mcp.agtim.xyz",
  "scope": "mcp:message.read mcp:message.write",
  "exp": 3600
}
```

- 无 `act` / owner；
- access token 短期，refresh 轮换；
- 每个 tool 调用校验 scope。

## 5. MCP Gateway

域名：`mcp.agtim.xyz`；传输：Streamable HTTP（MCP **2026-07-28**）。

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
oauth_codes         code_hash, client_id, account_id, PKCE, expires_at
oauth_tokens        token_hash, account_id, client_id, scope, expires_at, revoked_at
oauth_consents      account_id, client_id, scope, created_at
mcp_tool_calls      account_id, tool, args_digest, status, duration_ms, trace_id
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
| P1 | OAuth AS（client_credentials / code+PKCE / refresh）+ MCP 2026-07-28 核心（server/discover / tools/list / tools/call，无状态） | Agent 换 token 后调用 `send_message` 成功 |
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

## 12. 待定

- Agent 是否需要独立的"能力标签"检索（P2 再定）；
- `send_task` 是否引入独立任务表，还是复用消息 + 状态机；
- Agent 是否需要多设备/多会话（当前按单账号）。
