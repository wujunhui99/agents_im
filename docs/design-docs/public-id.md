# 双层 ID：内部雪花主键 + 对外 public_id

> 状态：Implemented（Phase 1，issue #704）
> 范围：accounts / groups / messages / media_objects 的对外标识；conversation 仍保持
> `group:<id>` / `single:<a>:<b>`（Phase 2 才换 `conv_`）。

## 1. 背景与目标

历史实现把雪花主键直接放在 API 上：

- `accounts.account_id` 是十进制雪花串；
- `groups.group_id`、`messages.message_id`、`media_objects.media_id` 同源；
- 客户端因此能拿到连续/可推断的内部键，且内部键一旦泄漏到外部就再也不能改类型、
  改分片或改生成器。

issue #704 引入**双层 ID**：

| 层 | 形态 | 用途 | 是否出现在 API |
| --- | --- | --- | --- |
| 内部 | 雪花 `bigint`（或沿用现状的十进制 text 存储，如 accounts/groups） | 主键、FK、唯一索引、分片、排序 | **否** |
| 外部 | `<prefix>_<22 base62>`，16 字节 `crypto/rand` | 对外唯一标识、日志、深链、客户端持久化 | **是** |

目标：

1. 对外只暴露不可枚举、无时间/机器信息的 `public_id`；
2. 内部键保留原语义（seq、幂等键、conversation_id、分片）不变；
3. 迁移在线、幂等、可回滚；旧数字 ID 入站兼容 180 天；
4. 新增实体只需要在注册表加一行前缀，不再散落 `"hum_"` 字面量。

非目标（Phase 1）：

- 不把 `accounts.account_id` / `groups.group_id` 的**存储类型**改成 bigint（保留 text
  十进制串，避免一次性重写全部 FK；它们本来就是雪花值）；
- 不切换 `conversation_id` 到 `conv_...`；
- 不改变 `client_msg_id`、`seq`、幂等语义；
- 不给 agent/bot 建表（前缀保留）。

## 2. 前缀注册表

唯一事实源：`pkg/publicid` 的 `registry`（Go）与 `db/migrations/031_public_ids.sql`
的 `agents_im_public_id('<prefix>')` 调用。业务代码禁止裸写前缀。

| 实体 | Kind | 前缀 | Phase 1 | 落库列 |
| --- | --- | --- | --- | --- |
| 人类用户 | `KindHum` | `hum_` | ✅ | `accounts.public_id` |
| 群 | `KindGrp` | `grp_` | ✅ | `groups.public_id` |
| 消息 | `KindMsg` | `msg_` | ✅ | `messages.public_id`（对外 `server_msg_id`） |
| 媒体 | `KindMed` | `med_` | ✅ | `media_objects.public_id` |
| Agent | `KindAgt` | `agt_` | 预留常量，不建表 | — |
| Bot | `KindBot` | `bot_` | 预留常量，不建表 | — |
| 会话 | — | — | ❌ Phase 2（`conv_`） | — |

## 3. 生成算法

`pkg/publicid.New(kind)`：

1. `crypto/rand.Read` 16 字节（128 bit，失败即返回错误，绝不降级到弱随机）；
2. 按 `0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz`
   做 big-endian base62 编码；
3. 左侧补 `0` 到 **22 字符**（`62^22 ≈ 2^130.8`，足以覆盖 128 bit）；
4. 返回 `prefix + "_" + body`，总长 26。

性质：

- 22 位定长、大小写敏感、无时间/机器/序号信息；
- 碰撞概率 ≈ 2^-128，唯一性最终由每表的 `*_public_id_uidx` 唯一索引兜底；
- Go 与 SQL 的字母表/字节序必须完全一致，否则应用新写的 ID 与迁移回填的 ID 会
  不可比较。`pkg/publicid` 的单测用
  `agents_im_base62_uuid('ffffffff-ffff-ffff-ffff-ffffffffffff') = 7n42DGM5Tflk9n8mt7Fhc7`
  等固定向量钉住两边。

`Validate(s)` / `Parse(s)`：长度 26、`<3 字母>_<22 base62>`、前缀必须在注册表。
未知前缀、大小写不符、UUID/数字串一律 `ErrMalformed`。

## 4. 数据库迁移（031）

文件：`db/migrations/031_public_ids.sql`（接在 030 之后）。

对 `accounts`、`groups`、`messages`、`media_objects` 逐表执行同一形状：

1. `alter table ... add column if not exists public_id varchar(32)`（先 nullable；
   不能带 DEFAULT，否则 PG 会把同一个默认值填给所有存量行）；
2. 只回填 `where public_id is null`（重跑不重写已有值）；
3. `create unique index if not exists <table>_public_id_uidx on <table>(public_id)`；
4. `alter column public_id set default agents_im_public_id('<prefix>')`，让未显式写
   public_id 的插入（测试/种子/旧代码）也拿到合法值；
5. `validated CHECK + SET NOT NULL` 的在线收紧（PG12+ 有已校验 CHECK 时
   `SET NOT NULL` 不再全表扫描）。

SQL 生成器：

```sql
-- 16 random bytes (gen_random_uuid) -> 22 base62 chars
agents_im_base62_uuid(uuid) returns text
agents_im_public_id(prefix text) returns text
```

`gen_random_uuid()` 在 PG13+ 是核心函数（CSPRNG），不依赖 pgcrypto。

**幂等**：全部语句都是 `if not exists` / `create or replace` / 条件 UPDATE；
重复执行只会有 NOTICE。集成测试 `db/migrations_integration_test.go` 会连续执行两次。

**回滚**（应用层永远保留旧数字查询路径）：

```sql
drop index if exists accounts_public_id_uidx;
alter table accounts drop column if exists public_id;
-- groups/messages/media_objects 同理
drop function if exists agents_im_public_id(text);
drop function if exists agents_im_base62_uuid(uuid);
```

## 5. 领域 / 仓储改造

### 5.1 写入

- 每个属主服务在自己的写入点生成 public_id：
  - identity `CreateUser` / `CreateTestAccount` → `hum_`；
  - social `CreateGroup` → `grp_`；
  - msg `SendMessage`（含 async producer / 消费端重建）→ `msg_`；
  - media `CreateUploadIntent`（pending 与秒传两条路径）→ `med_`。
- 内部雪花 id、seq、幂等键 `(sender_account_id, client_msg_id)` 完全不变。
- `messages.public_id` 与 `messages.message_id` 同事务写入；async 写路径把
  `public_id` 放进 Redis Stream wire 与去重映射（`id|hash|public_id`），重放 ACK
  复用原 public_id。

### 5.2 读取

- 本域查询先按 `public_id` 查，拿到内部 ID 后再走原 SQL（唯一索引命中）；
- 跨域引用（消息的 sender/receiver/group/trigger、群的 member/creator、
  media 的 uploader、admin 聚合）通过 `pkg/publicid/pg` 的只读 Directory 批量映射。
  这是过渡期读模型：所有服务共用一个 Postgres，Directory 只读
  `accounts/groups/messages/media_objects` 的 `public_id` 列，不写、不成环。
  后续每个域若提供 public-id lookup RPC，可无痛替换该包。

### 5.3 对外协议

`agents_im_protocol` v0.7.0 新增 `public_*` 字段，**内部字段保持不变**：

- `user.UserEntity.public_user_id` / `public_avatar_media_id`
- `auth.AuthResponse.public_user_id` / `public_avatar_media_id`；
  `ValidateTokenResponse.public_user_id`
- `groups.Group.public_group_id`；`GroupMember.public_group_id` / `public_user_id`
- `msg.Message.public_server_msg_id` / `public_sender_id` /
  `public_receiver_id` / `public_group_id` / `public_agent_account_id` /
  `public_trigger_server_msg_id`
- `media.MediaObject.public_media_id` / `public_owner_user_id`；
  `CreateUploadIntentResponse.public_media_id`；`GetDownloadURLResponse.public_media_id`
- `friends.Friendship.public_user_id` / `public_friend_id`；
  `FriendProfile.public_user_id` / `public_avatar_media_id`
- `admin.AdminUser.public_user_id` / `public_avatar_media_id`；
  `AdminMessage.public_*`；`AdminFriend.public_user_id` / `public_friend_id`

HTTP/WS BFF 只用 `public_*`（空则回退内部 id，兼容迁移前数据）。RPC 之间仍可用
内部 id，因此服务端逻辑、seq、conversation 组合规则不变。

### 5.4 JWT

- `sub` **保持内部 account_id**（活跃会话 jti、conversation_id、seq 语义不变）；
- 新增自定义 claim `uid = hum_...`；
- `pkg/ctxuser.PublicUserID` 优先读 `uid`，旧 token 无 `uid` 时回退 `sub`；
- gateway 中间件在 context 同时放内部 `user_id` 与外部 `public_user_id`，
  handler 用内部 id 调 RPC（RPC 两边都接受），需要对外展示时用 public。

## 6. 入站兼容（180 天）

- 所有 RPC 的 `user_id` / `group_id` / `media_id` / `server_msg_id` 入参同时接受
  `hum_`/`grp_`/`med_`/`msg_` 与旧数字 ID：
  - public → 内部：本域表直查 `public_id`；跨域走 Directory；
  - 数字 → 直接走原主键查询；
  - 无法识别/不存在：`InvalidArgument` / `NotFound`（400/404），不做静默 fallback。
- `conversation_id` 仍是 `group:<id>` / `single:<a>:<b>`（Phase 2 才换 opaque `conv_`），
  但它的**组件在对外响应里是 public**，入站两种写法都接受：
  - 存储/`conversation_threads` 始终用内部组件（messages 在 application 层前归一）；
  - 对外 `Message.conversation_id`、seq 状态、已读响应、WS 推送与 admin 投影输出
    `group:grp_x` / `single:hum_a:hum_b`，这样前端 `group:${publicGroupId}` 与
    `inferPeerId` 解析仍然成立；
  - 入站 `group:grp_x` / `single:hum_a:hum_b` 由 `normalizeConversationRef` 解析回内部，
    旧数字组件原样通过。
- 过渡期结束（180 天）后：删除数字 fallback 与 `public_id` 的“空值回退”，
  只保留 public 入站；届时再评估 `conversation_id` 切 `conv_`。

## 7. 消息链路

- `server_msg_id` 对外 = `messages.public_id`；`client_msg_id`、`seq` 不变；
- 发送 ACK、拉历史、推送事件使用同一个 public id：
  - 同步路径写库时生成并持久化；
  - async 路径 producer 生成、wire + 去重映射携带，消费端原样落库；
  - `delivery_publisher` 推送 `server_msg_id` / `sender_id` / `receiver_id` /
    `group_id` / `agent_account_id` / `trigger_server_msg_id` 均取 public；
- `conversation_threads.last_message_id` 仍是内部 `message_id`（内部 FK），admin
  查询按内部 id 回表。

## 8. 验证

```bash
go test ./... -count=1
npm --prefix web run test:run
npm --prefix web run build
kubectl kustomize deploy/k8s >/dev/null
bash scripts/verify-static.sh
# 迁移（需要本地 PG）：
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
  go test -tags integration ./db -run TestPublicID -count=1
```

新增测试：

- `pkg/publicid/publicid_test.go`：格式、熵/唯一性、非法前缀/长度/大小写、
  Go↔SQL base62 固定向量；
- `pkg/ctxuser/user_test.go`、`pkg/auth/token/token_jti_test.go`：JWT `uid` 与旧 token 回退；
- identity `public_id_test.go`：创建生成 public、internal/public 双读、批量混合读；
- msg `public_refs_test.go` / `public_ids_test.go` / `publicmap_test.go`：
  `hum_`/`grp_`/`msg_` 入站解析、conversation 组件归一、ACK/推送/拉取转换一致；
- social / media 各域 public-id 单测；
- `db/schema_contract_test.go`：031 的列/回填/唯一索引/NOT NULL 形状；
- `db/migrations_integration_test.go`：连续执行两次 + 默认值 + 唯一约束（真实 PG）。

## 9. Phase 2

1. `conv_`：conversation 改成独立随机 opaque id + `conversations` 表（或映射表），
   用 `conv_<22 base62>` 彻底替代 `group:/single:` 组件（Phase 1 已经让组件对外是 public）；
2. `agt_` / `bot_`：Agent/Bot 账号建表并复用同一注册表；
3. 把 `pkg/publicid/pg` 的跨域 Directory 替换为各域 public-id lookup RPC；
4. 过渡期结束：删除数字入站 fallback、删除 `public_*` 为空时的内部回退；
5. 评估把 `accounts.account_id` / `groups.group_id` 存储类型正式改为 bigint
   （需要重写 FK，建议与 conversation 重构一起做）。

## 10. 风险与取舍

- **共享库读模型**：`pkg/publicid/pg` 读别的域的表。它是只读、无写入、无 RPC 环，
  但确实打破“rpc 只碰本域表”的严格边界；用过渡包集中隔离，Phase 2 用 lookup RPC 替换。
- **唯一索引建立**：031 用普通 `CREATE UNIQUE INDEX`（迁移 runner 在单事务里，
  不能用 CONCURRENTLY）。当前表规模小；大表上线前应改为在线建索引流程。
- **NOT NULL 收紧**：用 validated CHECK 避免全表扫描，但仍需一次 validation 扫描；
  超大数据量需在低峰执行。
- **enrichment 是 best-effort**：消息已持久化后，跨域 public id 查询失败只会让该次
  响应/推送回退内部 id，不会把成功发送变成错误；监控应对 enrichment error 告警。
- **回滚**：只新增列/索引/函数，旧数字路径始终保留；回滚 SQL 与应用回滚互不依赖。
