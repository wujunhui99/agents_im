# 去掉 identifier：email 成为唯一登录与账号标识

状态：Implemented（2026-12，issue #704 / drop-identifier）
影响域：account(identity) / auth / gateway(BFF) / admin / web / 契约仓库 `agents_im_protocol`

## 背景与目标

历史上账号有两条“唯一身份”：

- `accounts.identifier`：用户名/账号，3–32 位小写字母数字下划线，唯一索引 `accounts_identifier_uniq`；
- `accounts.email_normalized`：注册邮箱，唯一部分索引 `accounts_email_normalized_uniq`（`#014` 起）。

注册已强制邮箱验证码，但登录、查重、公开资料查询、好友/群成员展示、管理后台建号仍以
`identifier` 为主键语义，导致：

- 一个账号两个唯一键，注册要同时查重、写两列；
- 测试账号（无邮箱）只能靠 identifier 登录，与“邮箱登录”形成两套路径；
- API/DB/前端都要同时搬运 identifier 和 email，展示口径不一致。

本设计把 **email 作为唯一登录与唯一账号标识**，identifier 从领域语义中移除：

1. 登录只接受 email（trim + 小写归一化）；
2. 注册、验证码、查重全部基于 email；
3. identifier 列保留一个发布周期（可空、非唯一），代码停止读写，后续迁移删除；
4. 旧客户端伪造 identifier 请求时返回明确 400，不做静默映射；
5. 已登录用户的旧 JWT（含 `identifier` claim）在过期前继续可用。

非目标：不改消息/群/好友领域语义；不引入手机号/第三方登录；不重命名 `user_id`
（仍是 account id 的 V0 公共别名）。

## 1. identifier 使用点盘点

### 1.1 数据库

| 位置 | 现状 | 处理 |
|------|------|------|
| `db/migrations/001_init_postgres.sql` | `accounts.identifier text not null` + `accounts_identifier_uniq unique` | 不改已发布 migration；`030` 里 `drop not null` + `drop constraint` |
| `accounts.email_normalized` | `text not null default ''`，部分唯一索引 `accounts_email_normalized_uniq`（`014`） | `030` 幂等 `create unique index if not exists` 确认并保留 |
| `auth_credentials` | `#014` 起不存 email/identifier，按 `account_id` 关联 | 不改表 |
| 测试账号 / admin | `email_normalized=''` | 回填 `<identifier>@test.local` |
| `tests/fixtures/postgres/legacy_agent_trigger_idempotency.sql` | 夹具建了带 identifier 的 `accounts` | 只服务于旧库升级测试，保持历史形状 |

`identifier` 列在第一阶段保留，理由：回滚时可直接恢复旧代码读列；在线 `drop column`
会让回滚不可逆。文档末尾给出后续删除 migration 的触发条件。

### 1.2 identity / auth RPC 与 model

| 文件 | 现状 | 处理 |
|------|------|------|
| `service/identity/rpc/internal/auth/logic/login_logic.go` | `normalizeIdentifier` + `FindAuthByIdentifier` | 改 `normalizeEmail` + `FindAuthByEmail`，失败统一 `Unauthenticated("invalid email or password")` |
| `.../auth/logic/register_logic.go` | 先 `ExistsByIdentifier` 再邮箱查重 | 删 identifier 查重，只保留邮箱占用检查 + 唯一冲突兜底 |
| `.../auth/logic/auth_rules.go` | `normalizeIdentifier` | 删除 |
| `.../auth/logic/convert.go` | `Tokens.Issue(user.Identifier)`、响应填 `Identifier` | 改签发 `email` claim；响应只填 email |
| `.../auth/logic/ensure_{test,admin}_credential_logic.go` | 回填请求里的 identifier | 删除该字段读写 |
| `.../auth/model/auth_credentials_model.go` | `FindAuthByIdentifier` join `accounts.identifier`；`EmailExists` join 凭据 | 改 `FindAuthByEmail` join `email_normalized`；`EmailExists` 只查 accounts |
| `.../auth/model/accounts_guard.go` | 按 id 读 account_type | 不变 |
| `.../user/logic/create_user_logic.go` | `validateIdentifier`、`resolveNames` 回落 identifier | email 必填，display/name 回落 email 本地部分 |
| `.../user/logic/create_test_account_logic.go` | 按 identifier 幂等 | 按 email 幂等；email 缺省由 display_name 生成 `<name>@test.local` |
| `.../user/logic/{get_user_by_identifier,exists_by_identifier}_logic.go` | identifier 查询 | 删除，替换为 `get_user_by_email_logic.go` / `exists_by_email_logic.go` |
| `.../user/logic/user_rules.go` | `validateIdentifier`；唯一冲突文案 | 删除校验；唯一冲突文案改 email |
| `.../user/model/accounts_model.go` | `FindAccountProfileByIdentifier` / `RenameIdentifier` / `ExistsByIdentifier` / 搜索含 identifier | 删除；新增 `FindAccountProfileByEmail`；搜索改为 account_id/email/display_name/name |
| `service/identity/rpc/userclient`、`internal/user/server` | goctl 生成，声明 identifier RPC | 重新生成/按契约更新 |

### 1.3 proto（`agents_im_protocol`）

| 文件 / 字段 | 处理 |
|-------------|------|
| `auth.v1.LoginRequest.identifier` | `deprecated`，保留 tag 1；新增 `email = 5` |
| `auth.v1.RegisterRequest.identifier` | `deprecated`，保留 tag 1；邮箱已存在 `email = 8` |
| `auth.v1.AuthResponse.identifier` | `deprecated`，保留 tag 2，不再赋值 |
| `auth.v1.ValidateTokenResponse.identifier` | `deprecated`，保留 tag 3，不再赋值 |
| `auth.v1.Ensure{Test,Admin}CredentialRequest/Response.identifier` | `deprecated`，保留字段号，不再读写 |
| `user.v1.UserEntity.identifier` | `deprecated`，保留 tag 2 |
| `user.v1.CreateUserRequest.identifier` | `deprecated`，保留 tag 1；email 必填 |
| `user.v1.CreateTestAccountRequest` | 新增 `email = 3`；`identifier` deprecated |
| `user.v1.GetUserByIdentifier` / `ExistsByIdentifier` | RPC 标记 deprecated，实现改为返回 `Unimplemented` 明确失败；新增 `GetUserByEmail` / `ExistsByEmail` |
| `admin.v1.AdminUser.identifier` | `deprecated`，保留 tag 3；新增 `email = 14` |
| `friends.v1.FriendProfile.identifier` | `deprecated`，保留 tag 2，不再赋值（不向好友泄露邮箱） |
| `groups.v1.GroupMember.identifier` | `deprecated`，保留 tag 7，不再赋值 |

选择 **deprecated 保留 + 新增 email 字段**，而不是物理删除：

- 契约仓库 README 把“删除/重命名 field”定义为不兼容变更，需要 `v2` 包；
- 保留旧字段号可让旧客户端继续编译、反序列化不报错，新字段是纯增量，版本只升 minor；
- 旧 identifier 字段保持“永远为空”，行为上等价于删除，语义由本文件记录；
- 待确认无旧客户端后，在 `v2` 包或下一个大版本里 `reserved` 这些字段号。

### 1.4 gateway HTTP（BFF）

| 位置 | 处理 |
|------|------|
| `service/gateway/api/auth.api` / `types/types.go` | `LoginReq.Email`；`RegisterReq` 删 identifier；`AuthData`/`ValidateTokenData` 保留 `identifier` 作为 **deprecated alias = email** |
| `.../auth/logic/auth/*` | 映射 email；旧 `identifier` 请求显式 400 |
| `service/gateway/api/user.api` | `User` 删 identifier 保留 email；`ExistsReq.Email`；`/users/:email`、`/accounts/:email`；新增 `GetUserByEmail`/`ExistsByEmail` 路由 |
| `.../user/logic/user/*` | 按 email 查询/查重；`UpdateMeReq` 不再接受 `identifier` |
| `service/gateway/api/admin.api` | `AdminUser.Identifier` → `Email`；测试账号请求 `email` + `displayName` |
| `.../admin/logic/admin/create_test_account_logic.go` | 按 email 建号；email 缺省由 displayName 生成 `<slug>@test.local` |
| `service/gateway/internal/http/admin/bootstrap/bootstrap.go` | admin bootstrap 改用 email（默认 `admin@test.local`） |
| `service/gateway/api/friends.api`、`groups.api` | 删 identifier 字段（HTTP DTO 是自有契约，可破坏；email 不下发） |
| `deploy/k8s/routes.yaml`、`deploy/k8s/etc/routes.yaml` | rpc 路由由 `ExistsByIdentifier` 改为 `ExistsByEmail` |
| `service/gateway/http_routes.go` | 注册新的 handler 名 |

HTTP 兼容策略（明确）：

- **请求**：旧客户端在 `/auth/login`、`/auth/register`、`/users/exists` 里传 `identifier`
  时，handler 检测到非空 `identifier` 直接返回 `400 InvalidArgument:
  "identifier is no longer supported; use email"`，不做隐式映射。
- **响应**：`AuthData.identifier` / `ValidateTokenData.identifier` 保留为 email 的
  deprecated alias（一个发布周期），方便尚未升级的客户端继续显示；新客户端只用 `email`。
- **路径**：`/users/:identifier` 改为 `/users/:email`，账号 ID 查询继续走 `/me`、
  `/users/:user_id`（现网实际由 friends/groups 的 user_id 路径使用）。

### 1.5 admin

| 位置 | 处理 |
|------|------|
| `service/gateway/internal/http/admin/logic/admin/create_test_account_logic.go` | `email` 建号；不再传 identifier |
| `.../admin/logic/admin/convert.go`、`service/admin/rpc/internal/logic/convert.go` | 输出 email 代替 identifier |
| `service/admin/rpc/internal/logic/users_logic.go` | 搜索直接透传 user-rpc（user-rpc 已改为 email 模糊） |
| `service/admin/rpc/internal/feedbackstore/*_test.go` | 插入 fixture 不再依赖 identifier |
| `console-web/src/pages/AdminConsole.tsx`（issue #749 从 `web/` 迁移） | 测试账号表单改 email；用户列展示 email |

### 1.6 web

| 位置 | 处理 |
|------|------|
| `web/src/api/auth.ts`、`auth/AuthContext.tsx`、`auth/session.ts` | `LoginRequest.email`；session 用户模型 `email` 取代 identifier |
| `web/src/App.tsx` | 登录表单 email；登录前存在性检查改 email |
| `web/src/api/user.ts`、`utils/profileDisplay.ts` | `emailExists` / `getPublicProfileByEmail`；显示名 = display_name → name → email 本地部分 → 未知 |
| `web/src/components/ContactsPage.tsx` | 加好友搜索按 email；展示用 display_name，不再显示 identifier |
| `web/src/features/messages/components/StartChatPanel.tsx`、`utils/groupUtils.ts` | 发起会话按 email 搜索；群成员名回落 display_name/name |
| `web/src/pages/MePage.tsx` | “账号”一栏显示 email |
| `web/src/api/{contacts,groups,admin}.ts` | 删 identifier 字段，admin 用户加 email |
| 单测 `*.test.ts(x)` | 同步改为 email |

### 1.7 测试与脚本

| 位置 | 处理 |
|------|------|
| `service/identity/rpc/internal/**/*_test.go` | fake 从 byIdentifier 改为 byEmail；新增大小写归一、失败不泄露、迁移幂等（集成） |
| `pkg/auth/token/token_jti_test.go` | 签发/解析改为 email；新增“只带 identifier 的旧 token 仍可用” |
| `scripts/dev-demo-data.sh` | 注册/登录改 email（demo 走邮箱验证码外部流程时用固定测试邮箱） |
| `cmd/wsbench/main.go` | login / admin test-account 请求改 email |
| `tests/e2e/*.mjs` | 注册/登录/响应断言改 email |
| `docs/qa/prod-smoke.md` | 冒烟改用 `<name>@test.local` 创建/登录测试账号 |

## 2. 数据迁移方案（`db/migrations/030_drop_account_identifier.sql`）

要求：幂等、可在线执行、可回滚。

```sql
-- 1. 确认 email 唯一索引（014 已建，幂等确认）
create unique index if not exists accounts_email_normalized_uniq
  on accounts (email_normalized) where email_normalized <> '';

-- 2. 为无 email 的账号（历史 admin / test / agent）回填合成邮箱
update accounts
set email_normalized = lower(identifier) || '@test.local',
    updated_at = now()
where coalesce(email_normalized, '') = ''
  and coalesce(identifier, '') <> '';

-- 3. identifier 退出唯一键语义：先放开 NOT NULL，再删唯一约束
alter table accounts alter column identifier drop not null;
alter table accounts drop constraint if exists accounts_identifier_uniq;
```

关键点：

- **顺序**：先回填（identifier 仍唯一，合成邮箱必唯一），再删唯一约束；反过来会出现
  并发的 identifier 重名。
- **幂等**：`create index if not exists`、`where email_normalized=''` 条件回填、
  `drop constraint if exists`、`drop not null` 均可重复执行；重跑回填影响 0 行。
- **在线安全**：`add/drop constraint` 在 PG16 对 `accounts`（万级以下）是短锁；
  `drop not null` 只改 catalog；回填按行更新、可分批，单条 `UPDATE` 在现有体量下
  亚秒级。大表场景可拆成 `ctid` 分批（本仓库当前规模不需要，文档记录）。
- **回滚**：`identifier` 列与数据仍在，旧代码可直接读；回滚只需回退应用镜像 +
  把 `accounts_identifier_uniq` 加回（若期间新建了账号且 identifier 为 NULL，
  需要先用合成值回填 identifier，见 §5 回滚步骤）。
- **后续清理**（不本分支）：确认一个发布周期无回滚后，新增 migration
  `031_drop_account_identifier.sql`：`alter table accounts drop column if exists identifier`，
  并重新生成 goctl model。

### 2.1 测试账号/无邮箱账号

- `test` 账户：迁移回填 `<identifier>@test.local`；admin API 之后用同一 email 建号
  会命中幂等（返回 `already_existed=true`），密码重置语义不变。
- 历史 `admin`（bootstrap 的 `amin`）：回填 `admin@test.local`；本地 `dev-up.sh` 的
  `ADMIN_BOOTSTRAP_EMAIL` 默认值同为 `admin@test.local`，bootstrap 幂等复用原账号。
  生产需显式设置 `ADMIN_BOOTSTRAP_EMAIL`（旧的 `ADMIN_BOOTSTRAP_IDENTIFIER` 仍可作为
  一次性兼容来源派生 `<id>@test.local`）。
- `agent` 账户：回填 `agent-<account_id>@test.local` 也会走同一 SQL（identifier 可能是
  `agent_xxx`）；agent 不可密码登录，email 仅作为唯一键占位。
- 真实用户：注册已强制邮箱，`email_normalized` 非空，迁移不动。

## 3. 契约变更方案

- 版本：`agents_im_protocol` v0.5.0 → **v0.6.0**（minor：新增字段/RPC + deprecated 标注）。
- 旧字段不删除、不换号，只标 `[deprecated = true]` 并补注释；
- 新增：`auth.LoginRequest.email`、`user.CreateTestAccountRequest.email`、
  `admin.AdminUser.email`、`user.GetUserByEmail`/`ExistsByEmail`；
- `GetUserByIdentifier`/`ExistsByIdentifier` 保留为 deprecated 桩，返回
  `codes.Unimplemented("identifier lookup removed; use email")`，确保旧调用方拿到明确失败；
- 消费方 `go.mod` 升到 `v0.6.0`；tag 由 `wujunhui99` 身份推送。

## 4. 兼容与迁移策略（结论）

| 场景 | 策略 |
|------|------|
| 已登录用户的旧 JWT | `Parse` 只强制 `sub` + `exp`；`identifier` claim 存在则忽略，缺失也放行；新 token 写入 `email` claim。旧 token 在过期前继续可用（会话校验只用 user_id/device/jti） |
| 旧客户端登录/注册传 identifier | 400 + `identifier is no longer supported; use email` |
| 旧客户端读响应 identifier | 保留 deprecated alias（值 = email）一个周期 |
| 旧 gRPC 客户端调 ByIdentifier | `Unimplemented` 明确失败 |
| 数据回滚 | identifier 列保留（可空、非唯一）；回滚镜像仍可读；需要恢复唯一约束时先回填 NULL |

## 5. 分阶段步骤与回滚

阶段：

1. **契约**：改 proto、`make gen`、commit、tag `v0.6.0`、push。
2. **DB**：合并 `030` 迁移（先回填、再放开 identifier）。
3. **后端**：identity/auth/gateway/admin 改 email；旧字段只读兼容层。
4. **前端**：登录/注册/资料/联系人/管理后台改 email。
5. **测试/文档**：单测、本地 PG 集成、e2e、prod-smoke 文档。
6. **发布**：先发 DB migration（向后兼容），再滚动应用；观察登录失败率与
   `invalid email or password` 指标。
7. **清理**（下一版本）：删除 identifier 列与 deprecated proto 字段（v2）。

回滚：

1. 回退应用镜像到上一版本（仍读 identifier 列）。
2. 若新版本期间创建了账号（identifier 为 NULL），先执行：
   `update accounts set identifier = account_id where identifier is null;`
   再 `alter table accounts alter column identifier set not null;`
3. 恢复唯一约束：`alter table accounts add constraint accounts_identifier_uniq unique (identifier);`
4. 契约回退：`go.mod` 指回 v0.5.0，重新部署。

## 6. 风险

| 风险 | 影响 | 缓解 |
|------|------|------|
| 旧客户端仍传 identifier | 登录 400 | 明确文案 + 发布说明；保留响应 alias 便于过渡 |
| 旧 JWT 无 email | 无法展示 email | 登录响应/`/me` 重新拉取；token 只用于鉴权 |
| 合成邮箱碰撞 | 唯一索引冲突 | 回填基于唯一 identifier；`@test.local` 保留域，注册不允许该域（见实现校验） |
| 测试账号口令重置语义 | admin 同名建号 | 幂等键改 email，文档与 UI 明示 |
| 唯一约束删除后 identifier 重复 | 旧代码回滚后冲突 | 回滚前先回填/去重（§5） |
| 邮箱大小写 | 登录失败 | 服务端统一 `strings.ToLower(TrimSpace(ParseAddress))`；唯一索引落归一化值 |

## 7. 验证

- `go test ./...`
- `npm --prefix web run test:run`
- `npm --prefix web run build`
- `kubectl kustomize deploy/k8s`
- `bash scripts/verify-static.sh`
- 本地 PG 跑全量迁移（001→030）两次（幂等）+ email 唯一/凭据查询集成测试。

实测结果（本地）：

- `go test ./...` 全绿；
- `npm --prefix web run test:run`：22 个文件 / 180 个用例通过；`npm --prefix web run build` 通过；
- `kubectl kustomize deploy/k8s` 通过；
- `bash scripts/verify-static.sh` 通过；`goctl api validate` 全部 `.api` 通过；
- 全新库按序应用 `db/migrations/001..030` 成功；`030` 重跑两次幂等；
- 集成测试（`-tags integration`）覆盖：迁移幂等 + identifier 可空/唯一约束移除 + email 唯一冲突 +
  回填 `<identifier>@test.local` + `FindAuthByEmail` 精确命中/大小写不误命中 +
  真实 PG 凭据的 Login（大小写归一化命中、错误密码/未知邮箱同一文案）。
