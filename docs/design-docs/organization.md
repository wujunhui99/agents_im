# 组织（Organization）设计

> Issue: #704 · 状态：P1 已实现 · 迁移：`033_organizations.sql` · 契约：`org.v1`

本期引入「组织」——类似飞书/钉钉的团队——作为可选的协作容器。组织本身不是身份、
不是租户边界，也不改变账号已有的能力：一个账号可以不属于任何组织（个人模式），
也可以同时加入多个组织。

核心约束：

1. **人类与 Agent 都是一等成员**：成员关系只引用 `accounts.account_id`，没有
   「Agent 必须由 owner 持有」的概念，权限完全一致。
2. **组织是可选的**：不创建虚拟组织记录表示个人空间；个人模式（单聊、独立群）不
   经过组织表，也不受组织功能影响。
3. **多对多**：一个账号可加入多个组织；一个组织有多个成员。
4. **群归属于组织**：`groups.org_id` 可空；null = 个人/独立群，非 null = 组织群。

## 1. 数据模型

迁移 `db/migrations/033_organizations.sql`（幂等、可回滚；详见文件头注释）。

### 1.1 organizations

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `org_id` | `bigint` PK | 内部雪花 ID，只做 FK/索引 |
| `public_id` | `varchar(32)` unique not null | 对外 ID，`org_<22 base62>`，默认 `agents_im_public_id('org')` |
| `name` | `text` not null | 组织名（应用层 ≤64 runes，非空白） |
| `description` | `text` not null default '' | 描述（≤256 runes） |
| `avatar_media_id` | `bigint` not null default 0 | 复用 `media_objects.media_id`；0 = 无头像 |
| `max_members` | `integer` not null default 200 | 成员上限，**owner 计入** |
| `invite_code` | `varchar(32)` unique not null | 16 位 base62 邀请码 |
| `status` | `smallint` not null default 1 | 1=active，2=dissolved |
| `created_by` | `text` not null FK → `accounts` | 创建者（人类或 Agent） |
| `created_at` / `updated_at` | `timestamptz` | 时间戳 |

索引：`organizations_public_id_uidx`、`organizations_invite_code_uidx`、
`organizations_created_by_idx`。

### 1.2 organization_members

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `org_id` | `bigint` FK → organizations，on delete cascade | |
| `account_id` | `text` FK → accounts，on delete cascade | 人类/Agent 一致 |
| `role` | `smallint` not null default 3 | 1=owner，2=admin，3=member |
| `status` | `smallint` not null default 1 | 1=active，2=left，3=banned（预留） |
| `joined_at` | `timestamptz` | 加入时间；复活成员会重置 |
| `updated_at` | `timestamptz` | |

`primary key (org_id, account_id)` 同时满足「同一组织内成员唯一」。
索引：

- `organization_members_account_status_idx (account_id, status, org_id)` —— 「我的组织」；
- `organization_members_org_status_idx (org_id, status, account_id)` —— 成员列表/计数。

### 1.3 groups.org_id

```sql
alter table groups add column if not exists org_id bigint;  -- nullable
alter table groups add constraint groups_org_id_fkey
  foreign key (org_id) references organizations(org_id) on delete set null;
create index groups_org_id_idx on groups (org_id) where org_id is not null;
```

- 存量群不回填：`org_id is null` 即个人/独立群，迁移对现有个人群完全透明；
- 组织删除时群不删除，降级为个人群（`on delete set null`）。

## 2. 角色与权限

| 操作 | owner | admin | member |
| --- | --- | --- | --- |
| 查看组织详情/成员列表/邀请码 | ✅ | ✅ | ✅ |
| 修改资料 / max_members | ✅ | ✅ | ❌ |
| 邀请/添加成员 | ✅ | ✅ | ❌ |
| 移除成员 | ✅（admin/member） | ✅（仅 member） | ❌ |
| 退出组织 | 见下 | ✅ | ✅ |
| 解散组织 | 见下 | ❌ | ❌ |

规则细节：

- 创建者自动成为 owner，且 owner 计入 `max_members`；
- 邀请只能指定 `admin` / `member`，`owner` 角色不可直接分配；
- **owner 退出**：仅当它是唯一 active 成员时允许，退出即把组织置为 `dissolved`
  （P1 的解散路径）。有其它 active 成员时必须先转让（转让留 P2），返回 `FORBIDDEN`；
- 被移除/退出后成员行保留为 `status=left`，重新加入会复活并重置 `joined_at`；
- `banned` 是预留状态：当前没有封禁 API，但加入/被添加时会拒绝 banned 账号；
- 权限判断只看 `organization_members.role`，不读取账号类型，Agent 与人类完全一致；
  `account_kind`（human/agent）只是展示字段。

## 3. 成员上限与并发策略

默认上限 200（需求约定），创建时可选 `max_members`；服务端有可配置硬顶
`MaxMembersHardCap`（默认 1000，见 `etc/social-rpc.yaml` 的 `Organization` 段）。
owner 计入上限，规则简单且与 UI 上「x/y 人」一致。

并发安全写入路径（加入 / 邀请接受）在**同一事务**内：

```sql
select ... from organizations where org_id = $1 and status = 1 for update;  -- 串行化同组织
select count(*) from organization_members where org_id = $1 and status = 1; -- owner 计入
-- count >= max_members -> ORG_MEMBER_LIMIT_REACHED
insert ... on conflict (org_id, account_id) do update ...;                   -- active
```

- 先锁组织行，再把「计数 + 写入」放在锁内，同一组织的并发加入被串行化，不会超卖；
- 已达上限返回 `ORG_MEMBER_LIMIT_REACHED`（HTTP 409），不是通用 `ALREADY_EXISTS`；
- 移除/退出只减不增，不需要锁组织行；
- 修改 `max_members` 也在锁定组织行后重新计数，禁止把上限调到当前成员数以下；
- 验证：
  - 单测 `TestConcurrentJoinNeverExceedsMaxMembers`：24 个 goroutine 抢 max=3；
  - DB 集成测试 `TestOrganizationMemberLimitUnderConcurrentJoins`：40 个 goroutine
    抢 max=5，最终 active 恰好 5（需要 `DATABASE_URL`）。

## 4. ID 与对外契约

- 对外只暴露 `org_<22 base62>`：`pkg/publicid` 注册表新增 `KindOrg = "org"`，
  数据库默认函数 `agents_im_public_id('org')` 与 Go 生成器同一字母表；
- 入站兼容 180 天：`org_...`、旧内部数字 id 都可作为 `org_id`；账号入参兼容
  `hum_` / `agt_` 公共 id 与旧数字 id；
- 出站响应同时带内部字段与 `Public*` 字段，BFF 统一优先返回 `public_*`；
- 契约在独立仓库 `agents_im_protocol` 的 `proto/org/v1/org.proto`（tag `v0.9.0`）。

## 5. API

REST 由 api-gateway 暴露，全部需要登录（JWT），人类与 Agent 使用同一套接口。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/organizations` | 创建；body: `name`、`description?`、`max_members?`、`avatar_media_id?` |
| GET | `/api/organizations` | 我的组织列表；可选 `?org_id=` / `X-Org-ID` 过滤 |
| GET | `/api/organizations/:org_id` | 详情（成员数、我的角色、邀请码） |
| PATCH | `/api/organizations/:org_id` | 改资料 / max_members（owner/admin） |
| POST | `/api/organizations/:org_id/members` | 邀请/添加；body: `account_id`、`role?` |
| DELETE | `/api/organizations/:org_id/members/:account_id` | 移除成员；`:account_id=me` 表示自己退出 |
| POST | `/api/organizations/join` | 用 `invite_code` 加入 |
| GET | `/api/organizations/:org_id/members` | 成员列表，`?limit=&offset=`（limit 1..100，默认 20） |
| POST | `/api/organizations/:org_id/leave` | 退出组织 |

浏览器 SPA 的 `/organizations`（含 `/organizations/:org_id` 深链）由 ingress 交给 web；
以上 API 全部在 `/api/organizations` 下，避免刷新深链落到 API 返回 401 JSON。

响应使用现有 `{code,message,data}` 包封与 snake_case 字段。主要错误：

- `ORG_MEMBER_LIMIT_REACHED`（409）：成员已满；
- `FORBIDDEN`：非成员看详情、非 owner/admin 管理、owner 带人退出等；
- `NOT_FOUND`：组织/成员/邀请码不存在；
- `INVALID_ARGUMENT`：名称/上限/角色非法，`max_members` 超过硬顶或低于当前成员数。

RPC 契约（`org.v1.Organizations`）：`CreateOrganization`、`ListOrganizations`、
`GetOrganization`、`UpdateOrganization`、`AddMember`、`RemoveMember`、
`JoinOrganization`、`ListMembers`、`LeaveOrganization`。实现位于
`service/social/rpc/internal/organizations`，与 friends/groups 同进程（social-rpc）。

## 6. 个人模式 vs 组织模式

这是本期最重要的交互约束。

| | 个人模式（默认） | 组织模式 |
| --- | --- | --- |
| 是否需要组织 | 否 | 需要至少加入一个组织 |
| 数据表示 | 不创建任何组织行；群 `org_id = null` | 群 `org_id = <org>` |
| 单聊 | 完整可用 | 完整可用（组织不影响单聊） |
| 群列表 | 全部个人/独立群 + 已加入的组织群 | 仅当前组织的群（`?org_id=`） |
| 身份 | 账号本身 | 账号本身，不因组织改变 |

### 切换组织

- 客户端维护「当前组织上下文」，切换时把 `org_id` 作为查询参数传给列表接口；
  同时可带 `X-Org-ID` header（两者等价，query 优先）；
- **不写进 JWT**：token 只代表账号身份，组织上下文是纯查询范围，退出登录/换设备
  不会把组织写死；客户端本地持久化当前组织（Web 使用 `localStorage`）；
- 可以随时切回个人模式（清空上下文），个人空间**不建虚拟组织记录**；
- 一个账号可加入多个组织；切换组织只改变列表/查询范围，不改变角色或身份。

## 7. 与群组的关系（本期最小）

- `groups.org_id` 可空；创建群时可选 `org_id`，非空要求创建者是该组织 active 成员；
- 组织群默认只有组织成员可加入：
  - 创建组织群时，所有初始成员必须是组织 active 成员；
  - `JoinGroup` / `AddMember` 会校验目标账号是组织成员，否则 `FORBIDDEN`；
- 群详情/列表带 `org_id`；BFF 对外返回 `public_org_id`；
- 组织群不改变现有群的角色语义（群 owner/admin/member 仍独立于组织角色）；
- 群列表支持 `org_id` 过滤；个人群（`org_id is null`）不受组织过滤影响。

不在本期：组织级通讯录、部门树、跨组织群、访客、组织内群组目录（P2）。

## 8. 测试

| 层 | 覆盖 |
| --- | --- |
| 迁移静态契约 | `db/schema_contract_test.go`：表/索引/约束/默认 200/groups.org_id |
| 迁移集成 | `db/migrations_integration_test.go`：重复执行、默认值、成员唯一、邀请码唯一、群 FK set null |
| 逻辑单测 | `organizations_logic_test.go`：创建自动 owner、默认 200、硬顶、邀请/加入、并发上限、人类+Agent 混合、退出/移除/owner 规则、public/numeric 入站 |
| 并发（真实 DB） | `organizations_integration_test.go`：40 goroutine 抢 max=5，最终恰好 5 |
| 组织群权限 | `groups_logic_test.go`：非组织成员创建/加入组织群被拒绝 |
| Web | `organizations.test.ts`、`OrganizationsPage.test.tsx`：接口/组织页/切换/创建/加入 |

## 9. 回滚

1. 应用回退到不读写组织字段的版本（组织路由、`org.v1` 客户端可保留但不再调用）；
2. 执行迁移回滚：

```sql
alter table groups drop constraint if exists groups_org_id_fkey;
drop index if exists groups_org_id_idx;
alter table groups drop column if exists org_id;
drop table if exists organization_members;
drop table if exists organizations;
```

3. `031` 的 `agents_im_public_id()` 函数保留（其它表仍在使用）；
4. 回滚会丢失组织与成员关系，但不会影响账号、个人群和消息。

## 10. P2 规划

- owner 转让（`TransferOwnership`）与显式解散 API；
- 组织通讯录/部门树、组织内群组目录；
- 跨组织群、访客/外部成员、组织级邀请链接有效期与撤销；
- 组织资料头像（media 上传链路）、组织审计日志；
- 组织维度消息/会话过滤（本期只过滤群列表）；
- `organization_members` 的封禁管理 API（`banned` 状态已预留）。
