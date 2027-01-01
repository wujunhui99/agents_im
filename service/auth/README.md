# service/auth

合并后的 `auth` DDD 领域服务：一个二进制、一份配置、同一进程同时提供 gRPC 与 HTTP，
共享日志、Tracing 与生命周期。

- gRPC 监听 `0.0.0.0:9090`：注册 `user.v1.User`、`auth.v1.Auth`、`agentowners.v1.AgentOwners`。
- HTTP 监听 `0.0.0.0:8089`：OAuth 2.1 授权服务器、Google/GitHub 人类登录、内部权益 API、
  迁入的 auth / agent / user HTTP BFF（`pkg/domainhttp` 静态路由表 `internal/httpapi/routes.yaml`）、
  `/healthz`、`/readyz`、`/metrics`。
- 入口：`service/auth/main.go`，默认 `-f etc/auth.yaml`（可用 `-f service/auth/etc/auth.yaml`）。
- 收到 `SIGINT/SIGTERM` 时同时优雅关闭 gRPC（GracefulStop）与 HTTP（Shutdown），
  关闭数据库与 Redis 句柄。

目录结构：

| 路径 | 内容 |
| --- | --- |
| `service/auth/internal/config` | 合并配置（共享字段 + `RPC` 段 + `HTTP` 段） |
| `service/auth/internal/rpc` | 原 auth 的 `user` / `auth` 域（config/logic/model/passkey/server/svc） |
| `service/auth/internal/http` | 原 identity/oauth 的 `config/server/store/google/github` |
| `service/auth/internal/httpapi` | 迁入的 auth / agent / user BFF handler（`auth` / `user` 子目录）与 `routes.yaml` 静态路由表 |
| `service/auth/internal/app` | 进程装配与生命周期（gRPC + HTTP + 本地 user adapter） |
| `service/auth/internal/egress` | Google/GitHub 出站 fetch-proxy HTTP client |
| `service/auth/agentownersv1` `authclient` `userclient` | 迁移后的 gRPC pb / 客户端 |
| `service/auth/accountpolicy` | 人类注册域名策略（auth / oauth 共用） |
| `service/auth/etc/auth.yaml` | 合并配置示例（仅占位值，无真实 secret） |

旧 `service/auth/**` 暂时保留，由主 agent 后续全局清理/改名；本服务不依赖它。

## 配置

单文件 `-f etc/auth.yaml`，加载时使用 go-zero `conf.UseEnv()` 展开 `${ENV}`。
完整示例见 [`etc/auth.yaml`](./etc/auth.yaml)。

共享段（顶层）：

| 键 | 说明 | 默认/备注 |
| --- | --- | --- |
| `Name` | 服务名（日志/Tracing/健康检查） | `auth` |
| `DataSource` | Postgres DSN | 必填，`${DATABASE_URL}` |
| `TokenAuth.AccessSecret` | 共享 HS256 JWT secret（人类登录 JWT + OAuth access token） | 空时回落到本地 dev 默认值，生产必须配置；`${JWT_ACCESS_SECRET}` |
| `TokenAuth.AccessExpire` | 人类登录 JWT 有效期（秒） | `86400` |
| `SessionRedis` | 人类登录会话（jti）与一次性社交登录事务的 Redis | `{Addr, Password, DB}` |
| `ResourceRPC` | resource-rpc 客户端（头像 media 校验、验证码邮件） | 必填；`Endpoints/Target/Timeout` |
| `AgentOwnerFreeQuota` | 每个人类可拥有的免费 Agent 数 | `3`，`AGENT_OWNER_FREE_QUOTA` 环境变量优先 |
| `IdentityInternalToken` | `/internal/entitlements/agents` bearer secret | 空时该接口返回 503；`${IDENTITY_INTERNAL_TOKEN}` |
| `Log.Level` | 日志级别 | `error` |
| `Tracing` | HTTP 侧 observability Tracing 配置（可选） |

`BFF` 段（迁入的 auth/user BFF handler 调本进程 gRPC 的客户端；可选）：

| 键 | 说明 | 默认/备注 |
| --- | --- | --- |
| `BFF.AuthRPC` | auth BFF 的 auth-rpc 客户端（`Endpoints/Target/Timeout`） | 空时由 `RPC.ListenOn` 推导为 `127.0.0.1:<port>`；`Timeout=5000` |
| `BFF.UserRPC` | user BFF 的 user-rpc 客户端 | 同上 |

`BFF.*.NonBlock` 在启动时强制为 `true`，避免 HTTP handler 在 gRPC 监听就绪前构建时自连接死锁；
`app.Start()` 也会先等待 gRPC 监听可用再开始服务 HTTP。 |

`RPC` 段（go-zero `zrpc.RpcServerConf`）：

| 键 | 说明 | 默认/备注 |
| --- | --- | --- |
| `RPC.Name` | gRPC 服务名 | 回落 `Name` |
| `RPC.ListenOn` | gRPC 监听地址 | `0.0.0.0:9090` |
| `RPC.Mode` | `dev/test/rt/pre/pro` | `pro`；`dev/test` 注册 gRPC reflection |
| `RPC.Timeout` | gRPC 方法超时（毫秒） | `2000` |
| `RPC.Telemetry` | go-zero OTLP Telemetry | 示例里为本地 `127.0.0.1:4317` |

`HTTP` 段：

| 键 | 说明 | 默认/生产值 |
| --- | --- | --- |
| `HTTP.Host` / `HTTP.Port` | HTTP 监听地址 | `0.0.0.0` / `8089` |
| `HTTP.IssuerURL` | RFC 8414 `issuer` | 必填；生产 `https://agtim.io` |
| `HTTP.ResourceURL` | RFC 9728 `resource`（MCP gateway audience） | 必填；生产 `https://agtim.io` |
| `HTTP.WebBaseURL` | 人类 Web origin（登录页、SPA complete 页、return_to allowlist） | 默认 `https://agtim.io` |
| `HTTP.MailWebBaseURL` | mail-web origin，可选 | 生产 `${MAIL_WEB_BASE_URL}`/`https://mail.agtim.io` |
| `HTTP.ExtraReturnOrigins` | 额外精确 origin allowlist（本地/UAT） | `[]` |
| `HTTP.AccessTokenTTL` | OAuth access token 有效期（秒） | `3600`（与人类登录 86400 区分） |
| `HTTP.RefreshTokenTTL` | OAuth refresh token 有效期（秒） | `2592000` |
| `HTTP.AuthCodeTTL` | OAuth authorization code 有效期（秒） | `300` |
| `HTTP.MailOnlyResourceHosts` / `OAUTH_MAIL_ONLY_RESOURCE_HOSTS` | mail-only MCP 授权 resource 主机 allowlist | 默认 `mail.agtim.io`；只接受裸主机名 |
| `HTTP.Google.*` | Google OIDC：`ClientID/ClientSecret/RedirectURL/Issuer/CompleteURL` | 凭据为空时 Google 端点返回 503；`RedirectURL` 默认 `https://agtim.io/c/auth/google/complete` |
| `HTTP.GitHub.*` | GitHub OAuth：`ClientID/ClientSecret/RedirectURL/CompleteURL` | 凭据为空时 GitHub 端点返回 503；`RedirectURL` 默认 `https://agtim.io/c/auth/github/complete` |

生产部署注意：`HTTP.IssuerURL`、`HTTP.ResourceURL` 保持 `https://agtim.io`；Google Console
Authorized redirect URI 与 GitHub OAuth App callback 改为 SPA 页面
`https://agtim.io/c/auth/google/complete` / `https://agtim.io/c/auth/github/complete`。
`RedirectURL` 配置项仍保留；UAT/多 origin 通过 `HTTP.WebBaseURL`/`HTTP.MailWebBaseURL`/
`HTTP.ExtraReturnOrigins` allowlist 控制。

## 路由（HTTP）

### Mail-only MCP 人类 OAuth（issue #830）

当授权请求的 scope 明确只有 `mcp:mail.read` / `mcp:mail.write`，或 `resource`
参数指向 `MailOnlyResourceHosts` 中的主机（默认 `mail.agtim.io`）时，走人类直连流程：

- 授权页只展示人类账号 / scope，不查找 owned Agent、不展示配额、不提示或创建 Agent；
- `SaveHumanAuthorizationGrant` 把授权码与 consent 记在人类账号下，
  `account_id=hum 内部 id`、`act_account_id=NULL`，不写
  `accounts`/`profiles`/`agent_profiles`/`agent_owners`/`agent_client_bindings`；
- authorization_code / refresh_token 兑换出 `typ=human`、`sub=uid=hum_...` 的
  OAuth access token（`client_id/aud/iss/scope` 正常携带）；
- `oauth_tokens.account_id` 存人类内部 account id，撤销/轮换语义不变；
- 没有上述 mail-only 信号的完整 MCP 授权走人类显式选择流程（issue #875，见下节）。

mail-only MCP gateway 只接受此类 human token 调用 mail 工具；完整
`agtim.io/mcp` 与 Agent REST 仍拒绝 human token，要求 Agent token。

### 完整 MCP 人类 OAuth：显式选择 Agent 与单在线会话（issue #875）

- 授权页只列出当前人类 owner 名下的 owned Agent，单选指定 `agent_id=agt_...`；同时提供
  `agent_id=__new__` 的“创建新 Agent”选项。配额已满时创建选项禁用并在页面显示
  `AGENT_QUOTA_EXCEEDED`；已暂停 Agent 的选项禁用并显示 `AGENT_SUSPENDED`。
- 每次授权都必须显式选择，不根据旧 client 绑定预选或自动复用；缺少/非法选择返回 400，
  跨 owner 选择失败且不产生任何行。
- 选已有 Agent 不占新配额；选新建时在同一事务内再次检查有效配额并写入
  `accounts`/`profiles`/`agent_profiles`/`agent_owners`。
- 授权一个 Agent 会在同一事务内撤销它之前的全部 OAuth access/refresh token 与未兑换授权码，
  删除旧绑定/consent，并把当前 client 写成它唯一的活跃绑定；被换下的旧 Agent 会话也终止。
  迁移 `061_agent_single_active_client.sql` 增加 `agent_client_bindings_agent_uniq`。
- 旧 refresh token 与旧授权码立即失效；旧 access token 行已撤销，MCP gateway 现有 30s
  token 撤销缓存决定最迟拒绝时间。
- source=agent 旧预置 client 保留全局绑定，不出现 Agent 选择器；人类注册仍不创建 Agent。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/.well-known/oauth-authorization-server` | RFC 8414 discovery；endpoint 字段为 `/c/auth/oauth/*`；issuer 为 `HTTP.IssuerURL` |
| GET | `/.well-known/oauth-protected-resource` | RFC 9728 discovery；resource 为 `HTTP.ResourceURL` |
| GET/POST | `/c/auth/oauth/authorize` | OAuth 授权页/同意确认 |
| POST | `/c/auth/oauth/token` | token（client_credentials / authorization_code / refresh_token） |
| POST | `/c/auth/oauth/register` | 动态客户端注册 |
| POST | `/c/auth/oauth/revoke` | token 撤销 |
| GET | `/c/auth/google/start` | 返回 JSON `{authorization_url, expires_at}` 并设置短时事务 cookie |
| POST | `/c/auth/google/exchange` | 接收 `{code, state, error?}`，直接交换/验证并返回 auth JSON/session |
| GET | `/c/auth/github/start` | 同上（GitHub） |
| POST | `/c/auth/github/exchange` | 同上（GitHub） |
| GET/POST | `/internal/entitlements/agents` | 内部权益 API（`IdentityInternalToken` bearer） |
| GET | `/healthz` / `/readyz` / `/metrics` | 存活/就绪（Postgres ping）/指标 |

旧的无前缀 OAuth 路由（`/oauth/*`）与后端 provider 回调路由
（`/auth/google/callback`、`/auth/github/callback`）已删除（404）。

### 迁入的 auth / agent / user BFF

`service/auth/internal/httpapi/routes.yaml` 通过 `pkg/domainhttp` 挂载，全部路由默认
`auth: public`、无 `rate_limit`（鉴权/限流/角色由边缘 api-gateway 负责）。
`pkg/domainhttp` 把网关注入的 `X-Agents-*` headers 还原为 `ctxuser` claims。
路由 id/method/path/timeout 对齐 `deploy/k8s/routes.yaml`，handler 名沿用旧 api-gateway：

- `auth.*`：`/c/auth/*`（register、login/email-code、login/with-email-code、
  login/admin-password、validate、session、logout、passkey/*）。
- `agent.*`：路径保持 `/agent/auth/*` 与 `/agent/credentials/*`。
- `user.*`：`/c/auth/me`、`/c/auth/me/avatar`、`/c/auth/me/agents...`、
  `/c/auth/users`、`/c/auth/accounts`、`/c/auth/users/exists`、`/c/auth/accounts/exists`、
  `/c/auth/users/:email`、`/c/auth/accounts/:email`。
- 旧路径 `/auth/*`、`/me`、`/users`、`/accounts` 等不再由本服务提供（404）。

OAuth/social（`/c/auth/oauth/*`、`/c/auth/google/*`、`/c/auth/github/*`）、`/.well-known/*`、
`/internal/entitlements/*`、`/healthz`、`/readyz`、`/metrics` 由现有 OAuth mux 优先处理，
不会被 BFF 路由表抢走。错误响应使用 `response.GoZeroErrorHandlerCtx`，与旧 BFF 契约一致。

BFF 的 ServiceContext 通过 loopback（`127.0.0.1:<RPC port>`）调用本进程自身 gRPC 的
`auth.v1.Auth` / `user.v1.User` 服务；`authCtx.SessionManager` 绑定真实的
`pkg/gateway/auth` JWT + Redis session 校验器，`UserProfiles = userCtx.UserRPC`。
认证缺失/内部 RPC 不可用时返回明确的 401/5xx，不伪造成功。

## 社交登录（start / exchange）

- `start`：校验 Origin/Referer（或 Referer）在精确 allowlist 内、拒绝 prefetch/prerender
  请求；校验 `return_to`（可选）在 `WebBaseURL/MailWebBaseURL/ExtraReturnOrigins/
  CompleteURL` 推导的 allowlist 内；在 Redis 保存一次性事务（state + nonce + PKCE verifier +
  return origin，TTL 5 分钟），设置 `HttpOnly; Secure; SameSite=Lax; Path=/c/auth/<provider>`
  的事务 cookie（TTL 5 分钟），返回 JSON 而非 302。
- 浏览器拿到 `authorization_url` 后在 provider 登录；provider 重定向到 SPA
  `/c/auth/<provider>/complete`（由 web 前端提供），SPA 读取 code/state/error 后 POST
  `/c/auth/<provider>/exchange`（带事务 cookie 与允许的 Origin/Referer）。
- `exchange`：校验事务 cookie 与 state 常量时间相等后原子消费 Redis 事务（重放/失败后不可复用，
  失败也会清理事务 cookie）；Google 校验 OIDC ID token（audience/issuer/expiry/nonce/PKCE），
  GitHub 校验 verified primary email；按现有 `account_identities` + `accountpolicy`
  规则解析/绑定/创建人类账号；签发人类登录 JWT（`TokenAuth.AccessExpire`）、写入共享 Redis
  session、设置共享 SSO cookie（`agents_im_session` / `agents_im_sso`），返回与
  `/auth/login/with-email-code` 相同结构的 auth JSON。不落库 provider access/refresh token。
- 所有响应 `Cache-Control: no-store` / `Pragma: no-cache`。
- 社交登录的账号查询/创建走进程内 `localUsers` adapter（实现
  `userclient.User` 与 `userclient.AccountDirectory`，复用 `internal/rpc/user/server`
  的 gRPC 实现与失败语义），不再经 gRPC 自调用 identity。

## 验证

```bash
gofmt -w service/auth
go test ./service/auth/...
go build ./service/auth
# integration tag 仅编译检查（需要本地 Postgres 才能实际运行）：
go test -tags=integration -run '^$' ./service/auth/...
```

测试覆盖：合并配置加载/默认值/env 展开、OAuth 新路由与 discovery endpoint 重写、旧路由 404、
Google/GitHub start/exchange 新流程（事务 cookie、一次性消费、重放、Origin/Referer/prefetch、
no-store、账号绑定/自动验证/域名策略/Agent 隔离）、本地 user adapter 装配与双 server
（gRPC reflection 注册三个 service + HTTP）启停。
