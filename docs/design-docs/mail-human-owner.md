# Flight Human-Owned Mailboxes (Issue #830)

> 状态：Implemented（2027-01-01，issue #830）
> 范围：`service/auth`、`service/mailbox`、`service/mcp-gateway`、`service/payment` (mailpay)、
> `mail-web`、`console-web`、migrations 059/060。
> 关联：[agent-mail human consent](mcp-human-consent.md)、[agent ownership](agent-ownership-p0.md)。

## 背景与目标

此前 Agent Mail 的邮箱、配额和 OAuth 身份都挂在 Agent 上：每个新 MCP 客户端授权时
自动创建一个 owned Agent；mail-web 隐式取第一个 owned Agent；mail-only
`mail.agtim.io/mcp` 与完整 MCP 共用 Agent 创建流程。issue #830 的目标是：

- 邮箱归属人类账号，而不是 Agent；
- `mail.agtim.io/mcp` 直接以人类账号 OAuth 登录访问其邮箱，不创建、不要求选择 Agent；
- 没有 Agent 的人类账号也能领取和使用邮箱；
- 现有邮箱、邮件、地址、组织共享、配额和支付容量在迁移后不丢失；
- 完整 MCP（`agtim.io/mcp`）不涉及邮箱归属；其 Agent 选择/单在线会话流程见
  [mcp-agent-selection.md](mcp-agent-selection.md)（issue #875）。

## 数据模型（Migration 059）

- `mail.mailboxes.owner_account_id`、`mail.quota_subjects.owner_account_id`、
  `mail.quota_grants.owner_account_id` 存 `public.accounts.account_id`（人类 owner 的
  内部 id；ownerless 旧 Agent 存它自己的内部 account id）。
- `mail.owner_aliases(subject_id, owner_account_id, reason)` 持久化旧 Agent public id /
  内部 id 到 owner 的映射，供旧待支付订单、旧 Agent token 和 orphan 数据解析。
- 迁移按顺序回填：
  1. 显式 `agent_owners` → 人类 owner；
  2. 无 owner 的 Agent → 自身 account id；
  3. 同邮箱人类 → 人类 owner；
  4. 仍无映射的 orphan Agent 的邮箱若属于某个活跃组织 → 组织唯一活跃人类 owner（否则创建者人类）；
  5. 其余保留原 key。
- 配额 subject 按 owner 合并：人类 owner 的 base = `greatest(3, sum(旧 per-Agent base))`，
  保持 grandfathered 容量；grants 逐行 re-key，保留全部状态、幂等键与订单行唯一约束；
  owner plan 原本就是 human internal id，不变。
- 同一 owner 迁移后可能有多个旧 Agent 的 `is_primary` 邮箱：保留最早的一个 primary，
  其余仅清除 primary 标记，地址/邮件/状态数据不动。
- 不删除任何 mailbox/message/quota/order 行；060 只给 `mailpay.orders` 增加
  `owner_account_id`（backfill owned Agent 订单，orphan 保留 legacy `agent_id`）。

## 运行时归属解析

- Mailbox service `ResolveMailOwner`：
  - `hum_...` → 对应人类内部 account id（非人类账号被拒绝）；
  - `agt_...` → `agent_owners` 的人类 owner → 否则自身内部 account id → 否则 `owner_aliases`；
  - 内部数字 id / 已解析的 owner id 原样使用。
- BFF 用会话中的 human public id 作为 `X-Mail-Owner-ID` 调内部 API；mail-only MCP
  human token 直接用 `hum_...` subject；完整 MCP / Agent REST 的 Agent token 仍传
  `agt_...`，由 mailbox service 解析到人类 owner。
- 配额：同一 owner 的 mailbox 数、base、grants、plan seats 全部 pooled；free 规则为
  最多 3 个 free mailbox、每个 free suffix 最多一个 free mailbox；`agtim.io` 与重复
  suffix 需要购买容量。历史 grandfathered base 和 free flags 保留。
- Claim 事务以 owner account id 做 advisory lock，并锁 owner 的 quota_subjects 行。

## Mail-only OAuth（Auth / MCP Gateway）

- Mail-only 判定（满足其一）：授权请求 scope 只有 `mcp:mail.read`/`mcp:mail.write`；
  `resource` 参数 host 在 `MailOnlyResourceHosts`（默认 `mail.agtim.io`，env
  `OAUTH_MAIL_ONLY_RESOURCE_HOSTS`）。
- Mail-only authorize GET 不查询 owned Agent、不计算 Agent 配额、不渲染 Agent 创建文案；
  POST 调 `SaveHumanAuthorizationGrant`，授权码/consent 记在人类账号下，不创建任何 Agent 相关行。
- Token endpoint 对 human subject 只在 mail-only scope 下允许，签发 `typ=human`、
  `sub=uid=hum_...` 的 OAuth token；refresh 轮换保持人类账号。完整 MCP 授权仍签发 Agent token。
- MCP gateway 的 mail-only surface 接受 human token（仅 mail scopes），完整 surface 和
  Agent REST 拒绝 human token。Session 保存 subject/kind，mail/org/audit/rate-limit/feedback
  使用 subject；mail-only metadata 只广告两个 mail scopes。
- 工具仍不接受客户端传入的 account/agent id；order 查询按 human buyer 或 Agent owner 校验。

## Web / BFF

- `/c/mailbox` 只保留人类级路由：`/summary`、`/mailboxes`、`/domains`、
  `/mailboxes/:id/messages`、`/mailboxes/:id/organization`、`/orders` 等；旧的
  `/c/mailbox/agents/:agent_id/*` 路由移除。
- BFF 不再依赖 AgentOwners 查询邮箱；所有 handler 从 human session 取
  `hum_...`，发送 `X-Mail-Owner-ID`。mail-web/console-web 删除 Agent 列表/首 Agent
  选择/Agent 切换 UI；没有邮箱时显示普通空态，不再要求先连接 Agent。
- mailpay 下单目标为 human owner（`owner_account_id`），webhook 仍兼容旧订单
  provider metadata 里的 `agent_id`；履约时优先用 owner，否则 legacy agent id
  由 mailbox service 通过 `owner_aliases` 解析。

## 非目标

- 不改 Agents IM 消息/社交身份模型，也不改完整 MCP 按 client 创建 owned Agent 的流程。
- 不实现出站 SMTP。

## 验证

- 单元/集成：mailbox service/store/httpapi 测试；auth/mcp-gateway/mailpay 测试；
  `go test -tags=integration ./db ./tests`；本地 Postgres fresh migration 001–060；
  059 fixture（owned/ownerless/orphan/org owner/grants/plan/messages）验证容量/归属/幂等。
- 部署后：健康检查 + 真实 mail-only OAuth human 流程 + 旧邮箱/订单兼容 smoke。
