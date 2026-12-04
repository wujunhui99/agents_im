# OAuth：动态客户端注册（DCR）与 Client ID Metadata Document（CIMD）

> 状态：Implemented（issue #704，OAuth 2.1 AS）
> 范围：`service/identity/oauth`、`db/migrations/035_oauth_dynamic_clients.sql`、
> `pkg/mcp/oauthmeta`。MCP Gateway 不需要改动（只校验 access token）。
> 关联文档：[agent-identity-and-mcp.md](agent-identity-and-mcp.md)。

## 1. 背景与目标

P1 的 OAuth AS 只支持两类「预置客户端」：

- Agent 自己的 client（`client_id = agt_...`，secret 在 `agent_credentials`）；
- 运维显式把 `redirect_uris` 写进 `oauth_clients` 的授权码客户端。

Codex CLI 连接 `https://mcp.agtim.xyz/mcp` 时先读 RFC 9728 protected-resource
metadata，再读 RFC 8414 AS metadata，然后按 MCP 授权规范做 **动态客户端注册**。
旧 AS metadata 没有 `registration_endpoint`，于是 Codex 报：

```
Dynamic client registration not supported
```

本设计同时支持两条标准路径：

1. **DCR（RFC 7591）**：`POST /oauth/register`，客户端自注册，拿到
   `client_id`（public client 可选 `client_secret`）；
2. **CIMD（Client ID Metadata Document）**：客户端把 `client_id` 设为一个 HTTPS
   URL，AS 直接拉取该 URL 上的 JSON 元数据，无需注册。

目标：

- Codex / Claude / Cursor 等标准 MCP 客户端无需人工预置即可完成
  authorize → token；
- public client 走 PKCE S256，confidential client 仍可用 secret；
- 现有 Agent `client_credentials` / `authorization_code` 行为不变；
- 迁移在线、幂等、可回滚。

## 2. 端点与元数据

| 端点 | 方法 | 说明 |
| --- | --- | --- |
| `/.well-known/oauth-authorization-server` | GET | RFC 8414；新增 `registration_endpoint`、`client_id_metadata_document_supported=true`、auth method `none` |
| `/.well-known/oauth-protected-resource` | GET | RFC 9728，不变 |
| `/oauth/register` | POST | RFC 7591 动态注册 |
| `/oauth/authorize` | GET/POST | 登录 + scope 同意 + PKCE（不变的表单） |
| `/oauth/token` | POST | `authorization_code` / `refresh_token` / `client_credentials` |
| `/oauth/revoke` | POST | RFC 7009，支持 public client |

AS metadata 新增字段：

```json
{
  "registration_endpoint": "https://agtim.xyz/oauth/register",
  "client_id_metadata_document_supported": true,
  "token_endpoint_auth_methods_supported": [
    "none", "client_secret_basic", "client_secret_post"
  ]
}
```

## 3. DCR（RFC 7591）

### 3.1 请求

`POST /oauth/register`，`Content-Type: application/json`，body ≤ 64 KiB：

```json
{
  "redirect_uris": ["http://127.0.0.1:1455/callback"],
  "client_name": "Codex CLI",
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "none",
  "scope": "mcp:message.read mcp:message.write",
  "client_uri": "https://example.com/app",
  "logo_uri": "https://example.com/logo.png",
  "software_id": "codex-cli"
}
```

| 字段 | 必填 | 默认 | 约束 |
| --- | --- | --- | --- |
| `redirect_uris` | 是 | — | 1–10 个；必须 `https`，或 `http` + loopback（`127.0.0.1` / `localhost` / `[::1]`，端口任意，RFC 8252）；禁止 fragment / userinfo |
| `client_name` | 否 | `""` | ≤ 512 字符 |
| `grant_types` | 否 | `["authorization_code"]` | 只允许 `authorization_code`、`refresh_token`，且必须包含 `authorization_code` |
| `response_types` | 否 | `["code"]` | 只允许 `code` |
| `token_endpoint_auth_method` | 否 | `none` | `none` / `client_secret_basic` / `client_secret_post` |
| `scope` | 否 | 全部支持的 MCP scope | 每个值必须在 `pkg/mcp/scope` 注册表内 |
| `client_uri` / `logo_uri` | 否 | `""` | 绝对 http(s) URI，≤ 512 字符 |
| `software_id` | 否 | `""` | ≤ 512 字符 |

`scope` 缺省为全部 `scope.All`：真正的授权边界仍然是用户在 authorize 页勾选的
scope（`oauth_consents`）+ 用户所属 Agent 的身份，而不是注册时声明的集合。

### 3.2 响应

`201 Created`，`Cache-Control: no-store`：

```json
{
  "client_id": "mcp_<43 base64url chars>",
  "client_secret": "mcps_<43 base64url chars>",
  "client_id_issued_at": 1767225600,
  "client_secret_expires_at": 0,
  "redirect_uris": ["http://127.0.0.1:1455/callback"],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "none",
  "scope": "mcp:message.read mcp:message.write",
  "client_name": "Codex CLI",
  "client_uri": "https://example.com/app",
  "logo_uri": "https://example.com/logo.png",
  "software_id": "codex-cli"
}
```

- `client_id` = `mcp_` + 32 字节 `crypto/rand` 的 base64url（与 `pkg/publicid`
  同样的随机/编码风格，但独立前缀表示「OAuth 动态客户端」）。
- `token_endpoint_auth_method != none` 时返回一次 `client_secret`（`mcps_...`）；
  DB 只存 bcrypt 哈希（`oauth_clients.client_secret_hash`），之后无法再取回。
- `client_secret_expires_at = 0` 表示不过期（直到被撤销/删除）。
- public client（`none`）不返回 `client_secret` / `client_secret_expires_at`。

### 3.3 错误

RFC 7591 §3.2.2 格式，HTTP 400（注册体非法）或 500：

```json
{"error": "invalid_redirect_uri", "error_description": "redirect_uri \"...\" must use https, or http on a loopback host"}
```

| error | 触发 |
| --- | --- |
| `invalid_redirect_uri` | 缺失、超过 10 个、非 https 且非 loopback、带 fragment |
| `invalid_client_metadata` | grant/response type、auth method、scope、client_uri/logo_uri 非法，JSON 解码失败 |
| `server_error` | 持久化失败（不泄露 SQL 细节） |

## 4. CIMD（Client ID Metadata Document）

### 4.1 client_id

`client_id` 必须是一个 **HTTPS URL**（无 userinfo、无 fragment），例如：

```
https://client.example.com/oauth/client.json
```

authorize 与 token 端点只要发现 `client_id` 是 HTTPS URL，就拉取该文档，而不是查
`oauth_clients`。文档字段（RFC 7591 客户端元数据子集）：

```json
{
  "client_id": "https://client.example.com/oauth/client.json",
  "client_name": "Example MCP Client",
  "redirect_uris": ["http://127.0.0.1:33418/callback"],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "none",
  "scope": "mcp:message.read",
  "client_uri": "https://client.example.com",
  "logo_uri": "https://client.example.com/logo.png",
  "software_id": "example-client"
}
```

校验规则（任一失败即 fail-closed）：

- `client_id` 必须与文档 URL **逐字节相等**；
- `token_endpoint_auth_method` 缺省/必须为 `none`（CIMD 是 public client）；
- `redirect_uris` 非空，且每个都通过与 DCR 相同的 https/loopback 校验；
  authorize 的 `redirect_uri` 必须在该白名单内；
- `grant_types` 缺省 `["authorization_code"]`，只允许 `authorization_code` /
  `refresh_token`，必须包含 `authorization_code`；
- `response_types` 缺省 `["code"]`，只允许 `code`；
- `scope` 缺省为全部支持的 MCP scope；显式值必须都在注册表内。

解析成功后，AS 把这份元数据 upsert 进 `oauth_clients`（`source='cimd'`，
`account_id=NULL`），使授权码 / token / consent 的外键仍然成立；文档本身仍是
权威来源，缓存过期后会重新拉取并覆盖元数据。`ON CONFLICT ... WHERE source='cimd'`
保证 CIMD URL 永远不会覆盖同名的 Agent / DCR client。

### 4.2 拉取安全（SSRF / redirect / 体积）

| 控制 | 值 |
| --- | --- |
| 协议 | 只允许 `https`；`http` 的 `client_id` 按普通 client 查库，返回 unknown client |
| DNS/IP | 在 `net.Dialer.Control` 中对**实际连接地址**做检查：拒绝 loopback、RFC1918、link-local、ULA、CGNAT、benchmarking、TEST-NET、组播、0.0.0.0/8、240/4 等 |
| 代理 | `Proxy=nil`：环境代理会让地址检查只看到代理，故禁用 |
| 重定向 | 最多 3 次，每次必须仍是 https，并重新走地址检查 |
| 超时 | 单次 5s（context + client timeout + TLS/响应头超时） |
| 体积 | 响应体 ≤ 64 KiB |
| Content-Type | 必须是 `application/json` |
| 状态码 | 必须 200 |
| 失败处理 | 任何网络/解析/校验失败 → authorize 400 / token `invalid_client`，不使用过期缓存 |
| 缓存 | 成功结果内存缓存 5 分钟（`cimdResolver`，并发安全）；过期后重新拉取 |

> 说明：地址检查发生在 dial 阶段而不是 URL 解析阶段，因此 DNS rebinding 在连接
> 建立时仍会被拒绝。

## 5. authorize / token 流程

### 5.1 客户端分类

| source | `token_endpoint_auth_method` | token 端点认证 | 允许的 grant |
| --- | --- | --- | --- |
| `agent` | `client_secret_basic` / `client_secret_post`（secret 在 `agent_credentials`） | secret | `client_credentials`、`authorization_code`、`refresh_token` |
| `dcr` | `none` | 无 secret，PKCE | `authorization_code`、`refresh_token` |
| `dcr` | `client_secret_basic` / `client_secret_post` | secret（`oauth_clients.client_secret_hash`） | `authorization_code`、`refresh_token` |
| `cimd` | `none` | 无 secret，PKCE | `authorization_code`、`refresh_token` |

`client_credentials` 只允许 `source='agent'`；DCR/CIMD 客户端即使拿到 client_id
也无法使用它。

Agent client 必须在注册 / 轮换 `agent_credentials` 的同一事务内 upsert
`oauth_clients`（`source='agent'`、`client_secret_post`、
`["client_credentials"]`），否则 `oauth_tokens.client_id` 外键会让换 token 500。
迁移 `039_oauth_agent_client_backfill.sql` 幂等回填 034 之后注册/轮换留下的缺失
行；回填/运行时的 upsert 都以 `where source='agent'` / `on conflict do nothing`
保护已有的 DCR/CIMD 行。

### 5.2 authorize

1. `client_id` 是 HTTPS URL → CIMD 拉取/缓存；否则查 `oauth_clients`；
2. 拒绝 revoked client；要求 `grant_types` 含 `authorization_code`；
3. `redirect_uri` 必须精确匹配白名单，且通过 https/loopback 校验；
4. `response_type=code`；**所有客户端都要求 PKCE S256**（包括 confidential）；
5. scope 缺省取 client 注册 scope，且必须是其子集；
6. 授权页保持现有 Agent 登录表单（email/password）。登录成功后：
   - `source='agent'` 且 `account_id` 非空：仍校验「只能由 client 所属 Agent 授权」；
   - DCR/CIMD（`account_id` 为空）：任意已验证 Agent 都可以授权，授权身份记录在
     code / token / consent 的 `account_id` 上；
7. 写入 `oauth_authorization_codes`（只存 code 的 sha256）并重定向回
   `redirect_uri?code=...&state=...`。

### 5.3 token

`authorization_code`：

- `authenticateOAuthClient` 先解析 client（CIMD 走缓存），再按 auth method 校验：
  - `none`：不要求 secret；
  - 其他：Agent client 校验 `agent_credentials.secret_hash`，DCR 校验
    `oauth_clients.client_secret_hash`（bcrypt）；
- code 必须未使用、未过期、`client_id` / `redirect_uri` 匹配、PKCE 校验通过；
- scope 必须是 client 注册 scope 的子集；
- 原子消费 code 并写入 access + refresh token（只存 hash）。

`refresh_token`：同样的 client 认证规则；只允许收窄 scope；轮换旧 refresh token。

`client_credentials`：仍走 `agent_credentials` + `source='agent'` 校验，不签发
refresh token。

`/oauth/revoke` 同样支持 public client（只凭 `client_id`），未知 token / 他人
token 仍返回 200。

## 6. 数据库：迁移 035

`db/migrations/035_oauth_dynamic_clients.sql`（幂等）：

| 变更 | 说明 |
| --- | --- |
| 删除 `oauth_clients_client_id_fkey` | `client_id` 不再外键到 `agent_credentials`（DCR/CIMD 不是 Agent） |
| `account_id` → nullable | 动态客户端注册时不属于任何 Agent |
| `client_secret_hash text` | DCR confidential client secret 的 bcrypt 哈希 |
| `client_uri` / `logo_uri` / `software_id text` | RFC 7591 展示元数据 |
| `registration_access_token_hash text` | RFC 7592 预留（本次不签发） |
| `source text not null default 'agent'` | `agent` / `dcr` / `cimd`；存量行回填 `agent` |
| auth method check 增加 `none` | public client + PKCE |
| `oauth_clients_source_idx` | 运营查询 |

存量 Agent 行原样保留（`account_id`、`grant_types`、`scopes` 不变）。

### 回滚

先下线 oauth 服务，然后：

```sql
delete from oauth_clients where source in ('dcr', 'cimd');
alter table oauth_clients drop constraint if exists oauth_clients_source_check;
alter table oauth_clients drop column if exists source;
alter table oauth_clients drop column if exists registration_access_token_hash;
alter table oauth_clients drop column if exists software_id;
alter table oauth_clients drop column if exists logo_uri;
alter table oauth_clients drop column if exists client_uri;
alter table oauth_clients drop column if exists client_secret_hash;
alter table oauth_clients drop constraint if exists oauth_clients_auth_method_check;
alter table oauth_clients add constraint oauth_clients_auth_method_check
  check (token_endpoint_auth_method in ('client_secret_basic', 'client_secret_post'));
-- 仅当已无 account_id 为 null 的行：
alter table oauth_clients alter column account_id set not null;
alter table oauth_clients add constraint oauth_clients_client_id_fkey
  foreign key (client_id) references agent_credentials(client_id) on delete cascade;
```

回滚不触碰 `agent_credentials` / `accounts` / 已签发的 token。

## 7. Codex 接入示例

Codex 会自动 discovery，通常不需要手工操作；下面是可以逐条复现的 curl 流程。

1. 发现 AS：

```bash
curl -s https://agtim.xyz/.well-known/oauth-authorization-server | jq .
# registration_endpoint = https://agtim.xyz/oauth/register
# client_id_metadata_document_supported = true
```

2. 注册（Codex 风格：loopback redirect + public client）：

```bash
curl -s -X POST https://agtim.xyz/oauth/register \
  -H 'Content-Type: application/json' \
  -d '{
    "redirect_uris": ["http://127.0.0.1:1455/callback"],
    "client_name": "Codex CLI",
    "grant_types": ["authorization_code", "refresh_token"],
    "response_types": ["code"],
    "token_endpoint_auth_method": "none"
  }' | jq .
```

3. 浏览器打开（PKCE 的 `code_challenge = base64url(sha256(verifier))`）：

```
https://agtim.xyz/oauth/authorize?response_type=code
  &client_id=mcp_...
  &redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback
  &scope=mcp%3Amessage.read
  &state=...
  &code_challenge=...
  &code_challenge_method=S256
```

4. 用 Agent 的 email/password 登录并同意 scope，回调得到 `code`。

5. 换 token（public client 不带 secret）：

```bash
curl -s -X POST https://agtim.xyz/oauth/token \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  -d 'grant_type=authorization_code' \
  -d 'client_id=mcp_...' \
  -d 'code=...' \
  -d 'redirect_uri=http://127.0.0.1:1455/callback' \
  -d 'code_verifier=...' | jq .
```

6. 用 `access_token` 调 `https://mcp.agtim.xyz/mcp`。

CIMD 客户端把第 2 步换成「在自己的 HTTPS 域名发布 metadata 文档」，然后把
`client_id` 设为文档 URL 即可。

## 8. 测试

```bash
# 单元测试（含 Codex 风格 DCR → authorize → token、CIMD、SSRF、拒绝路径）
go test ./service/identity/oauth/... ./pkg/mcp/oauthmeta/... -count=1

# 真实 PG（需要已应用 001..035 的本地库）
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im_it \
  go test -tags integration ./db ./service/identity/oauth/... -count=1
```

关键用例：

- `TestDynamicClientRegistrationCodexStylePublicClient`：`http://127.0.0.1:1455/callback`
  + `token_endpoint_auth_method=none` → authorize(PKCE) → token（无 secret）→ refresh；
- `TestDynamicClientRegistrationConfidentialClient`：`client_secret_post`，secret 只
  返回一次、DB 存 bcrypt、错误/缺失 secret → `invalid_client`；
- `TestDynamicClientRegistrationRejectsInvalidMetadata`：http 非 loopback、fragment、
  client_credentials、implicit、未知 auth method/scope；
- `TestCIMDClientEndToEnd` / `TestCIMDCacheExpires`：文档校验 + 5 分钟缓存；
- `TestCIMDRejectsInvalidDocuments` / `TestCIMDRejectsRedirectOutsideDocument`；
- `TestCIMDRejectsUnsafeTargets` / `TestIsPublicIPRejectsInternalRanges`：SSRF；
- `TestDynamicClientFlowsAgainstPostgres`：真实 schema 下的 Codex 风格 E2E + CIMD；
- `TestOAuthFlowAgainstPostgres`：存量 Agent 的 client_credentials / authorization_code
  / refresh / revoke 回归。

## 9. 未做项与风险

未做（本期范围外）：

- RFC 7592 client configuration endpoint（`GET/PUT/DELETE /oauth/register/{client_id}`）
  与 registration access token：迁移已预留 `registration_access_token_hash`，但本次
  不签发、不暴露管理端点；
- DCR 的限流 / 验证码 / WAF：注册端点匿名可调用，生产需要在 ingress 或服务内加
  速率限制（当前只有 64 KiB body 上限和字段校验）；
- CIMD 失败结果不做负缓存（每次失败都会重新拉取，最多 5s）；
- CIMD 元数据签名（`software_statement` / JWT）未支持；
- 客户端密钥轮换、`client_secret_expires_at > 0` 未支持；
- 授权页不展示 `client_uri` / `logo_uri`，也不区分「已验证」客户端。

风险：

- **客户端名称伪造**：DCR 的 `client_name` 由客户端自报，CIMD 的名称来自其自己的
  文档；恶意客户端可冒充知名客户端诱导用户授权。当前缓解是 scope 同意 + Agent
  身份，长期应展示 `client_uri` 并维护可信客户端白名单。
- **DCR 泛滥**：匿名注册会增长 `oauth_clients` 表；需要生产限流/清理策略。
- **SSRF 边界**：地址检查覆盖直连 IP 与重定向；禁用代理。若未来引入 egress proxy，
  必须把目标 IP 传递给代理或在代理侧做同样的检查。
- **CIMD 可用性**：客户端文档不可达时授权失败（fail-closed）。对自建客户端建议同时
  注册 DCR 作为回退。
- **public client**：无 secret，安全边界是 PKCE S256 + 精确 redirect 白名单 + 短期
  code；不支持 DPoP / mTLS。
