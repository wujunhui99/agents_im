# GitHub 登录（人类账号）

状态：Implemented（issue #704）
> 更新（#729）：普通用户的人类密码登录已移除；普通用户登录方式为邮箱验证码、Google、GitHub、Passkey。独立管理控制台保留仅限 admin 的密码登录（#749）。
> 下文提及“密码登录”的段落仅描述本设计落地时的背景，现有替代为邮箱验证码登录。
范围：`service/identity/oauth`（浏览器认证服务，端口 8089）、`account_identities`（迁移 036，通用表）、Web 登录页。

## 1. 背景与目标

人类账号此前已有 email + 密码登录与 Google OIDC 登录。本设计新增 **GitHub OAuth 2.0
登录**，让开发者用户用 GitHub 账号直接登录：

- GitHub 主邮箱已经有**人类账号**时，直接登录并绑定 GitHub 身份，不新建账号；
- 没有人类账号时创建人类账号（`account_type=user`、`email_verified_at=now()`）；
- 同一邮箱的 **Agent 账号不受影响**，GitHub 身份绝不绑定到 Agent；
- 只接受 GitHub 标记为 **primary && verified** 的邮箱；没有就拒绝登录；
- 现有密码登录、Google 登录、Agent email 验证登录完全不变。

非目标：

- 不引入 GitHub 以外的 provider；`account_identities.provider` 直接写 `github`，
  迁移 036 已是通用表，**不需要新迁移**；
- 不读取仓库、组织、GitHub App 权限；只需要 `user:email`；
- 不做 GitHub Enterprise 的 UI 配置（provider 已支持覆盖 API/authorize/token URL）。

## 2. GitHub OAuth App 配置（需要 lead 操作）

1. GitHub → Settings → Developer settings → **OAuth Apps** → New OAuth App；
   - Homepage URL：`https://agtim.io`
   - Authorization callback URL（逐字节匹配）：
     - 生产：`https://agtim.io/auth/github/callback`
     - 本地：`http://localhost:5173/auth/github/callback`
       （Vite 把 `/auth/github/*` 代理到 oauth:8089）
2. 生成 Client secret。
3. 注入部署（这些 env 已在 k8s 中配置，不属于本分支的代码改动）：
   - `GITHUB_CLIENT_ID` → configmap（公开配置）；
   - `GITHUB_CLIENT_SECRET` → `agents-im-secrets`
     （示例键见 `deploy/k8s/secrets.example.yaml`）；
   - `GITHUB_REDIRECT_URL` → configmap，默认
     `https://agtim.io/auth/github/callback`；
   - `GITHUB_COMPLETE_URL` 可选，默认 `https://agtim.io/auth/github/complete`。
   `deploy/k8s/etc/oauth.yaml` 只负责把这些 env 映射到 `GitHub:` 配置节。

未配置 `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET` 时，三个 `/auth/github/*`
端点返回 `503 SERVICE_UNAVAILABLE`，密码与 Google 登录不受影响。

## 3. 流程

```
浏览器                      oauth:8089                         GitHub
  | GET /auth/github/start       |                                 |
  |----------------------------->| state 存 Redis 10m              |
  | 302 /login/oauth/authorize   |-------------------------------->|
  |<-----------------------------|                                 |
  |                   GitHub 登录/授权（scope=user:email）           |
  | 302 /auth/github/callback?code&state                           |
  |----------------------------->|                                 |
  |                              | 校验 state（GETDEL 一次性）      |
  |                              | POST /login/oauth/access_token ->|
  |                              |<--------------- access_token ----|
  |                              | GET /user ---------------------->|
  |                              | GET /user/emails --------------->|
  |                              | 取 primary && verified 邮箱      |
  |                              | 账号解析/绑定/建号               |
  |                              | 签发 JWT + 写 active session     |
  |                              | login code 存 Redis 60s          |
  | 302 /auth/github/complete?code=...                              |
  |<-----------------------------|                                 |
  | POST /auth/github/exchange {code}                               |
  |----------------------------->| GETDEL login code                |
  | {code:"OK",data:<同 /auth/login>}                               |
  |<-----------------------------|                                 |
```

### 3.1 `GET /auth/github/start`

- 生成 256-bit 随机 `state`；
- Redis 保存 `state -> 1`，TTL **10 分钟**（`agtim:oauth:github:state:*`）；
- 设置浏览器绑定 cookie `agtim_github_state`
  （HttpOnly、SameSite=Lax、Path=/auth/github）；
- 302 到 `https://github.com/login/oauth/authorize`，参数：
  `client_id`、`redirect_uri`、`scope=user:email`、`state`、`allow_signup=true`。

GitHub OAuth App 的授权码流程是机密客户端 + `client_secret`，不需要 PKCE；
CSRF/登录固定由一次性 state + HttpOnly cookie 控制。

### 3.2 `GET /auth/github/callback`

1. GitHub 返回 `error` → 302 `complete?error=access_denied`；
2. 缺 `code`/`state`（或超长）→ `invalid_request`；
3. state cookie 缺失或与 query 不一致 → `invalid_state`（不消费 Redis state）；
4. Redis `GETDEL` state：不存在/已用过 → `invalid_state`；
5. `POST https://github.com/login/oauth/access_token`
   （`Accept: application/json`，form 编码，`client_secret` 只在服务端）：

   ```json
   {"client_id":"...","client_secret":"...","code":"...","redirect_uri":"..."}
   ```

   成功返回 `access_token`；失败或超时 → `github_unavailable`；
6. `GET https://api.github.com/user`
   （`Authorization: Bearer`、`Accept: application/vnd.github+json`、
   `X-GitHub-Api-Version: 2022-11-28`、`User-Agent: agents-im-oauth`）；
   取 `id`（数值，转十进制字符串作为 subject）与 `avatar_url`；
7. `GET https://api.github.com/user/emails`，只取 `primary && verified` 的邮箱；
   没有 → `email_unverified`；
8. 账号解析（见 §4）；
9. 签发与 `/auth/login` 相同的 JWT（`auth_provider=github`），写入 active session；
10. 生成 256-bit 一次性 login code，Redis TTL **60 秒**
    （`agtim:oauth:github:login:*`），302 到
    `GITHUB_COMPLETE_URL?code=...`。

JWT 本身不出现在 URL；SPA 用一次性 code 换取 token，避免 Referer/日志泄漏。

### 3.3 `POST /auth/github/exchange {code}`

- `GETDEL` login code：不存在/过期/重放 → `401 UNAUTHENTICATED`；
- 返回与 `/auth/login` 完全一致的 `{code,message,data}`，`data` 含
  `user_id`（`hum_` public id）、`email`、`display_name`、`account_type`、
  `avatar_*`、`token`、`expires_at`。

## 4. 账号合并规则

与 Google 登录共用 `internal/server/social.go` 的同一套规则，按顺序执行
（`account_identities` 是唯一事实源）：

| 情况 | 行为 |
| --- | --- |
| `(provider=github, subject=github user id)` 已存在 | 直接登录该 `account_id`；更新 identity 的 email/picture/last_login_at |
| 无 identity，按 `email + human` 找到人类账号，本地已验证 | 绑定 identity，登录；不新建账号 |
| 无 identity，按 `email + human` 找到人类账号，本地**未**验证 | 用 GitHub verified 邮箱调 `SetAccountEmailVerified` 自动验证（记录日志），绑定 identity，登录 |
| 无 identity，且只有同邮箱 Agent | 新建人类账号（`account_type=user`、`email_verified_at=now()`），写 identity；**不触碰 Agent** |
| 无 identity，也没有任何同邮箱账号 | 新建人类账号（同上），写 identity |
| 无 identity，也没有同邮箱账号，但邮箱域为产品自有域（`agtsi.xyz`/`agenticim.xyz`/`agtim.io`/`agtrsi.xyz`，精确匹配） | 拒绝新建人类账号：回调错误码 `email_domain_blocked`（共享策略 `service/identity/accountpolicy`，#728）；已有账号/已绑定 identity 命中上方分支仍可登录 |
| 人类账号已绑定另一个 GitHub `sub` | 拒绝：`account_conflict`（不会静默改绑） |
| 邮箱同时有 Google 绑定 | 不冲突：同一人类可以在 `google` 与 `github` 下各有一条 identity |
| 同一邮箱并发建号 | `CreateUser` 返回 `AlreadyExists` 时回查人类账号再绑定 |
| 同一 `(provider, subject)` 并发绑定 | identity 唯一冲突时回查；同账号视为成功，不同账号视为冲突 |

约束（迁移 036 已建立，无需新增）：

- `unique(provider, subject)`：一个 GitHub 身份只属于一个账号；
- `unique(account_id, provider)`：一个账号在同一 provider 下最多一个身份；
- `index(provider, email)`：按 GitHub 邮箱排查绑定；
- `account_id` FK `accounts(account_id) ON DELETE CASCADE`；
- 应用层在绑定前校验 account kind 必须是 human，Agent 永远不会成为绑定目标。

首次登录把 `avatar_url` 写入 `profiles.avatar_url`（`SetAvatarURLIfEmpty`），
**不覆盖**用户已设置的头像。

自动验证只对“同邮箱、未验证”的人类账号生效；写库前会再比对账号邮箱，避免在
lookup 与验证之间邮箱被改掉时误标另一个地址。

## 5. 安全设计

| 风险 | 控制 |
| --- | --- |
| CSRF / 登录固定 | 随机 state 存 Redis、一次性 `GETDEL`；HttpOnly SameSite=Lax cookie 绑定发起浏览器 |
| 授权码重放 | state 一次性；GitHub 授权码本身也一次性；login code 60s 且一次性 `GETDEL` |
| 未验证邮箱抢注 | 只接受 `primary && verified`；`/user` 上的 `email` 字段（可能是未验证的公开邮箱）不作为账号依据 |
| 绑定到 Agent | 类型化 human 查询 + 账号 kind 二次校验；identity 表只写人类账号 |
| token 泄漏 | access token 只在服务端内存中使用；JWT 不进入 URL/日志；login code 短 TTL 且一次性 |
| 日志泄露 | 不打日志 access token / client secret / 授权码；provider 错误只带状态码与截断后的 GitHub error code |
| 会话不一致 | GitHub 登录写与密码登录相同的 `user_active_sessions:{userID}`（device=web） |
| 代理伪造 | fetch proxy 使用现有 `X-CIMD-Secret` 共享密钥；secret 为空时不带该头 |

JWT 增加可选 `auth_provider` claim（`github`）；旧 token 与密码 token 无该 claim，
按 password 语义处理，网关鉴权不依赖它。

## 6. 错误码（`complete?error=`）

| code | 含义 |
| --- | --- |
| `access_denied` | 用户取消 GitHub 授权 |
| `invalid_request` | 回调缺 code/state，或授权码非法 |
| `invalid_state` | state 缺失、过期、已使用或 cookie 不匹配 |
| `github_unavailable` | GitHub token / user / emails 端点不可用或返回非 200 |
| `invalid_token` | GitHub 用户响应缺 id/login（异常响应） |
| `email_unverified` | 没有 `primary && verified` 邮箱 |
| `account_conflict` | 邮箱已绑定另一个 GitHub 账号，或解析到非人类账号 |
| `login_failed` | 账号解析/建号/JWT 签发失败 |
| `server_error` | 内部错误（Redis/序列化等） |

端点未配置时直接返回 `503 SERVICE_UNAVAILABLE`。

## 7. 配置与部署

`deploy/k8s/etc/oauth.yaml`：

```yaml
GitHub:
  ClientID: ${GITHUB_CLIENT_ID}
  ClientSecret: ${GITHUB_CLIENT_SECRET}
  RedirectURL: ${GITHUB_REDIRECT_URL}
  CompleteURL: ${GITHUB_COMPLETE_URL}
```

configmap（公开值）：`GITHUB_CLIENT_ID`、`GITHUB_REDIRECT_URL`、`GITHUB_COMPLETE_URL`；
secret：`GITHUB_CLIENT_SECRET`。

Ingress（`agtim.io` 主 host 提供；旧 `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` 只做 301 跳转到 `agtim.io`）：

- `/auth/github/start`、`/auth/github/callback`、`/auth/github/exchange`（Exact）→ `oauth:8089`
- `/auth/github/complete`（Prefix）→ `web:80`
- `/auth/github`（Prefix）→ `oauth:8089`（覆盖其余子路径）
- 其余 `/auth` 仍 → `api-gateway:8080`

UAT（`deploy/k8s/ingress-uat.yaml`，host `uat.agtim.xyz`）同上，后端为
`oauth-uat:8089` / `web:80` / `api-gateway-uat:8080`；`GITHUB_REDIRECT_URL` /
`GITHUB_COMPLETE_URL` 由 `oauth-uat` 的 env 覆盖为 `uat.agtim.xyz`。
`agents-im-uat` 只能由 `ingress-uat.yaml` 定义（`uat.yaml` 里的同名 Ingress
已删除），否则重新 apply 工作负载会把 `complete` 改回 oauth 并返回 404。

本地开发（`web/vite.config.ts`）已把上述 4 个路径代理到 `http://127.0.0.1:8089`，
`/auth/github/complete` 的 HTML 导航走 Vite history fallback。

## 8. 大陆出口与代理

`oauth` 进程访问 `github.com` / `api.github.com` 时使用独立的 HTTP client：

- 优先 `GITHUB_FETCH_PROXY` + `GITHUB_FETCH_SECRET`；
- 未设置时回退到已为 Google 配置的 `GOOGLE_FETCH_PROXY` / `GOOGLE_FETCH_SECRET`；
- 再回退到 `CIMD_FETCH_PROXY` / `CIMD_FETCH_SECRET`；
- 都为空则直连。

代理地址形如 `https://fetch-proxy.example/fetch`，transport 会把原始请求重写为
`<proxy>?url=<escaped target>`，保留 method 与全部端到端请求头（含
`Content-Type`、`Accept`、`Authorization`、`User-Agent`、
`X-GitHub-Api-Version`），并在配置了 secret 时带上 `X-CIMD-Secret`。client
总超时 20s，避免回调请求挂死。

注意：

- GitHub REST API 要求 `Authorization` / `User-Agent`，代理 Worker 必须把这些
  请求头透传到上游，否则 `/user` 会返回 401；
- Worker 的 host allowlist 需要包含 `github.com` 与 `api.github.com`；
- 使用代理时 access token 会经过代理（自建、受信），这是代理方案的固有权衡；
- 若现有 Google Worker 的 allowlist 不含 GitHub，给 `GITHUB_FETCH_PROXY` 指向
  一个允许 GitHub 的代理（或扩展同一个 Worker）即可，无需改代码。

## 9. 回滚

1. 应用回滚：把 `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET` 置空并滚动
   `oauth`/configmap/secret；三个端点立即 503，密码与 Google 登录不受影响；
2. 路由回滚：删除 ingress 中 `/auth/github/*` 条目；
3. Web 回滚：移除 GitHub 按钮与 `/auth/github/complete` 路由即可，旧 session 不受影响；
4. 数据回滚（可选，先确认没有需要保留的绑定）：

   ```sql
   delete from account_identities where provider = 'github';
   -- 只删除仅由 GitHub 创建、且没有密码的账号时，需逐个人工确认。
   ```

   迁移 036 与 Google 共用，**不要** drop `account_identities`（会同时删掉 Google 绑定）。

## 10. 验证

```bash
go build ./...
go test ./... -count=1
go test -tags integration ./db ./service/identity/... -count=1   # 需本地 PG
npm --prefix web run test:run
npm --prefix web run build
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/dev/null
```

单测使用 `internal/github/githubtest` 的 fake GitHub server（httptest 提供
authorize / token / user / emails），覆盖新邮箱建号、已有人类绑定、未验证自动验证、
Agent-only、无 primary verified 邮箱、state 重放/缺 cookie、授权码重放、login code
重放、已有 identity 再登录、头像不覆盖、未配置 503；前端覆盖 GitHub 按钮 href、
complete 页成功/失败/缺 code 与错误文案。

## 11. 风险与后续

- **GitHub-only 账号没有密码**：与 Google-only 账号相同，用户失去 GitHub 访问时
  需要管理员介入；后续可加“已登录后设置密码”。
- **邮箱可见性**：GitHub 用户可能把邮箱设为 private；`/user/emails` 仍会返回
  primary/verified 邮箱（`user:email` scope 的作用），但用户没有 verified 邮箱时
  登录会被拒绝，需要先在 GitHub 验证邮箱。
- **邮箱变更**：identity 的 `(provider, sub)` 是稳定键（GitHub 数值 id），邮箱变更
  后只更新快照，不会按新邮箱改绑其他账号。
- **GitHub 回调超时**：GitHub API 偶发 5xx/限流时表现为 `github_unavailable`；
  用户重试即可，不会创建半成品账号（建号发生在所有外部调用成功之后）。
- **OAuth App 权限**：`user:email` 属于读取邮箱，GitHub 会显示授权范围；不要为了
  “看起来权限更小”而省略，否则拿不到私有 primary email。
- **state 存储**：每条 `/auth/github/start` 写一条 10 分钟 TTL 的 Redis key；
  恶意刷接口可占用 Redis 内存，生产依赖边缘/WAF 限流。
- **多域名**：`GITHUB_REDIRECT_URL` 只能指向一个主域名 `https://agtim.io`；
  旧 `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` 只做 301 跳转。上线时需在 GitHub OAuth App
  把 Authorization callback URL 更新为 `https://agtim.io/auth/github/callback`
  （Homepage URL 同步为 `https://agtim.io`）。
- **mail.agtim.io 返回（issue #730）**：GitHub OAuth App 只能登记一个
  callback URL，仍为 `https://agtim.io/auth/github/callback`（无需新增）。
  `/auth/github/start?return_to=...` 对 origin 做同样 allowlist 校验并存入
  Redis state（`StateData.ReturnOrigin`），callback 重定向到
  `<origin>/auth/github/complete?code=...`；mail-web 通过
  `mail.agtim.io/auth/github/exchange` 交换 code。详见
  [shared-login-sso.md](./shared-login-sso.md)。
- **GitHub Enterprise**：provider 的 `AuthorizeURL` / `TokenURL` / `APIBaseURL`
  可覆盖；当前未从环境变量暴露，如需支持再补配置。
