# Auth Service 产品规格

状态：Current（#729 起普通用户/test 不再使用密码认证；独立管理控制台保留仅限 admin 的密码登录；#796 增加默认关闭、仅评审窗口使用的单 test 账号密码登录）

## 背景

`auth`（identity-rpc 的 auth 域）是认证边界，负责人账号注册、人类登录（邮箱验证码 / Google / GitHub / Passkey）、Agent 认证、token 签发与校验。Account Service 提供账号资料权威能力，注册流程通过 `user-rpc` 创建/读取账号资料；密码哈希、验证码哈希、第三方登录凭据等认证秘密只存在于 auth 域，不写入 Account profile 模型或响应。

## 目标与允许的登录方式

人类账号（`user` / `admin` / `test`）共用的登录方式：

- 邮箱验证码登录（`POST /auth/login/email-code` → `POST /auth/login/with-email-code`）。
- Google OAuth（`/auth/google/start` → `POST /auth/google/exchange`）。
- GitHub OAuth（`/auth/github/start` → `POST /auth/github/exchange`）。
- Passkey / WebAuthn（`/auth/passkey/login/begin` + `finish`）。

管理员（仅 `account_type=admin`）另有独立管理控制台密码登录：`POST /auth/login/admin-password`（`email` + `password` + `device`）；响应与邮箱验证码登录相同。普通用户/test 账号不能使用该端点；非 admin 账号统一返回 `UNAUTHENTICATED`。管理员密码由 `ADMIN_BOOTSTRAP_PASSWORD` 设置/轮换。

评审测试账号密码登录（#796，默认关闭）：仅当 `REVIEW_LOGIN_ENABLED=true`、请求邮箱精确等于 `REVIEW_LOGIN_EMAIL`、密码匹配 `REVIEW_LOGIN_PASSWORD_HASH`（bcrypt 哈希，非明文）且未超过可选 `REVIEW_LOGIN_EXPIRES_AT`（RFC3339）时，已存在的 `account_type=test` 账号可通过 `POST /auth/login/reviewer` 登录；admin/human/agent/未知账号一律拒绝，不恢复通用人类密码登录。开关与白名单也由 api-gateway BFF 校验，配置缺失/非法/关闭时 fail closed。评审窗口结束后必须关闭并轮换密码。

普通用户密码登录、密码注册、修改密码与忘记密码流程已按 #729 移除；管理员密码登录仅限上述独立控制台端点：

- 移除公开端点：`POST /auth/login`、`POST /auth/password`。
- `POST /auth/register` 不再接受或保存密码。
- identity-rpc 的通用 `Login` 默认仅接受 admin 账号；显式配置评审登录时仅额外接受 `REVIEW_LOGIN_EMAIL` 指定的既有 `account_type=test` 账号（其他普通用户/test/Agent 拒绝）。`ChangePassword` / `EnsureTestCredential` 仍不可用，`EnsureAdminCredential` 仅用于 admin 密码 bootstrap。
- `auth_credentials` 表中的普通用户/test 历史密码行保留但休眠，不做破坏性迁移；admin 密码行由 `ADMIN_BOOTSTRAP_PASSWORD` 引导。
- Agent 账号（`account_type=agent`）仍使用独立的 Agent 注册/密码登录/密码重置与 client credential 流程（`/agent/auth/*`），不属于人类密码认证。

## 用户场景

### 邮箱验证码注册

1. `POST /auth/register/email-code` 向邮箱发送 6 位验证码（只保存哈希与过期/尝试元数据）。
2. 客户端提交 `email`、`email_verification_code` 与可选资料字段（`display_name`、`name`、`gender`、`birth_date`、`region`）；`identifier` 已废弃（#704），传了会被拒绝。
3. `auth` 校验邮箱格式与占用情况（在消费验证码之前检查重复邮箱），消费注册验证码，调用 `CreateUser` 创建带 `email_verified_at` 的账号。
4. 不创建 `auth_credentials` 密码行；签发 token 并返回 `user_id`、`email`、`token`、`expires_at`。

验收标准：

- 重复 `email` 返回明确冲突错误（大小写归一化后比较）。
- 注册请求中即使带有 `password` 也不会被校验、哈希或保存。
- 注册响应不包含密码/密码哈希。
- 注册成功后可用返回 token 通过 token 校验。

### 邮箱验证码登录

1. `POST /auth/login/email-code` 仅对已存在的人类账号发送登录验证码；不存在邮箱/冷却期内/邮件失败对外保持同一响应形状，避免枚举账号。
2. `POST /auth/login/with-email-code` 消费验证码并签发 token。
3. 账号不存在、验证码错误/过期/尝试次数过多统一返回 `UNAUTHENTICATED`。

### Token 校验

`POST /auth/validate` 校验 HS256 JWT 签名、过期时间与活跃会话，返回 `valid`、`user_id`、`expires_at`。

## 接口

### `POST /auth/register/email-code`

请求 `{"email":"alice@example.com"}`，响应 `{"code":"OK","message":"ok","data":{"email":"alice@example.com","expire_minutes":10}}`。

失败语义：邮箱非法 400；发送过于频繁限流；mail RPC 未配置或调用失败显式失败，不假成功。

### `POST /auth/register`

```json
{
  "email": "alice@example.com",
  "email_verification_code": "123456",
  "display_name": "Alice",
  "name": "Alice",
  "gender": "female",
  "birth_date": "1996-05-02",
  "region": "Shanghai"
}
```

必须携带与 `email` 匹配的未过期、未使用验证码。验证码错误、过期、重复使用或尝试次数过多均拒绝注册。响应同登录（`data.token` / `data.expires_at`）。

### `POST /auth/login/email-code`

请求 `{"email":"alice@example.com"}`，响应 `{"code":"OK","message":"ok","data":{"email":"alice@example.com","expire_minutes":10}}`。

### `POST /auth/login/with-email-code`

请求 `{"email":"alice@example.com","code":"123456","device":"web"}`，响应包含 `user_id`、`email`、`token`、`expires_at`。

### `POST /auth/login/admin-password`

请求 `{"email":"admin@example.com","password":"[REDACTED]","device":"web"}`，响应同邮箱验证码登录。仅 `account_type=admin` 且密码校验通过的账号成功；其他账号、错误密码、未知邮箱与非法输入统一返回 `UNAUTHENTICATED`。网关按 (IP, email) 固定窗口限流（10 次/分钟），超限返回 `RATE_LIMITED`。该端点不写共享 SSO cookie，由 console 自己保存 token。

### `POST /auth/login/reviewer`（#796，默认关闭）

请求 `{"email":"reviewer@example.test","password":"[REDACTED]","device":"web"}`。仅当 `REVIEW_LOGIN_ENABLED=true` 且邮箱等于 `REVIEW_LOGIN_EMAIL` 时 api-gateway 才转发到 identity-rpc 现有 `Login` 路径；identity-rpc 校验 `REVIEW_LOGIN_PASSWORD_HASH`（bcrypt）并只允许 `account_type=test` 账号签发与其它登录相同的 JWT/活跃会话。响应 `account_type` 必为 `test`，成功时授予与邮箱验证码登录相同的共享 SSO cookie（`/oauth/authorize` 可直接使用）；admin 永不经此端点签发。错误统一为通用 `UNAUTHENTICATED`（限流 `RATE_LIMITED`）；网关按 (IP, email) 独立固定窗口限流（10 次/分钟，与管理端 limiter 分离）。审计日志只记录脱敏邮箱/用户 ID 与 IP，不记录密码或哈希。

### `POST /auth/validate`

请求 `{"token":"<token>"}`，响应 `{"code":"OK","message":"ok","data":{"valid":true,"user_id":"...","expires_at":"..."}}`。

### Passkey / WebAuthn

- 公开：`POST /auth/passkey/login/begin`、`POST /auth/passkey/login/finish`。
- 需登录：`POST /auth/passkey/register/begin`、`POST /auth/passkey/register/finish`、`GET /auth/passkey/credentials`、`PATCH /auth/passkey/credentials/:id`、`DELETE /auth/passkey/credentials/:id`。
- 删除最后一个 Passkey 时仅当账号邮箱已验证（可走邮箱验证码登录）才允许；历史密码行不再计入 fallback。

### Google / GitHub OAuth

由 `service/identity/oauth` 提供：`GET /auth/google/start`、`GET /auth/google/callback`、`POST /auth/google/exchange`；GitHub 同理。登录成功写入与邮箱验证码登录相同的活跃会话与 JWT，并设置 `/oauth/authorize` 使用的 host-only HttpOnly 会话 cookie。

### 已移除端点（#729）

- `POST /auth/login`（人类邮箱+密码登录）：已移除，路由表不再注册。
- `POST /auth/password`（已登录修改/重置密码）：已移除，路由表不再注册。
- 旧客户端应迁移到邮箱验证码登录；历史普通用户账号可直接用邮箱验证码/Google/GitHub/Passkey 登录。管理员独立控制台密码入口是新端点 `/auth/login/admin-password`，不恢复旧 `/auth/login`。

## Admin / Test 账号影响

- 管理员 bootstrap（`EnsureAdminAccount`）按 `ADMIN_BOOTSTRAP_EMAIL` 幂等确保 admin 账号存在；配置 `ADMIN_BOOTSTRAP_PASSWORD` 时调用 `EnsureAdminCredential` 创建或重置该 admin 的密码凭据（更新 secret 并重启 api-gateway 即轮换）。未配置密码时管理员仍可用邮箱验证码登录，此时 `ADMIN_BOOTSTRAP_EMAIL` 必须为可收信的真实邮箱。
- 测试账号创建（`POST /admin/test-accounts`）仍幂等创建 `account_type=test` 账号，但不再生成/重置密码，响应不再返回密码。使用显式真实邮箱创建的测试账号可走邮箱验证码登录；`@test.local` 合成邮箱仅作数据种子，不能登录。
- 除 env 开关控制、仅限指定 test 账号的评审登录 `POST /auth/login/reviewer`（#796，默认关闭）外，不提供通用 test 密码登录例外；通用人类密码入口仍只有仅限 admin 的 `POST /auth/login/admin-password`。

## 依赖关系

- 依赖 `user` 的 `CreateUser`、按 email 查询与 email 唯一约束。
- 验证码邮件经 resource-rpc mail 服务的 `SendTemplateEmail` 发送。
- 跨域鉴权读（`AccountsGuard`）用于 Agent 凭证管理与管理员密码凭据设置；Passkey 使用独立账号状态只读投影。

## 扩展点

- 手机号验证码、微信扫码等后续登录方式可新增 adapter；当前不实现。
- token：支持刷新 token、登出吊销、密钥轮换和 gateway 统一鉴权属于后续工作。
- OAuth/OIDC 登录与 mail-web SSO 由独立 issue（#730）处理，本服务保留既有 OAuth 边界。
