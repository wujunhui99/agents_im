# 登录设备 / 活跃会话（multi-device sessions）

适用场景：改动登录会话、`/auth/devices`、退出全部设备，或排查「登录后另一台设备被踢」「撤销后 token 还能用」。

## 1. 背景与结论

改造前（`b2963bb5` 及更早）会话模型是 **per-device 单会话**：

- JWT 无状态（HS256），但带 `jti` / `device_type` / `login_ip`；
- Redis HASH `user_active_sessions:{userID}`：`device_type -> jti`；
- 边缘（api-gateway REST + msg-gateway WS 握手）用 `pkg/middleware.SessionStore.Validate`
  校验 `jti` 必须等于该 device 的当前 jti；
- Web 端登录从不传 `device`（空串），Google/GitHub 固定 `"web"`，因此**同一账号第二次
  密码登录会覆盖同一个 HASH 字段，把上一次登录踢掉**。结论：改造前并不支持多设备并存，
  也没有会话列表，「退出所有设备」按钮是 disabled 占位、无后端接口。

改造后：每条登录是一个独立的 jti 记录，互不覆盖；提供列表、单设备撤销、退出全部；
撤销在服务端校验路径生效（不是只删列表）。

## 2. 存储布局（无 DB migration）

会话仍然只存 Redis（与改造前一致），所以**没有 PostgreSQL migration**，也没有回滚 SQL。

| Key | 类型 | 内容 | TTL |
| --- | --- | --- | --- |
| `auth_sessions:{userID}` | HASH | `jti -> JSON`：`device/device_name/user_agent/ip/auth_provider/created_at/expires_at` | 登录时写入，取 JWT TTL |
| `auth_session_seen:{userID}` | HASH | `jti -> unix_ms`，最近一次通过鉴权的时间（每进程 5 分钟节流写） | 24h |
| `user_active_sessions:{userID}` | HASH | `device_type -> 最新 jti`（**legacy 别名**，双写/双读） | JWT TTL |

设计要点：

- **不互踢**：`Create` 只 `HSET` 自己的 jti，不删除其它 jti；同一 device 也可以有多个会话。
- **上限淘汰**：`SessionMaxPerUser`（identity-rpc / oauth，默认 20，YAML 可配）。
  超出时按 `created_at` 淘汰最旧会话，**绝不淘汰本次新建的 jti**；过期（`expires_at`）记录
  不占名额且优先清理。
- **legacy 别名保留**：老 token 仍可通过 `device_type -> jti` 命中；Rust `wsfanout` 原型
  仍能 `HGET user_active_sessions:{user} {device}`。限制见 §7。
- 不存 token / refresh token / secret。`jti` 只作为撤销句柄返回给本人。

## 3. 会话元数据

- 登录请求的 `User-Agent` 由 BFF 通过 gRPC metadata `x-client-user-agent` 透传
  （`pkg/useragent.MetadataKey`），identity-rpc 读取后写入记录；Google/GitHub 在回调
  HTTP 请求里直接读取。**不从请求体读取**，客户端无法伪造。
- `device_name` 由 `pkg/useragent.Describe` 从固定常量拼装（如 `macOS · Chrome`），
  原始 UA 不会进入 label，天然防 HTML 注入；原始 UA 经 `RawUserAgent` 去控制字符、
  截断 256 字符后存储。
- `device_type`（JWT claim，老字段）：客户端没传时由 UA 推导为 `macos/windows/linux/…`，
  不再把所有 Web 登录压成空串或固定 `web`。
- IP 来自连接（`X-Forwarded-For` 第一跳 / RemoteAddr），原样返回给本人；不额外脱敏。

## 4. HTTP API（均 `auth: required`）

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/auth/devices` | 当前账号活跃会话列表 + 总数；`current` 用 jti 比对，不靠 UA |
| DELETE | `/auth/devices/:id` | 撤销一条会话；`:id` 是 jti。不存在 / 不属于自己 → 404 |
| POST | `/auth/logout-all` | 撤销全部会话；`{"keep_current": true}` 可保留当前会话 |

响应（`{code,message,data}` 包封）：

```json
{
  "total": 2,
  "devices": [
    {
      "id": "0d6f…",
      "device": "macos",
      "device_name": "macOS · Chrome",
      "ip": "203.0.113.9",
      "user_agent": "Mozilla/5.0 …",
      "auth_provider": "password",
      "current": true,
      "created_at": "2026-12-13T03:00:00Z",
      "last_seen_at": "2026-12-13T03:02:11Z"
    }
  ]
}
```

- 越权撤销返回 **404 NOT_FOUND**（而非 403），避免用 session id 探测他人会话。
- `logout-all` 默认撤销全部（含当前）；前端在成功后走本地登出。
- 旧 token 兼容：没有 per-jti 记录但通过 legacy 别名鉴权成功的 token，列表会**用当前请求
  的 IP/UA 合成一条 `current` 记录**（`created_at` 为空），不伪造登录时间；这类会话可被
  单设备撤销（按 legacy 值匹配）或退出全部一起撤销。它们最多存活到 JWT 过期（默认 24h）。

## 5. 撤销语义

- 边缘校验：REST 请求与 WS 握手都走 `gatewayauth.Authenticate` → `SessionStore.Validate`，
  校验 `jti` 是否是 `auth_sessions:{userID}` 的字段（老 token 回退到 legacy 别名）。
  撤销后，该 jti 的下一次 REST 请求返回 401，新的 WS 握手被拒绝。
- 已建立的 WS 连接不会被主动断开（msg-gateway 没有会话广播）。**这是已接受的限制**：
  撤销只保证下一次鉴权失败；如需即时踢下线，需要另加 WS 会话广播（未做）。
- 边缘有正向 session cache（`SessionCache.TTLMillis`，默认 2s，上限 3s，只缓存成功）。
  因此撤销最迟约 3s 后在全链路生效，多副本各自过期。该窗口与改造前「登录/踢人」语义一致。
- 撤销者只能操作自己的 jti：store 的 key 由登录用户 id 派生，他人 jti 查不到。

## 6. 登录路径覆盖

所有会签发人类 JWT 的入口都写独立会话：

- email/password（`/auth/login`）
- 邮箱验证码登录（`/auth/login/with-email-code`）
- 注册即登录（`/auth/register`）
- Passkey（`/auth/passkey/login/finish`）
- Google / GitHub（oauth 回调里 `issueSocialLogin`）
- Agent 密码登录（`/agent/auth/login`）同样写会话（agent 账号也能看到自己的列表）

内部服务 token（`IssueServiceAgent`）与 MCP OAuth access token 不创建登录会话（设计如此）。

## 7. 兼容、回滚与已知限制

- **回滚**：旧代码只读 `user_active_sessions`。回滚后新 key 会被忽略并自然过期；但回滚前
  产生的多会话 token 只有「该 device 最新 jti」能继续用，其余会 401 —— 这是回滚的一次性
  影响，不需要数据修复，也不需要 migration down。
- **legacy 会话**：老 token 不计入列表的独立元数据（无设备名/时间），只能整体退出或按 jti
  单独撤销；≤24h 自然过期。
- **wsfanout 原型**：只认 legacy 别名的「该 device 最新 jti」，因此多设备时只有最新会话能
  连该原型；UAT/prod 的 WS 入口是 msg-gateway（Go），不受影响。若 wsfanout 转正，需要让它
  改读 `auth_sessions`。
- **设备名**：来自 UA 的尽力而为标签，不是硬件指纹；无法区分同 OS/同浏览器的两台机器。
- **last_seen_at**：最多 5 分钟粒度（节流写），且只在该会话有鉴权请求时更新。

## 8. 验证

本地（无需 PostgreSQL）：

```bash
go test ./service/api-gateway/internal/http/auth/... ./pkg/middleware/... ./pkg/gateway/auth/... -count=1
cd web && npx tsc --noEmit && npx vitest run src/components/DeviceSessions.test.tsx src/api/devices.test.ts
```

其中 `device_flow_test.go` 用 miniredis + 真实 JWT manager + 真实 `RedisSessionStore` +
真实边缘 authenticator 复现 UAT 场景：两次登录 → 列表 2、current 正确 → 撤销 B 后 B 401、
A 仍可用 → 越权撤销 404 → 退出全部后全部 401。

UAT（部署后，邮箱验证码登录两次）：

```bash
API=https://uat.agtim.xyz
# 1) 两次 /auth/login/with-email-code 拿两个 token（code 由邮箱收到）
# 2) A 调 GET /auth/devices → total=2 且 current 指向 A
# 3) A 调 DELETE /auth/devices/<B id> → B 请求 /me 401，A 仍 200（缓存最多等 3s）
# 4) A 调 POST /auth/logout-all → A 下次 /me 401
# 5) 用另一账号 token 撤销 A 的会话 → 404，A 仍可用
```
