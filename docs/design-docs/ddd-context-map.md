# DDD 上下文地图（Phase 1：messages 样板）

状态：Implemented（Phase 1）／其余上下文 Draft
适用范围：`agents_im` 后端（identity / social / messages / resource / admin / gateway / agent）
关联：issue #704、[target-architecture-v2](./target-architecture-v2.md)、[message-storage](./message-storage.md)、
[message-outbox](./message-outbox.md)、[msg-write-optimization §25](../qa/msg-write-optimization.md)

## 1. 背景与目标

`service/msg/rpc` 在 #704 的写路径优化（两阶段写、同会话组提交、号段、L1/L2 缓存）之后，
业务规则、SQL、事务、缓存、投递与 proto 映射混在 `internal/logic` + `internal/model` 里：

- `logic` 直接持有 `model` 的 `Transact` / `sqlx.Session`，改一条规则要同时理解 gRPC、
  SQL 和缓存；
- 领域不变量（空内容、单聊/群聊形状、seq 上界、幂等指纹）散落在 `logic`、`model`、
  `writebatch` 三处，没有单一权威；
- 没有稳定的“上下文边界”文档，identity/social/resource 的后续改造只能各自即兴发挥。

Phase 1 的目标：**只改 messages 上下文的内部分层，不改行为、不改 proto、不改 DB**，
给其余上下文提供一份可复制、可机检（`scripts/verify/verify-ddd-boundaries.sh`）的样板。

Phase 1 非目标：

- 不引入 outbox / Kafka 事件发布（`domain/event` 只定义类型）；
- 不迁移 identity / social / resource / admin / gateway；
- 不改表结构、迁移、proto、错误码、seq/幂等语义；
- 不为了分层而重写 SQL：`writebatch` / `stateapply` / goctl `model` 原样复用。

## 2. 上下文地图

```
                ┌────────────────────────────────────────────────────────────┐
                │                        gateway                            │
                │  WS 连接 / 鉴权 / 命令路由 / 下行 push（gatewayclient）    │
                └───────────────┬───────────────────────────────▲────────────┘
                                │ msg.v1 RPC                    │ BatchPushEvents
                                ▼                               │
  ┌──────────────┐      ┌──────────────────────┐        ┌───────┴────────┐
  │  identity    │◄─────┤      messages        ├───────►│    resource    │
  │ user/auth    │ ACL  │ send/pull/markread   │  ACL   │ media / mail   │
  └──────────────┘      │ seq/unread/recall    │        └────────────────┘
                        └───────┬───────▲──────┘
                                │       │
                    friends/groups RPC  │ user_conversation_states / messages
                                ▼       │
                        ┌───────────────┴──────┐        ┌──────────────────┐
                        │       social         │        │      admin       │
                        │ friends / groups     │        │ 只读 dashboard   │
                        └──────────────────────┘        └──────────────────┘
                                                        ┌──────────────────┐
                                                        │      agent       │
                                                        │ AI 回复/触发器   │
                                                        └──────────────────┘
```

| 上下文 | 代码 | 拥有的数据 | 对 messages 的关系 |
|---|---|---|---|
| identity | `service/identity/rpc` | accounts、credentials、profile | 被引用（account_id）；messages 不直读表，也不反向调用 |
| social | `service/social/rpc` | friendships、groups、group_members | 上游 ACL：单聊好友校验、群成员/成员集合 |
| messages | `service/msg/rpc` | messages、conversation_threads、user_conversation_states | 本上下文 |
| resource | `service/resource/rpc` | media_objects、mail | 上游 ACL：image/file 附件归属与存在性 |
| admin | `service/admin/rpc` | 只读投影（无自有业务表） | 下游只读：stats / recent conversations / raw messages |
| gateway | `service/gateway` | 连接、presence 路由（Redis） | 下游：接收 `message_received` push |
| agent | `service/agent` + `pkg/agent*` | agent run、prompt/tool | 上游写者：以 AI 身份调用 SendMessage（`message_origin=ai`） |

**依赖方向（Phase 1 已落地）**

```
interfaces(gRPC/logic) ──► application ──► domain
        │                      ▲
        └──────────┐           │ implements ports
                   ▼           │
              infrastructure ──┘
                    ▲
                 svc（composition root）
```

- `domain` 只能 import 标准库 + 本上下文 `domain/*`；禁止 proto/go-zero/pgx/redis/`database/sql`/gRPC
  以及任何外向层（`scripts/verify/verify-ddd-boundaries.sh` 机检）。
- `application` 只能 import `domain` + 自己的 `port`；禁止 adapter/framework/DB 驱动。
- `infrastructure` 实现 `domain/repository` 与 `application/port`，可以 import framework/DB。
- `logic`（gRPC 适配器）只做 proto ↔ application 映射、错误映射、附件 URL 签名；
  不再持有 SQL/事务/batcher。
- `svc.ServiceContext` 是唯一 composition root；`App()` 懒组装 application 层
  （懒组装是为了让单测/集成测试手搓的 `&svc.ServiceContext{...}` 复用同一套 wiring）。

## 3. messages 聚合清单

| 聚合 / 值对象 | 位置 | 不变量 | 持久化 |
|---|---|---|---|
| `Message`（聚合根） | `domain/model/message.go` | 必填 id/client_msg_id/sender；单聊：receiver 必填、双方不同、group 为空；群聊：group 必填、receiver 为空；content 非空；seq 只能赋一次且 > 0；agent 元数据仅 AI 消息且归属发送者 | `messages`（一行一条） |
| `Content`（值对象） | `domain/model/content.go` | text ≤4096 rune；image/file 为合法 JSON 且 ≤8192；at 必须含非空 text + 至少一个 atUserList；存储编码 text→`{"text":...}`，其余原样 | `messages.content` (jsonb) |
| `ConversationID`（值对象） | `domain/model/ids.go` | `single:<a>:<b>` 顺序无关；`group:<id>`；≤256 rune、无 NUL；未知前缀按不透明 id 处理 | `messages.conversation_id`、`conversation_threads.conversation_id` |
| `MessageID` / `Seq` / `SeqRange`（值对象） | `domain/model/{ids,seq}.go` | message_id > 0；seq 已写 ≥1；range 起点 ≥1、终点 ≥起点、与批次大小一致 | `messages.message_id/seq`、`conversation_threads.{max_seq,reserved_seq}` |
| `Conversation`（聚合根） | `domain/model/conversation.go` | chat_type ∈ {single, group}；单聊/群聊形状；id 由成员确定 | `conversation_threads` |
| `ReadProgress`（值对象） | `domain/model/conversation.go` | has_read_seq ≥0、≤max_seq；不得回退到 visible_start_seq 之前；`updated` 只在真正前进时为真 | `user_conversation_states` |
| `ConversationState`（读模型） | `domain/model/conversation.go` | unread = max(max_seq,0) − max(has_read,visible_start)，不为负 | `conversation_threads` ⨝ `user_conversation_states` ⨝ `messages` |
| `MessageSent` / `MessageRead`（领域事件） | `domain/event/events.go` | 仅定义；Phase 1 不发布 | 无（Phase 2 outbox） |

**仓储端口**（`domain/repository/repository.go`）

- `MessageRepository`：`Append`（分配 seq + 幂等解析）、`FindBySenderClient`、`ListRange`、`Count`
- `ConversationRepository`：`Count`、`ListRecent`
- `StateRepository`：`ListConversationIDs`、`RepairDirect`、`RepairAllDirect`、`LockReadState`、
  `AdvanceLastReadSeq`、`QueryState`、`Bounds`

**应用端口**（`application/port/ports.go`）

`Clock`、`IDGenerator`、`EventPublisher`、`UnitOfWork`、`Admission`、`StateProjector`、
`DeliveryPublisher`、`ConversationAccessChecker`。

**用例**

| 用例 | 位置 | 旧实现 | 说明 |
|---|---|---|---|
| SendMessage | `application/command/send_message.go` | `logic/send_message_logic.go` | 准入 → 幂等持久化 → 派生状态 →（仅新消息）下行 |
| MarkRead | `application/command/mark_read.go` | `logic/mark_conversation_as_read_logic.go` + `logic/reads.go` | `RepairDirect` → FOR UPDATE 事务内 `Advance` + 写 + 回读 |
| ListMessages | `application/query/list_messages.go` | `logic/pull_messages_logic.go` + `logic/reads.go` | 访问控制 → 范围规范化 → visible/max seq 裁剪 → 分页 |
| ConversationSeqs | `application/query/conversation_seqs.go` | `logic/get_conversations_seq_state_logic.go` + `logic/reads.go` | 定向修复 / 全量修复 / 无权过滤 |
| RecallMessage | 未实现（Phase 2） | `logic/stubs.go`（Unimplemented） | proto 已固定，尚无既有用例，Phase 1 不造空实现 |

## 4. 依赖规则（可机检）

1. `domain/` 不 import proto、go-zero、pgx、redis、`database/sql`、gRPC、`pkg/apperror`、
   `pkg/rpcerror`、`pkg/observability`、`pkg/gateway`，也不 import 本服务任何外向层。
2. `application/` 不 import infrastructure / svc / logic / goctl model / writebatch / pipeline。
3. `infrastructure/` 不 import logic / svc / interfaces（只实现端口）。
4. `logic/` 不出现 `database/sql`、`stores/sqlx`、`pgx`、`Transact(`、`QueryRowCtx` 等；
   也不再直接持有 `writebatch` / `stateapply`。
5. 领域错误只经 `interfaces/grpc.MapError` 转成 apperror/rpcerror；application/domain 不 import
   transport 错误包。
6. 跨上下文只经端口（`infrastructure/rpc` 适配 friends/groups）+ 属主 RPC；不跨库直读他域表。

检查命令：

```bash
bash scripts/verify/verify-ddd-boundaries.sh
# 已接入 scripts/verify-static.sh（backend 静态门禁）
```

## 5. 跨上下文事件与 ACL 约定

### 5.1 事件

- Phase 1：`domain/event` 只有 `MessageSent` / `MessageRead` 两个**类型定义**；
  `EventPublisher` 端口已注入用例，组合根接的是 `infrastructure/event.NoopPublisher`。
  **没有 outbox 表，没有 Kafka 发布，行为与改造前一致。**
- Phase 2：新增 `message_outbox` 写入（与业务写同事务）+ relay worker（复用
  [outbox-kafka-publisher](./outbox-kafka-publisher.md) 的既定形态），把 `NoopPublisher`
  换成 outbox publisher；用例代码不变。
- 事件命名：`<context>.<aggregate>.<verb>`（如 `messages.message.sent`）；消费方必须幂等
  （以 `message_id` / `(conversation_id, seq)` 去重）。
- 事件内容只放 id + 必要投影，不放整行；跨上下文读取以属主 RPC 为准。

### 5.2 ACL（防腐层）

| 上游上下文 | 端口 | 适配器 | 失败语义 |
|---|---|---|---|
| social（好友） | `friendsrpc.FriendshipChecker`（logic 预检） | `internal/friendsrpc` + `relationcache` L1/L2 | 缓存故障 fail-open 回源 RPC；RPC 故障 → Internal（不得静默放行） |
| social（群成员） | `port.ConversationAccessChecker`（读路径） / `groupsrpc.GroupMemberLister`（写路径预检） | `infrastructure/rpc.Access` + `internal/groupsrpc` + `membercache` | 群鉴权 RPC 故障 → Internal；无权 → Forbidden |
| resource（附件） | `logic.mediaValidator`（`svc.MessageMediaValidator`） | `internal/svc/media_validator.go` → media-rpc | 校验失败 → InvalidArgument/对应错误码 |
| gateway（下行） | `port.DeliveryPublisher` | `infrastructure/queue.DeliveryPublisher` → pipeline → gatewayclient | 尽力而为；失败只记指标，消息已持久化，客户端 pull 补齐 |
| messages → admin | 只读 RPC | admin 直接调 msg-rpc | 无写路径 |

约定：

- ACL 适配器只做“翻译 + 错误分类”（`infrastructure/errormap`），不做业务决策；
- 上游错误必须保留类别与文案（`apperror` ↔ `domain/errors` 一一映射），否则客户端错误码会漂移；
- 群成员/好友缓存是 fail-open（缓存故障不拒绝消息），但 RPC 故障是 fail-loud（返回 5xx）。

## 6. Phase 1–4 计划

| 阶段 | 范围 | 交付 | 状态 |
|---|---|---|---|
| **Phase 1** | messages | 四层目录 + 端口 + 组合根 + 边界脚本 + 单测/集成测试 + 本文档 + QA §25 | ✅ 本分支 |
| **Phase 2** | messages 事件化 | outbox 表 + relay + `EventPublisher` 实装；`RecallMessage` 用例（含 `messages.revoked` 字段与事件）；读路径缓存进 `infrastructure/cache` | 待排期 |
| **Phase 3** | identity / social | 按同一模具复制：`domain/{model,repository,event,service,errors}` + `application/{command,query,port}` + `infrastructure/{persistence,cache,rpc}`；social 的 groups/friends 聚合拆分；跨上下文事件（`friendship.created`、`group.member.joined`） | 待排期 |
| **Phase 4** | resource / admin / gateway / agent | resource：media 生命周期聚合 + 事件；admin：只读投影查询层（不再直读 msg model）；gateway：连接/路由领域化；agent：run 状态机 + 触发幂等 | 待排期 |

每个阶段的验收模板（Phase 1 已执行）：

```bash
go build ./... && go test ./... -count=1 && go vet ./...
go test -race ./service/msg/rpc/internal/... -count=1
kubectl kustomize deploy/k8s >/dev/null
bash scripts/verify-static.sh
```

## 7. 取舍与风险

- **不重写 SQL**：`writebatch`（同会话组提交）与 `stateapply`（派生状态合并）是性能关键路径，
  Phase 1 只把它们藏到 `infrastructure` 后面；领域只描述“一个会话的 seq 连续、幂等键唯一”。
- **logic 保留 proto 规范化 + 写路径 ACL 预检**：这两件事是 gRPC 适配器/防腐层职责
  （proto 字段语义 + 属主域校验），下沉到 application 需要先有 identity 上下文的端口；
  Phase 3 一并迁移。重要的是 `logic` 已不持有 SQL/事务。
- **admin / get_message_ref 仍读 goctl model**：它们是纯只读投影（无 SQL/事务），
  迁到 `application/query` 属于 Phase 4（admin 上下文）。
- **懒组装**：`svc.App()` 懒构建而非 `NewServiceContext` 里构建，避免单测/集成测试
  手搓 `ServiceContext` 时复制 wiring；代价是首个请求多一次 mutex + 构造（微秒级）。
- **风险**：payload_hash 的 JSON 形状是幂等契约，已用测试钉住；改字段顺序/omitempty 会让
  历史消息的幂等重放误判为冲突。
