# ADR：msg-rpc memory 模式端到端无 PostgreSQL

状态：**已实现（压测/单测专用）**。适用 issue：#704。
范围：`service/msg/rpc` 的 SendMessage / PullMessages / GetConversationsSeqState 热路径。
默认行为不变：生产仍是 `postgres` 存储 + Postgres public-id 目录 + social RPC。

## 1. 背景

`Storage.Backend=memory` 已经把 messages 域的 Message / Conversation / State 三个
repository 换成了进程内实现，但热路径仍有两处跨域依赖：

| 依赖 | 之前的行为 | 问题 |
| --- | --- | --- |
| public-id 目录 | `publicidpg.Directory` 批量查 `accounts` / `groups` / `messages` 的 `public_id` 列；`PublicMapCache` 只挡重复查询，首查/负缓存过期仍查 PG | memory 压测仍被 PG 延迟与连接池污染 |
| 社交 ACL | 单聊 `friends-rpc GetFriendship`、群聊 `groups-rpc ListMembers` | 每次发送走 social-rpc，最终读 PG；压测必须额外起 social-rpc |

结果是：`Storage.Backend=memory` 只隔离了消息表，没有隔离 PostgreSQL。本设计把这两处
也做成进程内实现，使 memory 模式的 Send/Pull/State 完全不访问 PG，也不调用 social-rpc。

## 2. 配置

```yaml
Storage:
  Backend: memory                 # 显式选择，否则默认 postgres

PublicMap:
  Backend: memory                 # postgres（默认）| memory
  SeedFile: /config/publicmap-seed.json
```

- `PublicMap.Backend` 空值跟随 `Storage.Backend`：memory 存储自动用 memory 目录，
  其余仍是 postgres。
- `PublicMap.Backend=memory` 要求 `Storage.Backend=memory`，否则启动失败：合成
  public id 与真实库不一致会把错误 id 发给客户端。
- env 覆盖：`MESSAGES_PUBLICMAP_BACKEND`、`MESSAGES_MEMORY_SEED_FILE`
  （兼容 `MESSAGES_PUBLICMAP_SEED_FILE`）。
- memory ACL 在 `Storage.Backend=memory` 时自动启用；它复用同一份 seed 的
  `friendships` / `group_members`。不配置 `GroupsRPC` / `FriendsRPC` 也能启动。

## 3. 实现

### 3.1 内存 public-id 目录

`internal/publicmap/memstore` 实现 `publicmap.Directory` 以及 msg-rpc 需要的
`Account` / `Group` / `Message` / `Media` 单实体查询：

- seed 里的映射原样使用，并建立双向索引；
- 没有 seed 的内部 id 用 `publicid.Derive(kind, internal)` 生成
  `<prefix>_<sha256 前 16 字节的 base62>`，首次查询后缓存；
- 生成时同时登记反向映射，所以本进程返回过的 public id 可以被再次作为入参；
- 未 seed 且未生成过的 public id 不可反查（哈希不可逆）——memory 模式不持久化，
  需要客户端回传的账号请写进 seed；
- memory 消息存储铸造 `msg_` id 时通过 `RegisterMessagePublicID` 回填目录，
  `trigger_server_msg_id` 因此可以按 public id 反查。

`publicmap.NewCached` 只在 Postgres 目录下使用；memory 目录本身是 map 查询，
再加 L1 缓存只增加开销。

### 3.2 内存 ConversationAccessChecker

`internal/infrastructure/rpc.MemorySocial` 同时实现：

- `friendsrpc.FriendshipChecker`：`friendships` 里的固定用户对才允许单聊；
- `groupsrpc.GroupMemberLister`：`group_members` 里的成员才可列成员；非成员
  `Forbidden`、未知群 `NotFound`（与 groups-rpc 一致）。

`infrarpc.Access` 原有的单聊参与者判断保持不变；群聊 ACL 直接用它 + `MemorySocial`，
因此应用层拿到的仍是 `port.ConversationAccessChecker`，没有新增分支。空 seed 是
**拒绝所有**（fail-closed），不会静默放开鉴权。

### 3.3 seed 文件

```json
{
  "version": 1,
  "accounts":      {"1001": "hum_0000000000000000000001"},
  "agents":        {"2001": "agt_0000000000000000000004"},
  "groups":        {"5001": "grp_0000000000000000000005"},
  "messages":      {"9001": "msg_0000000000000000000006"},
  "media":         {"8001": "med_0000000000000000000007"},
  "friendships":   [["1001", "1002"]],
  "group_members": {"5001": ["1001", "1002"]}
}
```

- 只允许上述字段（unknown field 启动失败）、public id 必须是合法格式、同 kind
  内不得重复；关系会去重。
- 示例见 [`etc/msg-memory-seed.example.json`](../../etc/msg-memory-seed.example.json)，
  全是假 id，不含 secret / DSN / token；配套的最小启动配置见
  [`etc/msg-rpc.memory.example.yaml`](../../etc/msg-rpc.memory.example.yaml)。
- 种子只读：启动加载一次，进程不写回。

## 4. 仍然读 PostgreSQL 的入口

memory 模式只覆盖 Send/Pull/State 热路径。以下入口仍是 PG（admin/兼容面，不在热路径）：

| 入口 | 读什么 | 说明 |
| --- | --- | --- |
| `AdminGetMessageStats` | `messages.CountMessages` / `conversation_threads.CountConversations` | 运维统计；memory 模式下读到的是 **PG 旧数据**，不是内存消息 |
| `AdminListRecentConversations` | `conversation_threads.ListRecentConversations` + `messages.FindOne` | admin 只读投影 |
| `AdminGetConversationMessages` | `conversation_threads.GetMaxSeq` + `messages.GetMessagesInRange` | admin 只读投影 |
| `GetMessageRef` | `messages.FindOne` + 目录 Account/Group/Media | media 下载授权链路，不属于 Send/Pull/State |
| `AdminReplayAgentMessage` | stub（未实现） | 不读 PG |

另外：

- 图片/文件发送的附件归属校验走 media-rpc（resource 域），不是 msg-rpc 的 PG；
  纯文本发送不触发。
- 上行/下行投递走 gateway（msg-gateway），不读 PG。
- `/metrics`、`/healthz`、`/readyz` 不读 PG；memory 后端 `/readyz` 恒 ready。

## 5. 安全

- memory 必须显式 `Storage.Backend=memory`；默认值仍是 `postgres`。
- memory/discard 启动打印 `WARNING`；postgres 不打印。
- `PublicMap.Backend=memory` 不允许搭配 postgres 存储。
- 空 seed 的 memory ACL 拒绝单聊/群聊，启动日志再打一条 `WARNING`。
- seed 只含映射与关系，不含任何凭据。

## 6. 验证

```bash
go test ./service/msg/...
go build ./...
```

关键测试：

- `svc.TestMemoryModeNoPostgres`：用**不可达的 `DataSource`（127.0.0.1:1）**
  启动完整 `NewServiceContext`（memory 存储 + memory 目录 + memory ACL），
  连续执行单聊发送、拉历史、seq 状态、群聊发送/拉取、非好友/非成员拒绝。
  任何意外 pgx 查询都会让测试失败。
- `memstore`：seed 双向映射、生成 id 的确定性与合法性、批量映射、未知 public
  id 的 NotFound、消息 registrar。
- `memoryseed`：未知字段、非法 public id、重复映射、friendship/成员校验与去重。
- `rpc.MemorySocial` + `Access`：好友允许/拒绝、群成员允许、非成员 403、未知群 404。
- `memory` store：铸造 `msg_` 时回填 registrar。

压测与 profile 结果见 [`docs/qa/msg-memory-bench.md`](../qa/msg-memory-bench.md)。
