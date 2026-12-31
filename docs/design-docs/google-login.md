# Google 登录（人类账号）

状态：Implemented（issue #704）
> 更新（#729）：普通用户的人类密码登录已移除；普通用户登录方式为邮箱验证码、Google、GitHub、Passkey。独立管理控制台保留仅限 admin 的密码登录（#749）。
> 下文提及“密码登录”的段落仅描述本设计落地时的背景，现有替代为邮箱验证码登录。
范围：`service/identity/oauth`（浏览器认证服务，端口 8089）、迁移 `036_account_identities.sql`、Web 登录页。

## 1. 背景与目标

人类账号此前只有 email + 密码登录。本设计新增 Google OIDC 登录：

- Google 返回的邮箱已经有**人类账号**时，直接登录并绑定 Google 身份，不新建账号；
- 没有人类账号时创建人类账号（`account_type=user`，`email_verified_at=now()`）；
- 同一邮箱的 **Agent 账号不受影响**，Google 身份绝不绑定到 Agent；
- 只有 Google 的 `email_verified=true` 才允许自动绑定/建号；
- 现有密码登录、Agent email 验证登录完全不变。

非目标：

- 不引入 Google 以外的 provider（表结构预留 `provider`，应用层目前只接受 `google`）；
- 不做 AdminConsole 改造；
- 不做 Google Workspace domain 限制、群组映射或 refresh token。

## 2. Google Console 配置（需要 lead 操作）

1. **OAuth consent screen**（External）：
   - App name、User support email、Developer contact；
   - Scopes：`openid`、`email`、`profile`（都不属于 sensitive scope，无需 Google 验证）；
   - 测试阶段把测试账号加入 Test users，或发布到 Production。
2. **Credentials → Create credentials → OAuth client ID → Web application**：
   - Authorized redirect URIs（逐字节匹配，含协议/端口/路径）：
     - 生产：`https://agtim.io/auth/google/callback`
     - 本地：`http://localhost:5173/auth/google/callback`（`npm run dev` 代理到 oauth:8089）
   - 不需要 Authorized JavaScript origins（服务端 Authorization Code flow）。
3. 把 client ID / secret 注入部署：
   - `GOOGLE_CLIENT_ID` → `deploy/k8s/configmap.yaml`（公开配置）；
   - `GOOGLE_CLIENT_SECRET` → `agents-im-secrets`（见 `deploy/k8s/secrets.example.yaml`）；
   - `GOOGLE_REDIRECT_URL` → configmap，必须与 Console 中的 URI 完全一致；
   - `GOOGLE_COMPLETE_URL` 可选，默认 `https://agtim.io/auth/google/complete`。
4. `AuthorizationURL` / `JWKS` / `token_endpoint` 通过 Google discovery
   （`https://accounts.google.com/.well-known/openid-configuration`）获取并缓存；
   无需在仓库写死证书。

未配置 `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` 时，三个 `/auth/google/*`
端点返回 `503 SERVICE_UNAVAILABLE`，密码登录不受影响。

## 3. 流程

```
浏览器                      oauth:8089                         Google
  | GET /auth/google/start       |                                 |
  |----------------------------->| state+nonce+PKCE 存 Redis 10m    |
  | 302 authorization_endpoint  |-------------------------------->|
  |<-----------------------------|                                 |
  |                     Google 登录/授权                            |
  | 302 /auth/google/callback?code&state                           |
  |----------------------------->|                                 |
  |                              | 校验 state（GETDEL 一次性）      |
  |                              | code+client_secret+verifier ---->|
  |                              |<--------------- id_token --------|
  |                              | discovery+JWKS 验签/iss/aud/exp/nonce
  |                              | 账号解析/绑定/建号               |
  |                              | 签发 JWT + 写 active session     |
  |                              | login code 存 Redis 60s          |
  | 302 /auth/google/complete?code=...                              |
  |<-----------------------------|                                 |
  | POST /auth/google/exchange {code}                               |
  |----------------------------->| GETDEL login code                |
  | {code:"OK",data:<同 /auth/login>}                               |
  |<-----------------------------|                                 |
```

### 3.1 `/auth/google/start`

- 生成 256-bit 随机 `state`、`nonce`、PKCE verifier（S256 challenge）；
- Redis 保存 `state -> {nonce, code_verifier}`，TTL **10 分钟**；
- 设置浏览器绑定 cookie `agtim_google_state`（HttpOnly、SameSite=Lax、Path=/auth/google），
  回调必须同时持有该 cookie；
- 302 到 discovery 的 `authorization_endpoint`，参数：
  `response_type=code`、`scope=openid email profile`、`state`、`nonce`、
  `code_challenge`/`code_challenge_method=S256`、`access_type=online`、
  `prompt=select_account`、`redirect_uri`。

### 3.2 `/auth/google/callback`

1. Google 返回 `error` → 302 `complete?error=access_denied`；
2. 缺 `code`/`state` → `invalid_request`；
3. state cookie 不匹配 → `invalid_state`（不消费 Redis state）；
4. Redis `GETDEL` state：不存在/已用过 → `invalid_state`；
5. token endpoint 交换（`client_secret` 只在服务端）；失败 → `google_unavailable`；
6. ID token 校验：
   - RS256 签名 + discovery 的 JWKS（缓存 1h，未知 kid 触发一次刷新）；
   - `iss` 等于 discovery issuer（兼容 Google 的 `accounts.google.com` 与
     `https://accounts.google.com` 两种拼写）；`aud` 包含 client_id；
   - `exp` 未过期（60s 时钟偏移）；`iat` 不在未来；
   - `nonce` 与本次 state 常量时间比较；
   - `email` 非空且格式合法；`email_verified=true`，否则 `email_unverified`；
7. 账号解析（见 §4）；
8. 签发与 `/auth/login` 相同的 JWT（`auth_provider=google`），写入 active session；
9. 生成 256-bit 一次性 login code，Redis TTL **60 秒**，302
   `https://agtim.io/auth/google/complete?code=...`。

JWT 本身不出现在 URL；SPA 用一次性 code 换取 token，避免 Referer/日志泄漏。

### 3.3 `POST /auth/google/exchange {code}`

- `GETDEL` login code：不存在/过期/重放 → `401 UNAUTHENTICATED`；
- 返回与 `/auth/login` 完全一致的 `{code,message,data}`，`data` 含
  `user_id`（`hum_` public id）、`email`、`display_name`、`account_type`、
  `avatar_*`、`token`、`expires_at`。

完成页（`web/src/pages/OAuthCompletePage.tsx`）对 `complete` 的三种输入都有
可读反馈，不会白屏：

| 输入 | 行为 |
| --- | --- |
| 无 `code` / 空 `code` | 直接显示“缺少登录凭证，请重新使用 Google 登录”，不请求 exchange |
| 格式非法的 `code`（截断/手改） | 直接显示“登录凭证无效，请重新使用 Google 登录”，不请求 exchange |
| 合法格式但已过期/重放 | exchange 返回 401，显示“登录凭证已过期，请重新使用 Google 登录” |
| 成功 | 一次性 code 换 session，`history.replaceState` 回 `/`，session 只写入当前 origin 的 localStorage |

`/auth/google/complete/`（带尾斜杠）也会被识别为完成页；这依赖 ingress 的
Prefix 规则与 web 的 history fallback，路由识别在 `App.tsx` 里做了尾斜杠归一化。

## 4. 账号合并规则

按顺序执行（`account_identities` 是唯一事实源）：

| 情况 | 行为 |
| --- | --- |
| `(provider=google, subject=sub)` 已存在 | 直接登录该 `account_id`；更新 identity 的 email/picture/last_login_at |
| 无 identity，按 `email + human` 找到人类账号，本地已验证 | 绑定 identity，登录；不新建账号 |
| 无 identity，按 `email + human` 找到人类账号，本地**未**验证 | 用 Google verified email 调 `SetAccountEmailVerified` 自动验证（记录日志），绑定 identity，登录 |
| 无 identity，且只有同邮箱 Agent | 新建人类账号（`account_type=user`、`email_verified_at=now()`），写 identity；**不触碰 Agent** |
| 无 identity，也没有任何同邮箱账号 | 新建人类账号（同上），写 identity |
| 无 identity，也没有同邮箱账号，但邮箱域为产品自有域（`agtsi.xyz`/`agenticim.xyz`/`agtim.io`/`agtrsi.xyz`，精确匹配） | 拒绝新建人类账号：回调错误码 `email_domain_blocked`（共享策略 `service/identity/accountpolicy`，#728）；已有账号/已绑定 identity 命中上方分支仍可登录 |
| 人类账号已绑定另一个 Google `sub` | 拒绝：`account_conflict`（不会静默改绑） |
| 同一邮箱并发建号 | `CreateUser` 返回 `AlreadyExists` 时回查人类账号再绑定 |
| 同一 `(provider, subject)` 并发绑定 | identity 唯一冲突时回查；同账号视为成功，不同账号视为冲突 |

约束：

- `unique(provider, subject)`：一个 Google 身份只属于一个账号；
- `unique(account_id, provider)`：一个账号在同一 provider 下最多一个身份；
- `index(provider, email)`：按 Google 邮箱排查绑定；
- `account_id` FK `accounts(account_id) ON DELETE CASCADE`；
- 应用层在绑定前校验 account kind 必须是 human，Agent 永远不会成为绑定目标。

自动验证只对“同邮箱、未验证”的人类账号生效；写库前会再比对账号邮箱，避免在
lookup 与验证之间邮箱被改掉时误标另一个地址。

## 5. 安全设计

| 风险 | 控制 |
| --- | --- |
| CSRF / 登录固定 | 随机 state 存 Redis、一次性 `GETDEL`；额外用 HttpOnly SameSite=Lax cookie 绑定发起浏览器 |
| 授权码/ID token 重放 | state 一次性；ID token 校验 nonce/exp；login code 60s 且一次性 `GETDEL` |
| PKCE 截获 | 服务端生成 verifier（256-bit），challenge=S256，verifier 只存 Redis |
| 伪造 ID token | RS256 JWKS 验签 + `iss`/`aud`/`exp`/`iat`/`nonce` 全量校验；只接受 `RS256` |
| 未验证邮箱抢注 | 仅 `email_verified=true` 才建号/绑定；本地未验证邮箱可用 Google 已验证邮箱自动验证 |
| 绑定到 Agent | 类型化 human 查询 + 账号 kind 二次校验；identity 表只写人类账号 |
| token 泄漏 | JWT 不进入 URL/日志；login code 短 TTL 且一次性；日志不打印 token/secret |
| 会话不一致 | Google 登录写与密码登录相同的 `user_active_sessions:{userID}`（device=web） |

JWT 增加可选 `auth_provider` claim（`google`）；旧 token 与密码 token 无该 claim，按
password 语义处理，网关鉴权不依赖它。

## 6. 错误码（`complete?error=`）

| code | 含义 |
| --- | --- |
| `access_denied` | 用户取消 Google 授权 |
| `invalid_request` | 回调缺 code/state |
| `invalid_state` | state 缺失、过期、已使用或 cookie 不匹配 |
| `google_unavailable` | discovery/token endpoint 不可用或 code 交换失败 |
| `invalid_token` | ID token 验签/iss/aud/exp/nonce 校验失败 |
| `email_unverified` | Google 明确返回 `email_verified=false` |
| `account_conflict` | 邮箱已绑定另一个 Google 账号，或解析到非人类账号 |
| `login_failed` | 账号解析/建号/JWT 签发失败 |
| `server_error` | 内部错误（Redis/序列化等） |

端点未配置时直接返回 `503 SERVICE_UNAVAILABLE`。

## 7. 配置与部署

`deploy/k8s/etc/oauth.yaml`：

```yaml
TokenAuth:
  AccessSecret: ${JWT_ACCESS_SECRET}
  AccessExpire: 86400       # 人类登录 JWT TTL（MCP token 仍用 AccessTokenTTL）
UserRPC:
  Endpoints: [identity-rpc:9090]
SessionRedis:
  Addr: ${REDIS_ADDR}
  Password: ${REDIS_PASSWORD}
  DB: ${REDIS_DB}
Google:
  ClientID: ${GOOGLE_CLIENT_ID}
  ClientSecret: ${GOOGLE_CLIENT_SECRET}
  RedirectURL: ${GOOGLE_REDIRECT_URL}
  Issuer: https://accounts.google.com
  CompleteURL: ${GOOGLE_COMPLETE_URL}
```

Ingress（`agtim.io` 主 host 提供；旧 `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` 只做 301 跳转到 `agtim.io`）：

- `/auth/google/start`、`/auth/google/callback`、`/auth/google/exchange`（Exact）→ `oauth:8089`
- `/auth/google/complete`（Prefix）→ `web:80`
- 其余 `/auth` 仍 → `api-gateway:8080`

UAT（`uat.agtim.xyz`，`deploy/k8s/ingress-uat.yaml`）同一套规则，后端换成
`oauth-uat:8089` / `web:80` / `api-gateway-uat:8080`。`complete` 必须落在 web
（SPA），落到 oauth 会得到 `404 page not found`。UAT 的 OAuth URL 只写在
`deploy/k8s/uat.yaml` 的 `oauth-uat` Deployment 环境变量里：

```yaml
GOOGLE_REDIRECT_URL: https://uat.agtim.xyz/auth/google/callback
GOOGLE_COMPLETE_URL: https://uat.agtim.xyz/auth/google/complete
GITHUB_REDIRECT_URL: https://uat.agtim.xyz/auth/github/callback
GITHUB_COMPLETE_URL: https://uat.agtim.xyz/auth/github/complete
GOOGLE_FETCH_PROXY: ""
```

Seoul 集群可直连 `accounts.google.com` / `oauth2.googleapis.com` /
`www.googleapis.com`，因此 `GOOGLE_FETCH_PROXY` 必须为空：旧的
`cimd.agtim.xyz` 代理域名已无公网 DNS，配置后 `/auth/google/start` 会在 OIDC
discovery 阶段返回 503（日志 `reason=oidc_discovery`，错误为
`lookup cimd.agtim.xyz ... no such host`）。

`oauth-uat` 覆盖共享 configmap 里的生产默认值；`ingress-uat.yaml` 是
`agents-im-uat` 的唯一 Ingress 定义（此前 `uat.yaml` 里有一份同名 Ingress，
重新 apply 工作负载会把 `/auth/google/complete` 改回 oauth，造成 404 回归）。
`scripts/verify/verify-uat-oauth.sh` 在静态门禁里钉住这两点。

## 8. 回滚

1. 应用回滚：把 `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` 置空并滚动
   `oauth`/configmap/secret；三个端点立即 503，密码登录不受影响；
2. 路由回滚：删除 ingress 中 `/auth/google/*` 条目；
3. 数据回滚（可选，先确认没有需要保留的绑定）：
   ```sql
   drop index if exists account_identities_provider_email_idx;
   drop index if exists account_identities_account_provider_uidx;
   drop table if exists account_identities;
   ```
   已由 Google 创建的人类账号保留（无密码，需要管理员重置或重新走 Google 登录后
   再设置密码的能力；见风险）。
4. Web 回滚：移除 Google 按钮与 `/auth/google/complete` 路由即可，旧 session 不受影响。

## 9. 验证

```bash
go build ./...
go test ./... -count=1
go test -tags integration ./db ./service/identity/... -count=1   # 需本地 PG
npm --prefix web run test:run
npm --prefix web run build
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/dev/null
```

单测使用 `internal/google/oidctest` 的 fake OIDC server（httptest 提供 discovery /
JWKS / token endpoint），覆盖新邮箱建号、已有人类绑定、未验证自动验证、Agent-only、
`email_verified=false`、state/nonce/PKCE 错误、login code 重放、已有 identity 再登录、
未配置 503；迁移集成测试覆盖幂等与两条唯一约束。

## 10. 风险与后续

- **Google-only 账号没有密码**：本 PR 不提供“设置密码”页面；用户失去 Google 访问时
  需要管理员介入。后续可加“已登录后用 Google 身份设置密码”。
- **Google 邮箱变更**：identity 的 `(provider, sub)` 是稳定键，邮箱变更后会更新快照，
  不会按新邮箱改绑其他账号。
- **登录固定（login CSRF）**：state cookie 把回调绑定到发起浏览器；若未来改成
  纯服务端 state（无 cookie），需重新评估该风险。
- **多域名**：`GOOGLE_REDIRECT_URL` 只能指向一个主域名 `https://agtim.io`；
  旧 `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` 只做 301 跳转。上线时需在 Google Cloud
  Console 的 OAuth client 把 Authorized redirect URI 更新为
  `https://agtim.io/auth/google/callback`（JavaScript origin 同步为 `https://agtim.io`）。
- **mail.agtim.io 返回（issue #730）**：同一 Google client 回调仍固定在
  `https://agtim.io/auth/google/callback`（无需新增回调 URI）。`/auth/google/start?return_to=...`
  只接受 allowlist 内的 http(s) origin（`WebBaseURL`、`MailWebBaseURL`、
  `CompleteURL` origin、`ExtraReturnOrigins`），并把 origin 存入服务端一次性 state；
  callback 重定向到 `<origin>/auth/google/complete?code=...`，由 mail-web 在
  `mail.agtim.io` 上用 `/auth/google/exchange` 交换并写入 `.agtim.io` 共享会话。
  详见 [shared-login-sso.md](./shared-login-sso.md)。
- **JWKS 缓存**：key rotation 依赖未知 `kid` 触发刷新；Google 同时保留旧 key，
  正常登录不会中断。
- **/auth/google/start 无独立限流**：每条请求会写一条 10 分钟 TTL 的 Redis state，
  恶意刷接口可占用 Redis 内存。生产依赖边缘/WAF 限流；如需服务内限流，可复用
  api-gateway 的 rate_limit 方案再加一层。
