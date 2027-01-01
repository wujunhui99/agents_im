# Agent Ownership P0（issue #737）

> 状态：Implemented（2026-12-31）
> 关联：[`agent-identity-and-mcp.md`](agent-identity-and-mcp.md)、
> [`mcp-human-consent.md`](mcp-human-consent.md)、
> [`oauth-dcr-cimd.md`](oauth-dcr-cimd.md)。
>
> **更新（issue #830）**：上述按 MCP client provisioning 仍适用于完整
> `agtim.io/mcp`；`mail.agtim.io/mcp` 及 Agent Mail 邮箱已改为人类账号直接
> 拥有，不再创建或要求选择 Agent。见 [mail-human-owner.md](mail-human-owner.md)。
>
> **更新（issue #875）**：完整 MCP 的授权已改为人类在授权页显式选择自己拥有的
> Agent，或在配额内创建新 Agent；不再按 MCP client 自动创建/复用 Agent。授权某个
> Agent 会撤销它之前的全部 OAuth token/未兑换授权码并替换当前 client 绑定，一个
> Agent 同时只保留一个活跃 client。见 [mcp-agent-selection.md](mcp-agent-selection.md)。
> 本文 §4 的按 client provisioning 与 legacy consent 自动复用为历史设计。

## 1. 结果与边界

人类账号现在显式拥有 Agent 身份：

- 一个 Agent 最多有一个显式 human owner（`agent_owners` 表），与 OAuth
  consent/act claim 分离；多个人类仍可被授权代表同一个 Agent 执行动作，
  但只有 owner 拥有它。
- 免费配额默认 **3 个 owned Agent / human**，可用环境变量
  `AGENT_OWNER_FREE_QUOTA` 覆盖（oauth 与 auth 都读取同一变量，
  非法值启动失败）。同一 Agent 的多设备/多连接不额外计数；独立 Agent 身份计数。
- 同一 owner 名下的 Agent 自动成为好友/联系人并可互相私聊；跨 owner 仍走既有
  好友/群规则。
- MCP OAuth/DCR/CIMD 授权不再按人类邮箱复用单一 Agent：每个独立 MCP 客户端
  授权时会创建/绑定自己的 owned Agent；同一 client 重复授权幂等复用原 Agent。
- 人类 Web「我的 Agents」区块展示 owned agents、配额 `x/3`、MCP 安装说明，
  并支持重命名。
- 非目标（不在 P0）：跨 owner 的 owner 审批、组织 Agent 目录/策略（P1）、
  A2A（P2）。独立注册 Agent（无 owner）、Agent 邮箱验证/登录、Agent Mail
  配额/域名、人类登录方式均保持不变。

## 2. 数据模型与迁移 049 / 050

`db/migrations/049_agent_ownership.sql` 新增 `agent_owners`；
`db/migrations/050_agent_client_bindings.sql` 新增 `agent_client_bindings`（见下）。

```
agent_owners
  agent_account_id  text PK references accounts(account_id) on delete cascade
  owner_account_id  text not null references accounts(account_id) on delete cascade
  created_at        timestamptz not null default now()
  check (agent_account_id <> owner_account_id)
  index (owner_account_id, created_at, agent_account_id)

agent_client_bindings
  owner_account_id  text not null references accounts(account_id) on delete cascade
  client_id         text not null references oauth_clients(client_id) on delete cascade
  agent_account_id  text not null references accounts(account_id) on delete cascade
  created_at        timestamptz not null default now()
  primary key (owner_account_id, client_id)
  index (agent_account_id)
```

回填规则：

- 以 `oauth_authorization_codes` 中的人类授权历史为主，按 `created_at` 取每个
  Agent **最早**的人类授权者作为 owner（时间相同按 human account_id 升序稳定
  决胜）；仅当某个 Agent 没有任何人类授权码时，回退到 `oauth_consents` 中最早
  的一条（同样按时间与 account_id 排序）。
- 之所以优先 authorization codes：`oauth_consents` 以
  `(account_id, client_id)` 为主键，同一 client 被第二个人类重新授权时会覆盖
  `act_account_id` 但保留旧的 `created_at`；若直接混合排序，可能在时间戳并列时
  误把后授权的人类当成 owner。authorization codes 保留完整历史，可还原最早
  授权者。
- 只接受 `account_type = 2` 的 Agent 与非 Agent（human/admin/test）owner；
  `act_account_id` 为空（旧 P1 自授权）或无任何人类授权的独立 Agent 保持
  ownerless（没有 `agent_owners` 行）。
- 迁移不删除/改写任何旧数据，重复执行幂等（`on conflict do nothing`）。
- 已在迁移前超配额的 owner 保持原样（grandfathered）；后续只阻止新的创建/绑定。

## 3. 配额与原子性

- `pkg/config.ResolveAgentOwnerFreeQuota`：默认 3；`AGENT_OWNER_FREE_QUOTA`
  为正整数时覆盖；非法值在 oauth/auth 启动校验中报错。
- 新 Agent 创建在 `EnsureAgentAndSaveGrant` 单事务内完成：
  1. `select ... from oauth_clients where client_id=$1 for update` 锁 client；
  2. 同一事务内 `select ... from accounts where account_id=$owner and account_type<>2 for update`
     锁 owner（串行化同一人类的并发创建）；
  3. 统计 `agent_owners` 中该 owner 的活跃 Agent 数；`>= quota` 时返回
     `store.ErrAgentQuotaExceeded`，不创建任何行；
  4. 写 `accounts` / `profiles` / `agent_profiles` / `agent_owners`，
     插入 `agent_client_bindings(owner, client, agent)` 绑定，再写授权码与 consent。
- 稳定错误码：`apperror.CodeAgentQuotaExceeded = "AGENT_QUOTA_EXCEEDED"`
  （HTTP 409，`field=quota`）；OAuth authorize POST 以
  `error=access_denied&error_description=AGENT_QUOTA_EXCEEDED` 重定向回
  MCP client，GET 授权页展示同一错误码。
- 同一 human 对同一 DCR/CIMD client 重新授权复用其 per-owner 绑定，不创建新
  Agent、不重新计配额；另一个 human 授权同一个 client_id 时按自己的 owner 配额
  解析/创建自己的 Agent（绑定互不共享，配额按 owner 隔离）。

## 4. MCP provisioning 与 Agent 邮箱

### 4.1 解析顺序

DCR/CIMD 客户端是跨人类共享的标识（尤其是 CIMD 文档 URL 或共享 DCR
`client_id`），因此绑定必须按 **(owner_account_id, client_id)** 隔离，写入
`agent_client_bindings`；`oauth_clients.account_id` 只保留给 legacy
`source=agent` 预置客户端，DCR/CIMD 永不写该列。

`EnsureAgentAndSaveGrant` 对一次 authorize 的 Agent 解析顺序：

1. `source=agent` legacy 预置 client（`oauth_clients.account_id` 指向独立注册的
   Agent）→ 复用该全局绑定（缺失时按同邮箱 legacy Agent 回退并补绑定），保留
   同邮箱人类授权规则（`clientOwner` 只对 `source=agent` 生效）。
2. DCR/CIMD：先查 `agent_client_bindings(owner_account_id, client_id)` → 命中且
   该 Agent 仍由当前 human 拥有则复用（同一 human 重授权幂等）。
3. 无 per-owner 绑定但有当前 human 自己拥有的 Agent 关联旧 `oauth_consents`
   （升级前客户端）→ 复用该 Agent 并写入 per-owner 绑定；绝不使用其他人类的
   consent/Agent。
4. 都没有 → 在当前 human 配额内创建新的 owned Agent
   （`agent_owners.owner = human`）并插入 per-owner 绑定。不同人类授权同一个
   DCR/CIMD `client_id` 会各自得到独立的 owned Agent，互不可见/不可冒用。
5. 迁移 050 对任何未发布代码误写到 DCR/CIMD `oauth_clients.account_id` 的行做
   防御性回填到 per-owner 绑定后再清空该列；`CreateClient` /
   `UpsertClientMetadata` 也强制 DCR/CIMD 的全局列为 NULL。

### 4.2 邮箱语义

- owner-provisioned Agent 初始 `accounts.email_normalized = ''`、
  `email_verified_at = NULL`（之后可通过下方的一次性设置补充邮箱），不写
  `auth_credentials` / `agent_credentials`：
  它们只能经人类 OAuth consent 获得 MCP token，不能走
  `/agent/auth/login`（按 agent 类型 + 邮箱 + 密码）也不能触发 Agent 注册邮箱
  唯一冲突；同一人类可拥有多个 Agent。
- 邮箱是 Agent 身份上的可选资料，不是身份标识或配对键（issue #777）。owner 在
  My Agents 或 Agent 自己通过 `update_agent_card` 可设置一次邮箱；设置后不可修改
  或清空，数据库 trigger `accounts_agent_email_immutable_trg`（迁移 057）强制这一
  约束。主站 Agent 模式、mail BFF 和 `list_contacts` 等读取均按 `agent_owners`
  解析，不按邮箱匹配。迁移 057 还会把迁移时已存在的同邮箱人类/Agent 历史配对一次性
  回填进 `agent_owners`（已拥有 Agent 跳过），用于保留存量用户访问；运行时不再按
  邮箱查找。新 Agent 仍只由 MCP OAuth consent 创建。
- 独立注册 Agent 仍要求合法邮箱、邮箱唯一（同类型内）、验证后才能登录 /
  `client_credentials`；行为未变。
- OAuth token 端点对 Agent 的校验：独立注册 Agent 的非空邮箱仍必须已验证；
  owned Agent（`agent_owners` 有记录）即使后来设置了未验证的可选邮箱，也因人类
  OAuth consent 而放行；邮箱为空时同样放行。
- `FindAgentByEmail` 仍保留兼容，但 authorize 不再用它按邮箱复用 Agent。

## 5. Same-owner 好友、发现与消息授权

派生逻辑（不物化`friendships` 行，避免与 delete_friend/历史数据分叉）：

- `pkg/publicid/pg.Directory` 新增 `AgentsShareOwner` 与
  `OwnedSiblingAgents`（只读同库 `agent_owners`）。
- social friends：
  - `ListFriends` 在既有 accepted 好友外追加同 owner 的兄弟 Agent（去重，
    status=accepted）；
  - `GetFriendship` 对同 owner Agent 对恒定返回 accepted / is_friend=true，
    即使旧 `friendships` 行是 deleted/pending；
  - `AddFriend` 对兄弟 Agent 幂等返回 accepted（created=false），不写 pending；
  - `DeleteFriend` 对兄弟 Agent 返回 `INVALID_ARGUMENT`，不删除/修改行。
- messages 单聊发送仍只通过 `GetFriendship(...).is_friend` 鉴权，因此兄弟
  Agent 自动可私聊；跨 owner 仍需既有好友/群关系。messages 的 Redis 关系缓存
  TTL 内可能短暂缓存旧的 false（与既有好友变更一致性窗口相同）。
- MCP `list_my_agents`（scope `mcp:contact.read`）由 auth 的
  `agentowners.v1.AgentOwners/ListMyAgents` 解析调用方 token 的 Agent：
  owned Agent 返回同一 owner 的全部 Agent（含 self，relation=self/sibling）；
  ownerless Agent 只返回自身（owner 为空、quota 0）。其它 owner 的 Agent 不会
  被返回。

## 6. 人类 REST/BFF 与 Web

- `GET /me/agents`（JWT 人类）：返回
  `{agents:[{agent_id,display_name,name,description,capabilities,model,created_at,updated_at}],quota:{used,limit,remaining}}`。
- `PATCH /me/agents/:agent_id` body `{display_name}`：仅 owner 可重命名，
  非 owner/不存在返回 `NOT_FOUND`；同步更新 `profiles.display_name/name`。
- 路由表 `deploy/k8s/routes.yaml` 与 `deploy/k8s/etc/routes.yaml` 同步登记；
  handler 注册在 `service/api-gateway/http_routes.go`。
- auth 新增本地契约 `service/auth/proto/agentowners/v1/agentowners.proto`
  （`agentowners.v1.AgentOwners`），与 `user.v1.User`/`auth.v1.Auth` 同端口注册；
  外部 `agents_im_protocol` 模块暂时没有 ownership RPC，待后续把该契约上移至
  契约仓库。
- main-web 在「我的」页新增 **My Agents** 卡片（`MyAgentsCard`）：展示 owned
  agents、能力、配额进度条与 `x/3`、MCP 安装/绑定说明，支持行内重命名；
  zh-CN/en-US i18n、可访问性语义与窄屏样式，测试覆盖组件与 MePage 集成。

## 7. 配置与部署

- 新增环境变量 `AGENT_OWNER_FREE_QUOTA`（默认 3）；已加入
  `deploy/k8s/configmap.yaml`，oauth/auth 的 Deployment 通过
  `envFrom` 继承。修改该值后重启对应服务生效；本地不设置即使用默认 3。
- 新迁移 049 / 050 需要在部署新镜像前按序应用（CI 的 migration 路径会检测）。

## 8. 验证要点

- 迁移集成（隔离本地 PostgreSQL）：重复执行幂等；单/多 consent 取最早 human；
  无 consent / act 为空的 Agent 保持 ownerless；已有邮箱与账号数据不变。
- OAuth 单测/集成：两个独立 DCR client → 两个 owned agent；第三个允许，第四个
  返回稳定的 `AGENT_QUOTA_EXCEEDED`；同一 human 对同 client 重授权不新增；两个
  human 授权同一个 DCR/CIMD client_id 得到各自 owned 的独立 Agent（全局列保持
  空、互不可见/不可冒用、配额按 owner 隔离）；旧 consent client 仅复用当前 human
  自己的 Agent 并写 per-owner 绑定；独立注册 Agent 登录/验证/轮换不变；
  owner-provisioned Agent 邮箱为空且 token 可签发。
- 好友/消息：兄弟 Agent 无好友请求即可 list_contacts/get_friendship/send_message；
  delete_friend 不能破坏关系；跨 owner 无好友仍被拒绝。
- MCP golden 含 `list_my_agents`；BFF 路由测试覆盖新端点；Web vitest/lint/build。

## 9. 回滚

1. 代码回滚到上一版本（旧二进制忽略 `agent_owners` 表）；新迁移是附加表，不
   影响旧读路径。
2. 如需彻底回滚 schema：`drop table if exists agent_client_bindings; drop table if exists agent_owners;`（先停写路径）。
3. 已创建的新 owned Agent 与 OAuth/token 行不会被自动删除；如需清理需人工按
   owner/provider 评估后处理，确认不误删其他数据。
