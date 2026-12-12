# Auth Service 第一阶段产品规格

状态：Draft

## 背景

`auth` 是认证边界，负责注册、登录、密码哈希和 token 签发。Account Service 已提供账号资料权威能力，`auth` 注册流程必须依赖 V0 `user-rpc` 的 `ExistsByIdentifier` 和 `CreateUser`，但不能把密码、密码哈希、salt、验证码或第三方登录凭据写入 Account profile 模型或响应。

## 目标

- 支持账号密码注册。
- 支持账号密码登录。
- 注册前按唯一标识符检查账号是否已存在。
- 注册成功时创建 account 资料，并在 auth 内部保存密码哈希与 salt。
- 登录成功后签发带过期时间的 JWT access token。
- 提供 token 校验接口，便于后续 gateway 或其他服务验证登录态。
- 为手机号验证码、微信扫码登录等后续方式保留扩展点，但第一阶段不实现。

## 非目标

- 不实现手机号验证码注册或登录。
- 不实现微信扫码、OAuth 或第三方登录。
- 不实现密码找回、多因素认证、设备管理、刷新 token 或登出黑名单。
- 不维护账号展示资料、好友关系或群成员关系。
- 不把 `password`、`password_hash`、`salt` 等认证秘密写入 Account Service。

## 用户场景

### 账号密码注册

1. 客户端提交 `email`、邮箱验证码和 `password`，可选提交 `display_name`、`name`、`gender`、`birth_date`、`region`。`identifier` 已废弃（#704），传了会被拒绝。
2. `auth` 校验邮箱并检查 `accounts.email_normalized` 是否已被占用。
3. 如果邮箱已存在，注册失败。
4. 如果不存在，`auth` 调用或适配 Account Service 的 `CreateUser` 创建基础资料。
5. `auth` 生成 password_hash，并仅在 auth 内部保存认证记录。
6. `auth` 签发 token 并返回 `user_id`、`email`、`token`、`expires_at`。

验收标准：

- 重复 `email` 返回明确冲突错误（大小写归一化后比较）。
- 注册响应不包含明文密码、密码哈希或 salt。
- Account profile 模型与 Account Service 响应不出现任何认证秘密字段。
- 注册成功后可用返回 token 通过 auth token 校验。

### 账号密码登录

1. 客户端提交 `email`（trim + 小写归一化）和 `password`。
2. `auth` 经 `accounts.email_normalized` 查询内部认证记录。
3. `auth` 使用 password_hash 校验密码。
4. 校验通过时签发新 token。

验收标准：

- 不存在账号或密码错误均返回同一条认证失败文案，不泄露账号是否存在。
- 登录成功返回 `user_id`、`email`、`token`、`expires_at`。
- 登录响应不包含明文密码、密码哈希或 salt。

### Token 校验

1. 调用方提交 token。
2. `auth` 校验 token 签名和过期时间。
3. 校验成功时返回 `valid=true`、`user_id`、`expires_at`。

验收标准：

- token 必须有过期时间。
- 过期、签名非法或格式错误的 token 返回未认证错误。
- 第一阶段 token 使用 HS256 JWT compact serialization；受保护 API 使用 Bearer token 鉴权。

## 第一阶段接口

### `POST /auth/register/email-code`

注册前请求邮箱验证码。Auth 生成 6 位数字验证码，只保存验证码哈希与过期/尝试元数据，并通过内部 `third-rpc` 调用 `SendTemplateEmail` 发送模板邮件；Auth 不直接调用腾讯云 SES。

请求：

```json
{
  "email": "alice@example.com"
}
```

响应：

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "email": "alice@example.com",
    "expire_minutes": 10
  }
}
```

失败语义：

- 邮箱格式非法返回参数错误。
- 发送过于频繁返回限流错误。
- mail RPC 未配置或调用失败时显式失败，不假成功。

### `POST /auth/register`

请求：

```json
{
  "email": "alice@example.com",
  "email_verification_code": "123456",
  "password": "example-password",
  "display_name": "Alice",
  "name": "Alice",
  "gender": "female",
  "birth_date": "1996-05-02",
  "region": "Shanghai"
}
```

注册必须携带与 `email` 匹配的未过期、未使用验证码。验证码错误、过期、重复使用或尝试次数过多均拒绝注册。

响应：

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "user_id": "443081672744960000",
    "email": "alice@example.com",
    "token": "<token>",
    "expires_at": "2026-04-29T12:00:00Z"
  }
}
```

### `POST /auth/login`

请求：

```json
{
  "email": "alice@example.com",
  "password": "example-password"
}
```

响应同注册。

### `POST /auth/validate`

请求：

```json
{
  "token": "<token>"
}
```

响应：

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "valid": true,
    "user_id": "443081672744960000",
    "expires_at": "2026-04-29T12:00:00Z"
  }
}
```

### `POST /auth/password`

忘记密码第三步（不是找回密码）：用户先用邮箱验证码登录拿到 JWT，再带 Bearer token 设置新密码。生产 Web 不展示「邮箱验证码登录」入口；`POST /auth/login/email-code` 与 `POST /auth/login/with-email-code` 仅由忘记密码流程调用，但接口本身是 passwordless 登录能力，部署与安全评审需要知悉。

请求头：`Authorization: Bearer <access_token>`。体里只有新密码，账号由 token 决定，**不接受客户端自报 account_id/email**：

```json
{
  "password": "new-example-password"
}
```

响应：

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "changed": true
  }
}
```

规则：

- 只允许人类账号（`user`/`admin`/`test`）；`agent` 账号、未知账号统一返回 403 `FORBIDDEN`，不泄露账号是否存在。
- 密码沿用现有注册规则：8~128 字符；不合规返回 400。
- 只更新 `auth_credentials` 的 bcrypt 哈希；当前 JWT 与既有单设备会话保持有效，不会把本次请求踢下线。
- 按账号固定窗口限流：10 次/分钟，超出返回 429。

## 依赖关系

- `auth` 依赖 `user` 的 `CreateUser` 与 email 唯一约束（`ExistsByEmail` 用于查询）。
- 当前无真实 RPC 网络时，允许通过接口 adapter 调用 user logic/repository。
- 后续接入 go-zero RPC 后，将 adapter 实现替换为 `user-rpc` client，auth 业务逻辑不直接依赖 user repository。

## 扩展点

- 手机号验证码：后续新增验证码发送、校验、手机号绑定和手机号登录 adapter。
- 微信扫码：后续新增扫码会话、二维码状态轮询、微信身份绑定和登录 adapter。
- token：当前签发 JWT access token，payload 至少包含 `user_id`、`email`、`iat`、`exp`；后续支持刷新 token、登出吊销、密钥轮换和 gateway 统一鉴权。
- 密码哈希：第一阶段使用标准库实现的 salted iterative SHA-256；生产化前应切换为 Argon2id、bcrypt 或 scrypt。

## 风险与待决

- `auth` 创建 user 资料后再保存密码哈希，跨服务场景需要补偿、幂等或事务外盒机制处理部分失败。
- token 密钥管理、轮换策略和刷新 token 生命周期需要后续安全设计。
- 账号锁定、登录失败次数限制、密码强度策略第一阶段只做最小校验，后续需要加强。
