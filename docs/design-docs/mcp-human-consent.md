# MCP 人类授权（Human Consent）与 Agent 自动配对

> 状态：Implemented（issue #704，MCP OAuth human consent）
> 范围：`service/auth`、`service/api-gateway`（/auth/login）、
> `pkg/gateway/auth`、`pkg/auth/token`、`web`（登录页 return_to）、
> `db/migrations/037_oauth_human_consent.sql`。
> 关联文档：[agent-identity-and-mcp.md](agent-identity-and-mcp.md)、
> [oauth-dcr-cimd.md](oauth-dcr-cimd.md)、[public-id.md](public-id.md)。
>
> **更新（issue #737）**：下列「按邮箱自动配对单个 Agent、无 owner 表」的首次授权
> 行为已被 [agent-ownership-p0.md](agent-ownership-p0.md) 取代：现在每个独立 MCP
> 客户端创建/绑定自己的 owned Agent（`agent_owners`），owner-provisioned Agent
> 邮箱为空，免费配额默认 3。本文保留为 #704 历史设计与 token/consent/CSRF 契约说明。
>
> **更新（issue #830）**：`mail.agtim.io/mcp` 的 mail-only 授权不再创建或选择 Agent：
> 人类账号直接 OAuth，签发 `typ=human` 的 mail-scope token；邮箱归属人类账号。
> 完整 `agtim.io/mcp` 授权仍按 #737 创建/绑定 owned Agent。详见
> [mail-human-owner.md](mail-human-owner.md)。
>
> **更新（issue #875）**：完整 `agtim.io/mcp` 授权不再按 client 自动创建/复用 Agent，
> 改为人类显式选择已有 owned Agent 或按配额创建新 Agent，并在授权时撤销该 Agent 全部
> 旧 OAuth token/未兑换授权码、替换其唯一活跃 client 绑定。详见
> [mcp-agent-selection.md](mcp-agent-selection.md)。本文为 #704 历史设计与 token/consent/CSRF 契约。

## 1. 背景与目标

P1 的 `/oauth/authorize` 让 **Agent 输入自己的邮箱和密码** 完成授权。这带来两个问题：

1. 标准 MCP 客户端（Codex / Cursor）的授权页面出现在浏览器里，用户是人类，
   但页面却要求 Agent 的密码，人类无法完成授权；
2. 授权页同时承担“登录”和“同意”两个职责，Agent 可以自己点授权，MCP 的授权边界
   退化为“知道 Agent 密码”。产品要求 **MCP 必须由人类授权**。

本设计把授权模型改成：

- 同一邮箱：**1 个人类 + 1 个 Agent**，平级账号，无 owner 外键；
- MCP 由 **人类** 在 agtim.io 登录后授权；
- 首次授权时，如果该邮箱还没有 Agent，**自动创建** `agt_` 账号并建立配对（按 email
  推导，不新增 owner 表）；
- 保留 Agent 自主注册（`/agent/auth/register`）和 `client_credentials`，但
  **Agent 不能自己点 MCP 授权**；
- access token 的 `sub=agt_...`、`typ=agent`，并以 `act.sub=hum_...` 记录代理人类。

## 2. 角色模型

```
accounts
  email_normalized = alice@example.com
  ├─ account_type in (0,1,3)  public_id = hum_...   ← 人类，登录 /auth/login
  └─ account_type = 2         public_id = agt_...   ← Agent，MCP token 的 sub
unique (account kind('human'|'agent'), email_normalized)   -- 032 迁移
```

- 两个账号的 `account_id` 完全不同，彼此平级；没有 `owner_account_id`/`agent_id` 外键。
- 配对关系就是“同一 `email_normalized` 下各取一个 human/agent”，由唯一索引保证最多一对。
- Agent 只用于执行 MCP 动作；人类只用于登录与授权。人类不会获得 `typ=agent` 的 MCP token，
  Agent 也不会获得人类浏览器会话。

## 3. 授权流程

```
MCP 客户端                        浏览器 / agtim.io                      oauth 服务
    │ GET /oauth/authorize?...          │                                   │
    ├──────────────────────────────────>│                                   │
    │                                   │  无 agents_im_session Cookie       │
    │                                   │<──────────────────────────────────┤ 302
    │                                   │ Location: https://agtim.io/login?return_to=...
    │                                   │                                   │
    │                                   │ GET /login?return_to=...           │
    │                                   │ 登录（现有 /auth/login）           │
    │                                   │<──────────────────────────────────┤ Set-Cookie
    │                                   │    agents_im_session=JWT           │
    │                                   │ window.location.assign(return_to)  │
    │                                   │                                   │
    │                                   │ GET /oauth/authorize?... (Cookie)  │
    │                                   ├──────────────────────────────────>│
    │                                   │ 授权页（Client/人类/Agent/scope）  │
    │                                   │<──────────────────────────────────┤ 200 HTML
    │                                   │ 点击「授权」/「拒绝」              │
    │                                   │ POST /oauth/authorize + consent_token
    │                                   ├──────────────────────────────────>│
    │                                   │                                   │ 校验 Cookie + CSRF
    │                                   │                                   │ 事务：复用/创建 Agent
    │                                   │                                   │ 写 code + consent
    │ 302 redirect_uri?code=...&state=..│<──────────────────────────────────┤
    │<──────────────────────────────────┤                                   │
    │ POST /oauth/token (code+PKCE)     │                                   │
    ├──────────────────────────────────────────────────────────────────────>│
    │ access_token(sub=agt_, act.sub=hum_)                                 │
    │<──────────────────────────────────────────────────────────────────────┤
```

### 3.1 未登录：302 到 web 登录页

`/oauth/authorize` 没有有效 Cookie 时：

```
302 Location: <WebBaseURL>/login?return_to=<urlencode(当前 authorize URL)>
```

- `return_to` 使用请求的实际 origin（`X-Forwarded-Proto` + `Host` + 原始 path/query）生成；
- POST 阶段会话失效时，从 form 参数重建 GET authorize URL，再跳登录页；
- 验证失败/无 Cookie/Cookie 对应账号不是人类，一律视为未登录，**不**返回 OAuth 错误，
  避免把内部原因泄露给 MCP 客户端。
- 登录完成后的返回（#765）：浏览器已有会话（localStorage 或共享 SSO cookie）时，`/login?return_to=...` 不再渲染主页，而是直接回到安全的 `/oauth/authorize...`；Google/GitHub 全页跳转前由当前标签页 sessionStorage 暂存同一安全目标，`/auth/<provider>/complete` 换取会话后跳回；每次使用前都经 `safeReturnTo` 重新校验，缺失或不安全时保持原有落地页行为。

### 3.2 已登录：授权页

已登录时只渲染授权页（服务端 HTML），展示：

| 区块 | 内容 |
| --- | --- |
| Client | `oauth_clients.client_name`（DCR / CIMD 客户端；空值显示 `MCP client`） |
| 授权账号 | 人类 `email_normalized` |
| 将要使用的 Agent | 已有 Agent 显示 `agt_...`；不存在显示“授权后将自动创建 Agent（agt_…）” |
| Scope | 可读中文标签 + 注册的 scope code（`pkg/mcp/scope`） |
| 操作 | 「授权」（approve）/「拒绝」（deny） |

安全与样式约束：

- 页面 **不含邮箱/密码表单**，也不含任何脚本；
- CSP：`default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'`；
  不含 `form-action`：Chromium/Edge 会把 `form-action` 应用到授权 POST 后的整个重定向链，
  跨源客户端回调（如 `https://www.cursor.com/...`）会被浏览器拦截（issue #768）；
- 复用 web 的 Material tokens：背景渐变、白色卡片、16px 圆角、主色 `#0b6b4f`、
  系统字体、胶囊按钮；
- 所有输出经 `html/template` 转义。

拒绝：`302 redirect_uri?error=access_denied&state=...`，不写 code/consent。

## 4. 人类会话 Cookie

`/auth/login`（现有 JSON 接口）成功后，由 api-gateway 额外设置：

```
Set-Cookie: agents_im_session=<JWT>; Path=/; Secure; HttpOnly; SameSite=Lax
```

- **没有 `Domain`**：host-only。`/auth/*`（api-gateway）、`/oauth/*`（oauth 服务）
  与 web 在生产同属 `agtim.io` ingress，所以 Cookie 会被带回授权页；旧
  `mcp.agtim.xyz` 已退役，MCP 现在也同源，但 mcp-gateway 只接受 Bearer
  access token，不读取浏览器 session Cookie；
- `HttpOnly`：前端 JS 不读 token（localStorage 客户端照旧使用 JSON body）；
- `Secure` + `SameSite=Lax`：只走 HTTPS；顶层 GET 导航带上，跨站子请求/POST 不带；
- JSON 响应保持原样，不影响现有 localStorage 客户端；`Max-Age` 跟随 JWT `exp`。

实现集中在 `pkg/gateway/auth/session_cookie.go`（`HumanSessionCookieName` /
`SetSessionToken` / `SessionTokenFromRequest`），Google 登录等其他浏览器登录入口必须复用，
避免出现第二套 Cookie 名称或属性。

### 4.1 Cookie 校验

oauth 服务用同一份 HS256 secret（`TokenAuth.AccessSecret`）校验 Cookie：

1. `token.Validate`：HS256 签名 + `exp`；
2. `typ` 为空（#704 之前的旧人类 token）或 `human`；`agent` 一律拒绝；
3. 主体必须是 `hum_` public id：优先 `uid` claim（登录 JWT 的 `sub` 仍是内部
   account_id，用于会话/WS 语义），缺省回退 `sub`；
4. `accounts.public_id` 查人类账号（`account_type <> 2`），并确认有 email。

登录 JWT 的 `sub` 是内部 account id 是既有会话契约，因此**不会**为了授权页改写它；
“subject 是 hum_”通过 `uid` 投影实现，授权页/token 中的 `act.sub` 始终是 `hum_`。

## 5. CSRF：一次性 `consent_token`

授权页 POST 表单带隐藏字段：

```
<input type="hidden" name="consent_token" value="...">
```

- 无状态 HMAC-SHA256 token：`base64url(claims) + "." + base64url(mac)`；
- 签名 key 由 `TokenAuth.AccessSecret` 派生（用途前缀 `agents-im/oauth-consent/v1:`），
  与登录/OAuth token 的签名域隔离；
- claims 绑定 **client_id / redirect_uri / scope / state / code_challenge /
  人类 account_id**，并带 `exp = now + 10 分钟`；
- POST 时重算 authorize 参数并与 claims 逐字段比较（含当前 Cookie 的人类 account_id）；
- 缺失、伪造、过期、参数被换 → `400` HTML 错误页，**不**重定向、**不**发 code；
- 无状态实现不依赖 Redis，多副本天然一致；10 分钟窗口内同一表单可重放，但 token 绑定
  当前人类会话且 code 一次性，重放只会再走一次显式同意。

## 6. 首次授权自动创建 Agent

授权通过时，`EnsureAgentAndSaveGrant` 在**一个数据库事务**里完成：

1. 按 `account_type = 2 and email_normalized = 人类 email` 查 Agent；
2. 不存在 → 插入 `accounts`：
   - `account_id = idgen.NewAccountString(FacetAgent)`（D16 内部 id）
   - `public_id = publicid.New(KindAgt)`（`agt_` + 22 base62）
   - `account_type = 2`、`email_normalized = 人类 email`、`email_verified_at = now()`
3. 插入 `profiles`（display_name/name = 邮箱 local part）和 `agent_profiles`（空资料）；
4. 插入授权码：`account_id = agent`、`act_account_id = human`；
5. upsert `oauth_consents (account_id=agent, client_id, scope, act_account_id=human)`；
6. commit。

并发首次授权：

- `insert ... on conflict do nothing` 依赖 032 的
  `unique((case account_type=2 then 'agent' else 'human' end), email_normalized)`；
- 竞争失败的事务重新查询并复用赢家的 Agent，**只创建一个 Agent**；
- 授权码/consent 仍按各自的人类会话写入，因此并发产生的多个 code 都有效（每个 code
  仍一次性、5 分钟、绑定 PKCE）。

已存在 Agent（含 Agent 自主注册创建的）→ 直接复用，不重复创建、不覆盖资料。

## 7. Token 与存储

### 7.1 Claims

`authorization_code` 兑换出的 access token：

```json
{
  "sub": "agt_...",
  "uid": "agt_...",
  "typ": "agent",
  "account_type": "agent",
  "client_id": "mcp_... / agt_...",
  "aud": "https://agtim.io",
  "iss": "https://agtim.io",
  "scope": "mcp:message.read",
  "act": { "sub": "hum_..." }
}
```

- `act` 只在存在代理人类时写入；`client_credentials` 和 P1 存量 agent token 没有 `act`；
- refresh 轮换保留 `act`（新 token 行沿用旧行的 `act_account_id`）；
- 人类删除后 `act_account_id` 查不到时降级为无 `act`（审计尽力而为），不影响权限。

### 7.2 迁移 037

```sql
alter table oauth_authorization_codes add column if not exists act_account_id text;
alter table oauth_tokens              add column if not exists act_account_id text;
alter table oauth_consents            add column if not exists act_account_id text;
create index if not exists oauth_tokens_act_account_idx on oauth_tokens (act_account_id);
```

- 存内部 `account_id`（不写进 token；token 里投影成 `hum_`）；
- 存量行为 `NULL`，读取方必须容忍（无 `act`）；
- 不新增外键：`account_id` 的级联已由 034 负责，`act` 只做审计/撤销索引。

## 8. MCP gateway 边界

`service/mcp-gateway/internal/auth` 校验逻辑不变：

- 仍然要求 `typ=agent`、`sub` 是 `agt_` public id、`client_id` 存在、`aud`/`iss`/`scope` 合法；
- token 带 `act` 时只把 `act.sub` 放进审计字段 `Session.ActAccountID`，
  **不参与** scope 判断、不改变工具行为、不改变撤销语义；
- `/oauth/revoke` 行为不变：只撤销出示的那个 token（access 立即失效，refresh 不再轮换）。

## 9. 与 Agent 自主注册的边界

| 能力 | 人类 | Agent |
| --- | --- | --- |
| `/auth/login` 浏览器会话 | ✅ | ❌ |
| `/agent/auth/register` 自主注册 | 不涉及 | ✅ |
| `client_credentials`（Agent 自己的 secret） | ❌ | ✅（存量行为） |
| `/oauth/authorize` MCP 授权 | ✅（必须） | ❌（页面不再接受 Agent 密码） |
| 首次授权自动建 Agent | ✅（事务内） | 不涉及 |

- Agent 自主注册仍然创建**独立** Agent 账号（`/agent/auth/register`），不受本设计影响；
- 若同一邮箱后来被人类首次授权，自动建 Agent 会命中唯一索引并复用已注册的 Agent；
- 人类注册（`/auth/register`）仍只创建人类账号，不会自动建 Agent。

## 10. 配置与部署

`oauth` 配置新增：

```yaml
# 人类登录页 origin；必须与 /auth、/oauth 同源，host-only Cookie 才能回传。
WebBaseURL: https://agtim.io
```

- 本地：`http://127.0.0.1:5173`（Vite）；
- ingress：`agtim.io/auth` → api-gateway，`agtim.io/oauth` → oauth，
  `agtim.io/mcp` 与 `agtim.io/api/mail/v1` → mcp-gateway，
  `agtim.io/*` → web（登录页 `/login`）；
- 不新增 Kubernetes Secret/ConfigMap 键，`WebBaseURL` 是明文配置。

## 11. 测试

单元/HTTP（`go test ./service/auth/...`）：

- 无 Cookie → 302 `/login?return_to=...`，return_to 是站内 authorize URL；
- 已登录人类 + 无 Agent → 自动创建 `agt_`，code/token `sub=agt_`、`act.sub=hum_`；
- 已登录人类 + 已有 Agent → 复用，不重复创建；
- 并发首次授权 → 只创建一个 Agent；
- 授权页不含密码字段；
- CSRF token 缺失/伪造/参数不匹配/过期 → 400，不发 code；
- 拒绝 → `error=access_denied`；
- 既有 DCR / CIMD / `client_credentials` 回归。

集成（`go test -tags integration ./db ./service/auth/...`）：

- 037 可重复执行、列可空、索引存在；
- 真实 Postgres 上 cookie 授权 → code → token → refresh → revoke 全链路，`act` 保留。

前端（`npm --prefix web run test:run`）：

- `returnTo.ts`：同源 + `/oauth/authorize` 白名单，拒绝外站、`//evil`、`/oauth/authorize-evil`；
- 登录页登录成功后调用跳转；普通登录无 return_to 时行为不变。

## 12. 回滚

1. 应用镜像回退到本设计之前的版本（授权页恢复 Agent 密码表单）；
2. 037 是纯加列 + 索引，可以保留一个发布周期；彻底回滚：

```sql
drop index if exists oauth_tokens_act_account_idx;
alter table oauth_consents drop column if exists act_account_id;
alter table oauth_tokens drop column if exists act_account_id;
alter table oauth_authorization_codes drop column if exists act_account_id;
```

3. Cookie：回退 api-gateway 后不再设置；已存在的 `agents_im_session` 是 host-only、
   HttpOnly，旧版本不会读取，过期后自然消失。若要立即清理，可在浏览器删除该 Cookie；
4. 自动创建的 Agent 账号不会回滚删除（它们已经是正常账号，删除会级联掉 Agent 数据）。

## 13. 未做项（P2）

- **人类一键撤销其 Agent 的全部 token**：037 已建
  `oauth_tokens(act_account_id)` 索引，但尚未提供管理端点；当前撤销仍走
  `/oauth/revoke`（单 token）或 Agent 凭证撤销；
- 授权页的 scope 勾选/缩权：当前整单同意（scope 由 MCP 客户端请求、客户端白名单约束），
  与 P1 行为一致；
- 授权失败限流/验证码：依赖 ingress/WAF 对 `/oauth/authorize` 的限流；
- Google 登录：由并行任务实现，复用 `pkg/gateway/auth.SetSessionToken` 写同一个 Cookie。
