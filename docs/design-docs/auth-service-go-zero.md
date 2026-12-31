# Auth Service Go-Zero 实现设计

状态：Current（#729 起普通用户人类账号密码认证已移除；独立管理控制台保留仅限 admin 的密码登录）

## 背景

`identity-rpc` 同时承载 `user.v1.User` 与 `auth.v1.Auth` 两个域；auth 域数据模型位于 `service/identity/rpc/internal/auth/model`，逻辑位于 `service/identity/rpc/internal/auth/logic`，Passkey 能力位于 `internal/auth/passkey`，BFF 位于 `service/api-gateway/internal/http/auth`。普通人类用户登录方式为邮箱验证码、Google、GitHub、Passkey（无密码）；管理员（仅 `account_type=admin`）另可在独立 console 使用邮箱+密码登录。Agent 账号保留独立的 Agent 认证与 client credential 流程。

## 服务组成

### identity-rpc（auth.v1.Auth）

职责：

- 人类邮箱验证码注册/登录、token 校验。
- 人类 Passkey/WebAuthn 注册与登录。
- 管理员密码登录与管理员密码凭据设置（仅 `account_type=admin`，服务独立 console）。
- Agent 注册/密码登录/邮箱验证/密码重置/凭证轮换与撤销。
- 只读写 auth 域数据（`auth_credentials`、`auth_email_verification_tokens`、`agent_credentials`、`passkey_*`）。
- 通过 user 域读取/创建账号资料（进程内 user server）。

RPC 方法（当前）：

- `RequestRegistrationEmailCode(RegistrationEmailCodeRequest) returns (RegistrationEmailCodeResponse)`
- `Register(RegisterRequest) returns (AuthResponse)`（仅邮箱验证码 + 资料，不保存密码）
- `SendLoginEmailCode(LoginEmailCodeRequest) returns (LoginEmailCodeResponse)`
- `LoginWithEmailCode(LoginWithEmailCodeRequest) returns (AuthResponse)`
- `Login(LoginRequest) returns (AuthResponse)`（仅 admin 密码登录；user/test/Agent 统一拒绝）
- `EnsureAdminCredential(EnsureAdminCredentialRequest) returns (EnsureAdminCredentialResponse)`（仅 admin 密码凭据创建/重置）
- `ValidateToken` / `ParseToken`
- Passkey：`PasskeyRegistrationBegin/Finish`、`PasskeyLoginBegin/Finish`、`ListPasskeys`、`RenamePasskey`、`RevokePasskey`
- Agent：`RegisterAgent`、`LoginAgent`、`VerifyAgentEmail`、`ResendAgentVerification`、`RequestAgentPasswordReset`、`ResetAgentPassword`、`RotateAgentCredential`、`RevokeAgentCredential`
- 已移除（proto 兼容方法在 server 上不实现，返回 Unimplemented）：`ChangePassword`、`EnsureTestCredential`；旧通用端点和普通用户密码流程已由 #729 移除。

### api-gateway auth BFF

对外 HTTP 接口：

- 公开：`POST /auth/register/email-code`、`POST /auth/register`、`POST /auth/login/email-code`、`POST /auth/login/with-email-code`、`POST /auth/login/admin-password`（仅 admin 账号；按 IP+email 限流）、`POST /auth/login/reviewer`（#796 默认关闭；仅 `REVIEW_LOGIN_ENABLED` + `REVIEW_LOGIN_EMAIL` 指定的 `account_type=test` 账号；独立 IP+email 限流并写共享 SSO cookie）、`POST /auth/validate`、Passkey login begin/finish。
- 需登录：Passkey 管理、`/agent/credentials/*`。
- 已移除：通用人类密码登录 `POST /auth/login`、`POST /auth/password`（路由表 `deploy/k8s/routes.yaml` 与本地副本同步删除）；管理员独立密码入口为新端点 `/auth/login/admin-password`。
- Agent：`/agent/auth/register|login|verify-email|resend-verification|forgot-password|reset-password`。

Google/GitHub OAuth 由 `service/identity/oauth` 提供（`/auth/google/*`、`/auth/github/*`），登录成功签发与邮箱验证码登录相同的 JWT/活跃会话并写 host-only HttpOnly 会话 cookie。

## 数据模型

- `auth_credentials`：`account_id`、`password_hash`、`password_algo`。普通用户/test 人类账号不使用密码，其历史行保留但休眠；新的人类注册不创建行。当前仅 Agent 密码登录/重置/注册与 admin 控制台密码登录/bootstrap 读写该表。
- `auth_email_verification_tokens`：验证码哈希、用途（注册/登录/Agent 注册/Agent 重置）、过期与尝试次数。
- `agent_credentials`、`passkey_accounts`、`passkey_credentials` 保持原有 schema。
- 不做破坏性迁移；不删除历史密码列/行。

## 注册与登录流程

### 人类注册

1. 校验 `email`（trim + 小写归一化）与保留测试域（`@test.local` 拒绝公开注册）。
2. 校验邮箱占用（`accounts.email_normalized`，在消费验证码之前）。
3. 消费注册验证码（bcrypt 校验验证码哈希）。
4. 调用 `CreateUser` 创建带 `email_verified_at` 的账号；不写 `auth_credentials`。
5. 签发 token 并返回。

### 人类邮箱验证码登录

1. `SendLoginEmailCode` 只对已存在的人类账号发信，统一响应避免枚举。
2. `LoginWithEmailCode` 统一失败文案，消费验证码后签发 token 与活跃会话。

共享注册域策略（#728）：`auth` 注册与注册验证码发码前调用
`service/identity/accountpolicy.ValidateHumanRegistrationEmail`，拒绝产品自有邮箱域
（`agtsi.xyz`/`agenticim.xyz`/`agtim.io`/`agtrsi.xyz`，精确匹配、大小写不敏感）新建人类账号，
返回 `INVALID_ARGUMENT`；已存在账号登录不受影响，详见
[human-registration-domain-block.md](./human-registration-domain-block.md)。`user-rpc CreateUser`
也对人类账号创建执行同一策略兜底。

### 密码哈希工具

`logic/password_rules.go` 的 bcrypt 哈希/校验用于 Agent 密码、Agent client secret、邮箱验证码哈希与管理员密码登录/bootstrap；普通用户密码登录/修改密码逻辑已删除。

## Token 与错误处理

- HS256 JWT + Redis 活跃会话（per-device 单会话）；`ValidateToken`/`ParseToken` 校验签名、过期与活跃会话。
- 统一 apperror：`InvalidArgument` 400、`Unauthenticated` 401、`AlreadyExists` 409、`Internal` 500。
- 登录失败（验证码错误/过期、账号不存在）统一返回 `UNAUTHENTICATED`，避免账号枚举。

## Passkey fallback

删除最后一个 Passkey 时只把“已验证邮箱（邮箱验证码登录）”视为其它登录方式；历史 `auth_credentials` 密码行不再计入 fallback。Passkey 登录成功写与邮箱验证码登录相同的 JWT/会话 cookie。

## Admin / Test 账号

- 管理员 bootstrap 幂等确保管理员账号存在；配置 `ADMIN_BOOTSTRAP_PASSWORD` 时还会调用 `EnsureAdminCredential` 创建/重置该 admin 的密码凭据（更新 secret 并重启 api-gateway 即轮换）。未配置密码时仍可通过 `ADMIN_BOOTSTRAP_EMAIL` 的邮箱验证码登录。
- `POST /admin/test-accounts` 只创建 `account_type=test` 账号，不生成密码；显式真实邮箱的测试账号可走邮箱验证码登录，`@test.local` 合成邮箱仅作数据种子。
- 唯一的 env 门控 test 密码登录例外是 #796 的评审登录 `/auth/login/reviewer`：默认关闭，只接受 `REVIEW_LOGIN_EMAIL` 指定且 `account_type=test` 的已存在账号，密码哈希来自 `REVIEW_LOGIN_PASSWORD_HASH`（bcrypt），可用 `REVIEW_LOGIN_EXPIRES_AT` 过期；管理员、普通用户、Agent 与未知账号一律拒绝。admin 密码登录端点公开但服务端强制 `account_type=admin`，按 (IP, email) 限流；两条路径的 limiter 相互独立。

## 测试与验证

- identity auth 包单测覆盖：邮箱验证码注册（不写密码凭据）、邮箱验证码登录、管理员密码登录与凭据设置、评审登录（默认关闭/邮箱不匹配/非 test 拒绝/错误密码/合法 bcrypt 签发 token/非法或缺失哈希 fail closed/过期配置）、token 校验、Agent 流程、Passkey fallback 仅验证邮箱。
- api-gateway 路由表测试固定公开路由清单（含 `/auth/login/admin-password` 与 `/auth/login/reviewer`），确认通用 `/auth/login` 与 `/auth/password` 不在路由表中；两份 route YAML 必须一致。评审登录 handler/logic 单测覆盖开关与白名单、独立限流、通用错误、只接受 test 响应、成功写共享 SSO cookie。
- Web 单测覆盖：邮箱验证码登录/注册、Passkey 登录与 fallback、无密码/忘记密码/重置密码 UI、Google/GitHub 入口。

验证命令：

```bash
go test ./service/identity/rpc/internal/auth/...
go test ./service/api-gateway/...
npm --prefix web run test:run
npm --prefix web run lint
npm --prefix web run build
scripts/verify-static.sh
git diff --check
```
