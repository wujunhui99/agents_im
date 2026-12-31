# Agent Conversation Hosting

状态：Implemented / Issue #3 V1 extended / Issue #76 Agent group chat V1

## 背景

Agent 回复必须作为普通 IM 消息进入 Message Service，复用 `server_msg_id`、conversation `seq`、read state、outbox 和后续 Gateway/Transfer 投递链路。Agent 系统不能直接写 `messages` 表，也不能在缺少真实 runtime/provider 配置时伪造生产 LLM 成功。

## 目标

- Message Service 持久化并暴露 `message_origin=human|ai|system`。
- AI 消息记录 `agent_account_id`、`trigger_server_msg_id`、`agent_run_id` 和 `allow_recursive_trigger`。
- Conversation hosting 能表示某个 `conversation_id` 由哪个 `agent_account_id` 托管，且可启停。
- Issue #3 AI Hosting V1 支持普通用户在双人单聊中开启“由 AI 代我回复”，设置作用域为 `owner_account_id + conversation_id`，默认关闭。
- 同一个双人单聊最多只能有一方开启 AI 托管；一方开启后，另一方读取状态时必须看到不可用原因，更新开启时必须得到冲突错误。
- `message.created` 事件进入 Agent hosting seam 后，只在发送链路中完成触发选择、幂等接受、托管 owner read seq 推进和后台任务调度；AI 生成不阻塞原始人类消息 ACK。
- 后台任务通过 `AgentRunOrchestrator -> MessageServiceResponseWriter -> MessageLogic.SendMessage` 写回 AI 消息。
- 同一 trigger 使用 idempotency key 防重复回复。
- AI 消息默认不再触发 AI，除非会话策略和消息元数据都显式允许递归。

## 非目标

- 不在缺少真实外部 LLM/provider 配置时伪造成功。
- 不实现 shell/命令执行或未隔离 Python 执行。
- 不实现完整异步 Webhook dispatcher；第一阶段提供可测试 service seam。
- Issue #3 V1 不支持群聊托管。

## 数据模型

`messages` 增加：

```text
message_origin: human | ai | system
agent_account_id
trigger_server_msg_id
agent_run_id
allow_recursive_trigger
```

规则：

- 普通用户发送默认 `human`。
- Agent 自动回复必须使用 `ai`，`agent_account_id` 必须等于 `sender_id`。
- `trigger_server_msg_id` 指向触发本次 Agent run 的已持久化消息。
- `system` 用于系统提示/状态消息，不携带 Agent metadata。

新增表：

```text
agent_conversation_hosting
- conversation_id primary key
- agent_account_id
- enabled
- allow_agent_message_recursion

agent_trigger_idempotency
- idempotency_key primary key
- conversation_id
- agent_account_id
- trigger_server_msg_id
- trigger_event_id
- status: running | succeeded | failed
- response_server_msg_id
- error_message

conversation_ai_hosting_settings
- owner_account_id
- conversation_id
- enabled
- mode: auto_reply
- max_recent_messages
- summary_enabled
- created_at
- updated_at
```

失败 trigger 会记录为 `failed`；相同 key 后续可重新进入 `running`。`running` 或 `succeeded` 的 key 不会重复执行。

`conversation_ai_hosting_settings` 使用 `(owner_account_id, conversation_id)` 主键保存当前用户设置，并通过 `enabled=true` 的 `conversation_id` 唯一约束保证同一双人单聊只有一方可开启。V1 只允许 `single:*` 会话，默认 `max_recent_messages=30`，`summary_enabled=false` 作为后续 rolling summary 占位。

## 数据流

```text
MessageLogic.SendMessage accepts human message
-> messages row includes message_origin=human
-> message.created outbox payload includes origin metadata
-> MessageCreatedHook calls Agent hosting seam with the persisted message snapshot
-> target Agent resolved from direct-chat AI hosting setting, hosting config, or explicit target list
-> AgentRunOrchestrator calls agentruntime.Runtime
-> MessageServiceResponseWriter calls MessageLogic.SendMessage
-> Message Service persists AI message with message_origin=ai
-> message_outbox records normal message.created event for AI message
```

`internal/logic.MessageLogic` exposes a narrow `MessageCreatedHook`; the hook runs after message persistence and idempotency resolution, using a stable `message.created:<server_msg_id>` event id. `internal/agentim.ConversationHostingService` implements that hook, owns trigger selection and idempotency, and does not own message storage. The hook is fail-continue from the sender's perspective because the original message has already been accepted; hook failures are logged/recorded instead of turning a stored message into a failed send ACK.

For direct-chat AI hosting, once a trigger is accepted by `agent_trigger_idempotency`, the service advances the hosted owner's read seq to the trigger seq through the existing Message Repository read-state seam. That mark-read happens before the async runtime call and is independent of LLM/provider success.

`MessageServiceResponseWriter` is the only writeback path and depends on the narrow `MessageSender` interface compatible with `MessageLogic.SendMessage`. V1 async execution is process-local in `message-api`, guarded by the durable trigger idempotency row. A future durable Agent trigger worker can consume the same trigger/idempotency contract to recover queued/running work after process restart.

## 触发规则

- Issue #3 direct-chat AI hosting：当 `conversation_ai_hosting_settings.enabled=true`，且触发消息是对端发送的 `human` 单聊消息时，目标 owner 为开启托管的一方。AI 回复必须通过 `MessageLogic.SendMessage` 写入，`message_origin=ai`，`sender_id/agent_account_id` 均为被托管 owner，`trigger_server_msg_id` 指向触发消息。
- Hosted conversation：`agent_conversation_hosting.enabled=true` 时，目标 Agent 为配置的 `agent_account_id`。
- Private Agent chat：hosting seam 可通过 `AgentAccountResolver` 校验 receiver 是 active Agent account。
- Group trigger：Issue #76 V1 由 explicit `TargetAgentAccountIDs` 或上游 mention metadata 提供目标 Agent；完整自由文本 @ 解析留给上游事件构造方。普通群消息没有显式目标时不触发 Agent。
- Group target authorization：目标 Agent 必须是该群 active 成员。Conversation hosting seam 通过 groups member lookup 校验 `requesting_user_id` 和目标 Agent 成员状态；非成员/未授权目标写入 `agent_trigger_idempotency.status=failed`，不调 runtime，也不写假 AI 回复。
- AI-origin message：默认跳过。只有 `agent_conversation_hosting.allow_agent_message_recursion=true` 且消息 `allow_recursive_trigger=true` 时才允许递归。
- System-origin message：不触发 Agent。
- Issue #3 V1 不处理群聊；群聊读取/更新 AI 托管设置返回显式错误。

## HTTP API

```text
GET /conversations/:conversation_id/ai-hosting
PUT /conversations/:conversation_id/ai-hosting
```

`PUT` body:

```json
{
  "enabled": true
}
```

Response data:

```json
{
  "conversationId": "single:1001:2002",
  "chatType": "single",
  "enabled": false,
  "available": false,
  "peerEnabled": true,
  "unavailableReason": "对方已开启 AI 托管，本会话暂时只能由一方开启",
  "maxRecentMessages": 30,
  "summaryEnabled": false
}
```

未开启时 `enabled=false` 且 `available=true`。当前用户已开启时 `enabled=true` 且 `available=true`。对端已开启时 `enabled=false`、`available=false`、`peerEnabled=true`，前端禁用当前用户的开关并展示中文原因。

## Runtime Context

托管回复 runtime request 只能包含 bounded recent messages，当前实现最多取最近 30 条，并携带 `summary_used=false` 占位；不能把全量历史、token 或 provider secret 写入日志或响应。开发初期暂不把 Agent audit 作为合规审计系统处理：运行记录可以保留调试所需的触发输入/模型输出摘要，后续进入正式审计阶段时再收紧脱敏、保留周期和访问控制。缺少 DeepSeek provider/model 配置时 production runtime fail closed，触发记录为失败，不创建硬编码或 fake AI 消息。

## 直连 Agent 私聊 Conversation Store（#686）

直连 agent 私聊（收信方为 active agent 账号、single 会话，judge `KindAgentInbox`）的上下文改由 agent 域**自有** conversation store 承载，**不再**每次触发同步调 messages `PullMessages` 拉历史；托管（human-human 被托管）与群聊仍走旧 messages 历史路径。

- **表**：`agent_private_conversations`（migration 026）。一会话一行，`rounds`(jsonb) 保存 `(user 批次, assistant 回复)` 对（攒到 20 轮触发摘要，见下节）；`pending`(jsonb) 暂存未消费的 user 消息；`last_consumed_seq` 做冪等；`state`(idle/running)+`running_until` 租约做合流闸门。数据源为 Kafka：`agent.trigger.v1` 消费直写，consumer group offset 即 durable log，无需 messages 回补。
- **合流（coalescing）**：AI 回复在途（`state=running`）时用户追发的多条消息只累积到 `pending`；一轮把该会话所有未消费 user 消息**改行合并成一条 user 输入**一起回复（不逐条回复），跑完再检查 `pending`——有残留则续跑一轮，否则落 `idle`（`orchestrator.PrivateChatCoalescer`）。run 失败时消费该批（`DiscardPending`，失败提示已直接回发用户）避免对同一失败批无限重试。
- **Prompt 形状**：`system + rounds 展开的 user/assistant 严格交互历史 + 当轮合并后的 user 批次`（`buildFromPrivConv`），连续 user 合并成单条、不下发连续同 role。
- **冪等**：私聊由 store 的 `last_consumed_seq` + running 闸门保证，取代 `agent_triggers` 台账（后者仍服务托管/群聊）。AI 回复经 Kafka 回流被 judge 递归闸门丢弃、不入 store，assistant 历史由 `CommitRound` 落库。

### 长期记忆 + 用户画像（#688）

`rounds` 从"硬砍 16 轮"改为"**攒到 20 轮触发摘要**"（`privconv.SummarizeThreshold`）：把最早的 18 轮折进 **长期记忆**、保留后 2 轮（`KeepRoundsAfterSummary`）保证连续性。`agent_private_conversations` 加两列 `long_term_memory` / `user_profile`（migration 027）。

- **摘要**：`orchestrator.PrivateChatCoalescer.maybeSummarize` 在每轮 `CommitRound` 后于 running 锁内**串行**触发（无并发）。`ConversationSummarizer`（DeepSeek 实现 `eino.DeepSeekSummarizer`）把「旧长期记忆 + 旧用户画像 + 被折叠的轮」重摘要成新的 `long_term_memory`（≤4096 字符，允许丢弃旧信息）与 `user_profile`（≤2048 字符，抽取用户个人信息增量更新），经 `store.ApplySummary` 落库并移除已摘要轮（`seq_to<=cutoff`），保留后续轮（后 2 轮 + 摘要期间新增轮）。
- **降级**：摘要 LLM 失败 / 产物为空 → 记日志、不 `ApplySummary`、不丢轮，留待下次触发；`CommitRound` 的 `DefaultMaxRounds`(40) 仅作防膨胀安全兜底。
- **注入**：请求构建器 `buildFromPrivConv` 把非空 `long_term_memory` / `user_profile` 以 `[长期记忆]` / `[用户画像]` 段拼进 system prompt，再接近 2 轮交互历史 + 当轮合并 user。

## 失败优先

- 未配置 repository、runner、Message Service writer 或 runtime builder 时返回明确错误。
- Runtime/build/audit/writeback 失败时在后台记录错误，并把 trigger idempotency 状态记录为 `failed`；原始人类消息发送不会因此回滚或等待。
- 缺少真实生产 provider 配置时 runtime 必须 fail closed；测试可注入 deterministic runtime。

## 验证方式

```bash
PATH=/tmp/go/bin:$HOME/go/bin:$PATH go test ./internal/agentim ./internal/repository ./tests
PATH=/tmp/go/bin:$HOME/go/bin:$PATH go test ./...
bash scripts/verify-static.sh
```
