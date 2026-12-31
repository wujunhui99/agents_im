# Passkey / WebAuthn 登录

日期：2026-12-09。状态：Implemented（自动化验证；未做真实设备验收、未部署）。
分支：`feat/passkey-login`（基于 `origin/main`）。
协议：`agents_im_protocol@v0.11.0`（在 v0.10.0 之上新增兼容 RPC）。

## 背景

identity 域当前人类登录方式为邮箱验证码（`/auth/login/email-code` + `/auth/login/with-email-code`）、
Google/GitHub OAuth 与 Passkey；普通用户的邮箱+密码登录已按 #729 移除，仅独立管理控制台保留
管理员（`account_type=admin`）密码登录（#749）。
本设计参考 `~/code/clink/research/agent-portal-clink-passkey-2026-09-08.md` 的结论，
在 agents_im 自己的 RP（Relying Party）内增加 Passkey，复用现有 JWT + Redis
活跃会话，不新建会话体系，也不引入身份 SaaS。

明确吸收的 Clink 约束：

- 已有账号通过现有登录态确认后才绑定 Passkey；不做「匿名 Passkey 即创建账号」。
- Passkey 绑定 RP ID，不绑定邮箱；登录只按 `credential_id -> account` 解析。
- 多凭证、可撤销；删除最后一个凭证必须保留其它登录方式。
- 不把 Passkey 当作支付/Visa 授权；本功能不触碰 credit/payment 域。
- 不使用前端传入的邮箱决定账号；`account_id` 只来自 BFF 的 JWT。
- 保留邮箱验证码 / OAuth 作为 fallback，不自动发 OTP、不自动提交其它登录。

## 目标 / 非目标

目标：

- 已登录用户 begin/finish 注册 Passkey；匿名 discoverable begin/finish 登录。
- credential 列表、重命名、撤销；最后一个凭证保护。
- RP ID / Name / Origins / TTL / UV / ResidentKey 全部配置化，默认关闭。
- 服务端 challenge、一次性消费、TTL、限流、统一失败、签名计数回退检测。

非目标：

- 不做匿名注册、账号合并、跨 RP 凭证迁移、恢复审核流程、CLI Device Flow。
- 不实现“近期认证（step-up）”：绑定/撤销只要求现有登录态，见风险。
- 不修改 Payment/Visa 授权边界；不新增会话类型。

## 方案

### 分层

```text
web (React)
  └─ POST/GET/DELETE /auth/passkey/*        api-gateway BFF（JWT 鉴权 + DTO）
       └─ auth.v1.Auth/Passkey*            identity-rpc
            ├─ auth/passkey   WebAuthn 校验、ceremony、签名计数、账号资格
            ├─ auth/model     passkey_accounts / passkey_credentials
            ├─ Redis          ceremony(TTL, 一次性) + 固定窗口限流
            └─ auth/logic     issueToken（复用现有 JWT + 活跃会话）
```

- `identity-rpc` 是 auth 数据与 JWT 的属主；Passkey 验证放在这里，BFF 不直接读库。
- `go-webauthn/webauthn v0.13.4` 负责 attestation/assertion 验签（ES256/RS256 等），
  不自实现密码学。选择 v0.13.4 是因为它声明 `go 1.23`，可被仓库 `go 1.25.0`
  与 CI `golang:1.25` 直接构建；v0.16+ 要求 `go 1.25.0` + `toolchain go1.26.x`，
  会在 `GOTOOLCHAIN=local` 的构建环境里引入额外工具链下载风险。
- 前端使用 `@simplewebauthn/browser@14.2.0`（锁定精确版本，动态 import）。

### 数据模型（迁移 043）

`passkey_accounts (account_id, rp_id, user_handle, created_at)`

- 主键 `(account_id, rp_id)`；`user_handle` 32 字节 CSPRNG，唯一、不含 PII，
  同一账号的多条 credential 复用。
- `rp_id` 入库，验证时与当前配置比对，避免把另一环境 credential 混用。

`passkey_credentials (id uuid, account_id, rp_id, credential_id, public_key,
sign_count, transports, aaguid, backup_eligible, backup_state, name,
created_at, last_used_at, revoked_at)`

- `credential_id bytea` 全局唯一（原始字节，不做大小写/编码归一）。
- `revoked_at` 软删；登录/列表只读未撤销行。
- 不保存私钥、challenge、assertion 原文、生物特征。`sign_count` 用 bigint 承载
  uint32（0 合法），回退在应用层判定。

### 流程

注册（需登录）：

1. `POST /auth/passkey/register/begin` → BFF 从 JWT 取 `account_id` → RPC 生成
   `userHandle`（首次）与 `PublicKeyCredentialCreationOptions` → 返回
   `ceremony_id + public_key + expires_in_seconds`。
2. 浏览器 `navigator.credentials.create()`（SimpleWebAuthn）。
3. `POST /auth/passkey/register/finish` → 一次性消费 ceremony → 校验
   challenge/Origin/RP ID/UP/UV/attestation → 写入 credential。

登录（匿名 discoverable）：

1. `POST /auth/passkey/login/begin` → 无 `allowCredentials`、无账号/邮箱。
2. 浏览器 `navigator.credentials.get()`，用户选择可用 Passkey。
3. `POST /auth/passkey/login/finish` → 消费 ceremony → 按 `credential_id` 反查
   credential 与账号 → 校验 userHandle 一致、账号资格、签名、UV、RP/Origin →
   检查 `sign_count` → 更新 `last_used_at` → 复用 `issueToken` 签发 JWT 并写 cookie。

管理：

- `GET /auth/passkey/credentials`：仅自己的凭证；返回
  `fallback_login_available` 供前端提示最后一个凭证风险。
- `PATCH /auth/passkey/credentials/:id`：重命名，归属不符返回 404。
- `DELETE /auth/passkey/credentials/:id`：软删；删除最后一个且账号无已验证邮箱时
  返回 `PASSKEY_LAST_CREDENTIAL`（HTTP 409）。撤销在账号级 Postgres advisory lock
  事务内检查 active 数量，避免两个并发撤销把最后一种登录方式删光。

### challenge / ceremony

- 服务端 CSPRNG 32 字节生成 `ceremony_id`（base64url），不可猜测。
- `webauthn.SessionData`（含 challenge、RP ID、userHandle、expires）JSON 存 Redis：
  key `agents_im:passkey:<rpId>:ceremony:<id>`，TTL = `PASSKEY_CHALLENGE_TTL`。
- finish 用 Lua `GET + DEL` 原子消费；重放/过期都返回 `ceremony not found`。
- 客户端提交的任何 challenge 都会被库按服务端 session 校验拒绝。

### 防滥用

- begin/finish 在 identity-rpc 内按 IP（登录）或 account（注册）做固定窗口限流：
  登录 30/分钟、注册 20/分钟。没有用路由级全局 token bucket，避免一个用户
  影响所有登录。
- 输入上限：`credential_json` ≤ 64KiB；名称 ≤ 120 rune。
- 登录失败统一 `UNAUTHENTICATED "passkey authentication failed"`：未知 credential、
  已撤销、账号不存在/停用、userHandle 不匹配、验签失败都不可区分。
- 日志只记录 account/category；不记录 challenge、public key、assertion 原文、
  credential 私钥（客户端持有，服务端从不接收）。
- 账号资格：账号存在、有 profile、有邮箱、`account_type != agent`；当前
  `accounts` 没有人类账号停用位，资格判断集中在 `accountEligible`，未来接入
  停用状态只需改这一处。

## 配置

ConfigMap `agents-im-config` / 环境变量（默认关闭）：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PASSKEY_ENABLED` | `false` | 未验证环境不得默认开启 |
| `PASSKEY_RP_ID` | `agtim.io` | 裸域名，不含 scheme/port/path |
| `PASSKEY_RP_NAME` | `Agents IM` | 认证器展示名 |
| `PASSKEY_ORIGINS` | `https://agtim.io` | 逗号分隔，必须 https（localhost 例外）且匹配 RP ID |
| `PASSKEY_CHALLENGE_TTL` | `5m` | 限制在 30s–15m |
| `PASSKEY_REQUIRE_USER_VERIFICATION` | `preferred` | `preferred`/`required`/`discouraged` |
| `PASSKEY_RESIDENT_KEY` | `preferred` | `preferred`/`required`/`discouraged` |

环境矩阵：

- production：ConfigMap 设置 `PASSKEY_RP_ID=agtim.io`、`PASSKEY_ORIGINS=https://agtim.io`，RP `agtim.io`。
- UAT：`deploy/k8s/uat.yaml` 的 `identity-rpc-uat` 覆盖
  `PASSKEY_RP_ID=uat.agtim.xyz`、`PASSKEY_ORIGINS=https://uat.agtim.xyz`，
  `PASSKEY_ENABLED=false`；`api-gateway-uat` 同样保持 false。
- 启用时必须同时把两处改成 `true`，并确认 ingress 的 HTTPS Origin。

RP ID 只有域名；Passkey 绑定 RP ID。UAT 与 production 使用不同 RP ID，
避免 browser 把一套凭证跨环境复用（后端也会比对 `rp_id`）。

## API 契约

HTTP（BFF，`{code,message,data}` 包封）：

```text
POST   /auth/passkey/login/begin        public   → {ceremony_id, public_key, expires_in_seconds}
POST   /auth/passkey/login/finish       public   → AuthResp（JWT + user）
POST   /auth/passkey/register/begin     JWT      → {ceremony_id, public_key, expires_in_seconds}
POST   /auth/passkey/register/finish    JWT      → {id,name,created_at,...}
GET    /auth/passkey/credentials        JWT      → {credentials[], fallback_login_available}
PATCH  /auth/passkey/credentials/:id    JWT      → credential
DELETE /auth/passkey/credentials/:id    JWT      → {revoked, remaining_count}
```

`public_key` 是解包后的 WebAuthn `publicKey` options 对象（不是字符串）。
`credential_json` 是浏览器 WebAuthn response 的 JSON 字符串。

gRPC（`auth.v1.Auth`，协议仓库 v0.11.0）：`PasskeyRegistrationBegin/Finish`、
`PasskeyLoginBegin/Finish`、`ListPasskeys`、`RenamePasskey`、`RevokePasskey`。
新增 message/rpc 为兼容变更，不修改既有字段。

## 前端

- 登录页：仅在 `PublicKeyCredential` 存在且 `/features.passkey_enabled=true` 时
  显示「使用通行密钥登录」；取消/失败有独立文案；邮箱验证码表单始终保留，
  不自动发 OTP、不自动提交。
- 「我的」页 `PasskeySettings`：添加、列表（名称/创建/最后使用/备份标记）、
  重命名、两步确认撤销；最后一个凭证且无 fallback 时显示警告并禁用撤销。
- 中英文 i18n；加载/空/错误/成功态；窄屏纵向布局。

## 兼容与回滚

- 默认 `PASSKEY_ENABLED=false`：不注册、不显示入口，既有登录完全不变。
- 数据库迁移只新增两张表，不改 `accounts`/`auth_credentials`；应用回滚后表可保留。
- 关闭开关即关闭 begin/finish（RPC 返回 503）；已注册 credential 数据保留，
  重新开启可继续使用；已签发 JWT 按既有 TTL/单设备会话合同处理，不因关闭开关失效。
- 前端回滚：旧前端不认识 `/auth/passkey/*`，但路由与按钮都不出现，无影响。
- 协议回滚：`go.mod` 可退回 v0.10.0；新增 RPC 不被旧代码调用。
- 完整回滚 SQL：

```sql
drop table if exists passkey_credentials;
drop table if exists passkey_accounts;
```

## 验证

自动化：

```bash
go build ./...
go test ./...
cd web && npm run lint && npx vitest run && npm run build
```

覆盖：

- identity `passkey` 单测：注册/登录成功、discoverable、ceremony 过期/重放、
  篡改 challenge、未知 credential 与停用账号统一失败、sign_count 回退/0 计数、
  最后一个凭证保护、跨账号不可操作、开关关闭。
- `auth/config`：默认关闭、环境覆盖、RP/Origin 不匹配、http、TTL/策略非法。
- `auth/logic`：统一失败映射、`PASSKEY_LAST_CREDENTIAL` 跨 gRPC 边界还原。
- BFF：`public_key` 解包、account 来自 JWT、匿名拒绝、畸形 options。
- web：能力检测、取消识别、begin→start→finish 成功、注册成功/Cancel/失败、
  列表/重命名/撤销/最后凭证提示、登录页 fallback。

**未验收**：真实设备（Mac Safari/Chrome、iPhone、Android、Windows Hello、
外接安全密钥、跨设备/第三方密码管理器）、真实 HTTPS/RP 域名、浏览器兼容矩阵。
虚拟认证器与单测只算自动化验证，不能声称真实设备 Passkey 已验收。

## 风险 / 未完成

- 绑定/撤销只要求现有 JWT，没有 5 分钟近期认证（step-up）。JWT 被盗时可被
  用来注册新 Passkey；后续应加 recent-auth 或 reauth ceremony。
- `accounts` 没有人类账号停用字段；“停用”目前映射为无 profile/无邮箱/Agent。
  若产品需要真正禁用账号，应新增统一状态并让所有登录路径检查。
- ceremony 只靠不可猜测的 `ceremony_id` 绑定，没有额外 host-only cookie/浏览器
  事务绑定；CSRF 风险低（finish 需要有效 assertion），但可作为加固项。
- 删除最后一个凭证的 fallback 判定为“已验证邮箱（邮箱验证码登录）”；人类密码登录已移除，
  历史 `auth_credentials` 密码行不再计入 fallback。
- Passkey 登录不消除 localStorage JWT 被 XSS 窃取的风险；本 PR 不改变会话存储。
- 未做真实设备与跨环境 RP 隔离的运行态验收；未部署、未改生产数据。
