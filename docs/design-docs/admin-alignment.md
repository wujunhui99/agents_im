# Admin Console 对齐：email-only 身份 + public id + 下线 agent 时代功能

> 状态：Implemented（issue #704，admin 对齐）
> 范围：`console-web/src/pages/AdminConsole.tsx`、`console-web/src/api/admin.ts`（issue #749 从 `web/` 迁出）、`service/admin`、
> `service/api-gateway` 的 admin BFF、admin 路由表与 ingress。
> 非目标：不改 msg / identity 的核心写路径；不引入新依赖；不做部署。

## 1. 背景

issue #704 把账号标识统一成 email（`accounts.email_normalized` 唯一）、对外标识统一成
public id（`hum_` / `grp_` / `msg_` / `med_`），并下线了 agent 时代的 Task Reports 等能力。
admin 前端/后端仍保留旧模型：`Task Reports` tab、`/api/admin/task-reports`、
`identifier` 测试账号入参、内部的 `user_id` / `conversation_id` 展示，以及指向已删除
Grafana/Loki/Tempo/Langfuse 路由的 Observability 菜单。

目标：**admin 只保留当前真实在用的功能，并和新契约一致。**

## 2. 功能清单

| 功能 | 处理 | 理由 / 数据来源 |
| --- | --- | --- |
| Dashboard（human 用户/会话/消息总量 + 每日新增 human 用户 + 最近会话） | **保留** | `admin.v1.Admin/GetDashboard` → auth `GetAccountStats`（human = `account_type <> 2`，Agent 归属于 human 不单独计数）+ messages `AdminGetMessageStats` / `AdminListRecentConversations`，全部有数据源 |
| Conversation Inspector（按 conversation id 看消息） | **保留并修复** | `admin.v1.Admin/GetConversationMessages` → messages `AdminGetConversationMessages`；原先 ingress 缺 `/admin/conversations`，生产实际 404，本次补齐 |
| Users（搜索/类型筛选/详情/好友/会话 + 创建测试账号） | **保留并对齐** | auth `SearchAccounts` / `GetUserByID` / social `ListFriends` / messages `GetConversationsSeqState`；搜索已支持 email 与 `hum_`，并按 account type 在 SQL 层筛选 |
| Feedback（列表 / 详情 / 状态与备注 / 图片） | **保留** | admin 自有 `feedback` 表（`feedbackstore`，goctl model）；用户侧 `POST /api/feedback` 仍在用，不能删 |
| Task Reports（UI + `/api/admin/task-reports` + admin `ListTaskReports` / `UpsertTaskReport` + `task_reports` model） | **删除** | agent 时代（Hermes/Codex）任务报告采集已停止，无写入方；ui 无数据来源，属"看起来能用但后端没数据"的入口 |
| Observability（Logs/Traces/Metrics/Langfuse 快捷入口） | **删除** | `deploy/k8s/observability-logs.yaml` 明确说明 Grafana/metrics/tracing/langfuse 已从 kustomization 移除；`/observability/*` ingress 不存在，四个链接全是死链接 |
| 旧 `identifier` 测试账号入参 | **删除** | #704 起 email 是唯一账号标识；BFF 的 `AdminTestAccountCreateReq.Identifier` 与 `legacyTestAccountEmail` 一并删除，脚本/冒烟无调用方 |
| 用户修改/删除好友/代发消息等写入口 | **不新增** | 管理台定位为只读排查 + 测试账号/反馈处理 |

## 3. API 变更

### 3.1 删除的 HTTP 端点

| Method | Path | 说明 |
| --- | --- | --- |
| `GET` | `/api/admin/task-reports` | 连同 gateway handler/logic/types、admin logic/model、`routes.yaml` 条目、ingress 条目一起删除 |
| `POST` | `/api/admin/task-reports` | 同上（报告 ingest 已无调用方） |

admin 的 proto 由独立契约仓（`agents_im_protocol`）定义，`ListTaskReports` /
`UpsertTaskReport` 仍存在于 proto；本仓不再注册对应 server 方法，落到
`admin.UnimplementedAdminServer` 返回 `Unimplemented`，HTTP 层已无入口。

### 3.2 保留端点的契约对齐

- `GET /admin/users?query=&accountType=`：query 支持 email（`alice@test.local`）、display name、
  内部 id 与 public id（`hum_...`）；`accountType` 可选 `user`/`agent`/`admin`/`test`（空表示全部类型），
  非法值返回 `INVALID_ARGUMENT`，由 user-rpc `SearchAccountProfiles` 统一实现并在 SQL 中先按
  `accounts.account_type` 过滤再取 limit。
- `GET /admin/users/:account_id`、`.../friends`、`.../conversations`：`account_id`
  兼容 `hum_...` 与旧数字 id（user-rpc / friends-rpc / messages 各自 normalize，admin 不重复实现）。
- `GET /admin/conversations/:conversation_id/messages`：会话 id 使用
  `group:grp_...` / `single:hum_...:hum_...`；旧内部 id 入站由 messages
  `normalizeConversationRef` 兼容。
- `POST /admin/test-accounts`：请求只认 `email`（裸名称补 `<name>@test.local`）+
  `displayName`（不再接受 password）；响应 `user.userId` 是 public id（`hum_...`），
  不再返回密码。普通用户/测试账户的密码登录已移除（#729），测试账户需用可收信真实邮箱走邮箱验证码登录；仅独立管理控制台的管理员可密码登录。
- 所有响应里的 `user_id` / `sender_id` / `receiver_id` / `group_id` /
  `server_msg_id` / `avatar_media_id` 都取 public 层；旧数据缺 public id 时回落到内部 id
  （过渡期兼容，见 `publicOrInternal`）。

### 3.3 部署 / 路由变更

- `deploy/k8s/routes.yaml` 与 `deploy/k8s/etc/routes.yaml`：删除
  `admin-task-report-list` / `admin-task-report-ingest`。
- `deploy/k8s/ingress.yaml` 与 `deploy/k8s/ingress-agtim.yaml` 的四个 host：
  - 删除 `/api/admin/task-reports`；
  - 新增 `/admin/conversations`（修复 Conversation Inspector 在生产的 404）。
- `web/vite.config.ts` / `web/vite.config.test.ts`：删除 `/api/admin/task-reports` 代理。

## 4. 前端对齐

- 侧栏只保留 `Dashboard / Conversation / Users / Feedback`，并展示当前管理员 email。
- 用户搜索 label 改为 `Email or user ID`；结果、详情、好友表增加 public `User ID`
  （`hum_...`）列。
- 用户搜索新增 `Type` 下拉（All types / user / agent / admin / test），切换类型立即用当前 query 重新查询；
  `GET /admin/users` 请求带 `accountType`。
- 测试账号表单按 email 创建：输入 `Test_User1` → 发送 `test_user1@test.local`；
  响应展示 public user id（不展示密码；`@test.local` 账号无法收信，仅作数据种子）。
- 会话列表/消息详情展示 `group:grp_...` / `single:hum_...:hum_...`；消息行展示
  `msg_...` server id、public sender/receiver/group。
- 群/好友：admin 没有独立群管理页（无对应只读 RPC 之外的数据源），群维度只通过
  会话 id（`group:grp_...`）与消息 `groupId` 展示；好友列表使用 public id。
- 错误态：所有 admin 请求的失败文案带上后端 `{code,message}` 的 message
  （`Could not ...: <server message>`），不再只显示笼统英文。
- 空态/loading：dashboard、会话列表、消息、用户搜索、好友、会话、feedback 各自有
  loading / empty / error 三态，空数据不再当成错误。
- Feedback 保存成功使用独立的 `role="status"` 提示，不再复用 error 字段。

## 5. 测试

- `console-web/src/pages/AdminConsole.test.tsx`（issue #749 迁移）
  - 导航不再出现 `Task Reports` / `Observability`；
  - email 搜索与 `hum_` 搜索；
  - user/好友/会话/消息 public id 展示（含 `msg_...`）；
  - 测试账号 email 归一化；
  - 删除的 `/admin/task-reports` 路由不再打开视图；
  - dashboard / 搜索 / 会话错误态展示后端 message。
- `console-web/src/api/admin.test.ts`（issue #749 迁移）：feedback、email/hum_ 搜索、public id 路径、
  `group:grp_...` 编码、test-account email、错误 envelope。
- `service/admin/internal/logic/convert_test.go`：`adminUserPB` / `adminMessagePB`
  的 public id 投影与旧 id 回落、内容脱敏。
- `service/api-gateway/.../create_test_account_logic_test.go`：裸名称 → `@test.local`、
  响应 public id、RPC 错误传播。
- `service/api-gateway/gateway_routes_test.go`：路由表覆盖同步删除 task reports。

## 6. 数据来源

| UI | RPC / 表 |
| --- | --- |
| Dashboard totals | auth `GetAccountStats`（human_total，排除 Agent）；messages `AdminGetMessageStats` |
| Daily new human users | auth `GetAccountStats`（Asia/Shanghai 自然日，最近 30 天连续补零） |
| Recent conversations | messages `AdminListRecentConversations`（public conversation id + public message refs） |
| Conversation messages | messages `AdminGetConversationMessages`（无成员裁剪 + public 投影） |
| User search/detail | user-rpc `SearchAccounts` / `GetUserByID` |
| Friends | friends-rpc `ListFriends` + user-rpc 资料补全 |
| User conversations | messages `GetConversationsSeqState` |
| Feedback | admin `feedback` 表（`feedbackstore`） |
| Test account | user-rpc `CreateTestAccount`（仅建号，不写密码凭据） |

## 7. 未做项 / 风险

- **`task_reports` 表未 drop**：代码路径已全部删除；表保留为历史数据（迁移不可变，
  且删除数据不可回滚）。如需清理，另开迁移并单独评估备份/回滚。
- **proto 仍保留 task report RPC**：契约仓独立发布，本仓只删实现与 HTTP 入口；
  `Unimplemented` 是预期行为。若要彻底删 proto，需要契约仓单独发版。
- **没有群管理页**：admin 没有"列出所有群/成员"的只读 RPC；本次只对齐会话/消息里的
  `grp_`、`hum_` 展示，不新增无数据来源的入口。
- **`/admin` SPA 深链**：只有 `/admin/feedback` 有直达视图；`/admin/users` 等仍回
  dashboard（无独立数据加载需求）。新增深链前需先定义 URL 契约。
- 生产验证需 lead 部署后冒烟：`/admin/conversations` 经 ingress 可达、旧数字 id 入站
  （180 天兼容窗口）仍可用。
