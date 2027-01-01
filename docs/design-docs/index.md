# Design Docs Index

适用场景：需要技术方案、跨模块约束、数据流、服务边界或重要工程决策时从本索引按主题进入。

设计文档用于记录系统级设计、重要技术决策和跨模块约束。每个设计文档都应包含背景、目标、非目标、方案、取舍、风险和验证方式。

## 核心文档

- [core-beliefs.md](./core-beliefs.md)：Agent-first 工程核心理念
- [system-boundaries.md](./system-boundaries.md)：IM 后端、Agent 系统、前端系统职责与边界
- [im-agent-contract.md](./im-agent-contract.md)：IM 与 Agent 第一阶段 API/Event Contract
- [account-service-terminology.md](./account-service-terminology.md)：Account Service 术语与 V0 compatibility、account_type
- [user-auth-friends-groups-boundaries.md](./user-auth-friends-groups-boundaries.md)：Account/Auth/Friends/Groups 微服务边界
- [rest-service-context-boundaries.md](./rest-service-context-boundaries.md)：REST/Gateway focused ServiceContext 边界（**Superseded/历史存档**：顶层 `internal/` 已于 #618 完全退役）
- [ddd-context-map.md](./ddd-context-map.md)：限界上下文地图、messages 四层样板、依赖规则、Phase 1–4 计划、跨上下文事件与 ACL 约定
- [jwt-auth-middleware.md](./jwt-auth-middleware.md)：统一 JWT 鉴权中间件与 context user 规则
- [user-service-go-zero.md](./user-service-go-zero.md)：Account Service go-zero 实现设计
- [message-chain-contract.md](./message-chain-contract.md)：消息链路接口契约与 OpenIM 借鉴设计
- [message-storage.md](./message-storage.md)：消息存储 PostgreSQL/Redis 契约设计
- [postgres-persistence.md](./postgres-persistence.md)：第一阶段 PostgreSQL 持久化 schema、配置和 repository 设计
- [database-schema-v2.md](./database-schema-v2.md)：下一版数据库 schema 讨论稿，记录无物理外键、应用层校验、smallint 枚举、账号/Profile/Auth/Friends/Groups 表改进方向
- [snowflake-id-generation.md](./snowflake-id-generation.md)：media_id / msg_id 共用雪花 ID 生成器（RoutedFlake）位布局、机器号来源选型与 API（#527 §0/§1，#528）
- [media-msg-id-bigint-migration.md](./media-msg-id-bigint-migration.md)：ADR — media_id/msg_id text→bigint 的 wire 承载（十进制字符串）+ 迁移（clean cutover）决策与对 #530/#531 的约束（#527/#529）
- [message-outbox.md](./message-outbox.md)：Message Service transactional outbox 事件源与 worker 轮询契约
- [gateway-message-contract.md](./gateway-message-contract.md)：Gateway WebSocket command 到 Message Service RPC 的第一阶段映射契约
- [redis-presence.md](./redis-presence.md)：Redis 在线状态与 Gateway 连接元数据契约
- [websocket-gateway.md](./websocket-gateway.md)：WebSocket Gateway 第一阶段真实入口、JWT handshake、connection manager 和 command router
- [adapter-layer-framework-research.md](./adapter-layer-framework-research.md)：适配器层框架选型调研（go-zero / gin / echo / chi / fiber / goframe / kratos / net-http+grpc-go）与分阶段迁移路径（截至 2026-11-30）
- [clink-user-id-research.md](./clink-user-id-research.md)：clink 用户/客户 ID、wallet 关系、email 唯一性与对外 ID 格式调研（issue #704，2026-12-02）
- [public-id.md](./public-id.md)：双层 ID — 内部雪花主键 + 对外 `<prefix>_<22 base62>`（hum_/grp_/msg_/med_，Phase 2 conv_/agt_/bot_）、迁移/兼容/回滚（issue #704）
- [publicmap-cache.md](./publicmap-cache.md)：public-id enrichment 的进程内 L1 缓存 — 不可变 internal→public 映射 + LRU/TTL + 负缓存 + singleflight、指标与配置、memory 后端压测对比（issue #704）
- [msg-memory-mode.md](./msg-memory-mode.md)：Storage.Backend=memory 端到端无 PG — 内存 public-id 目录、内存 ConversationAccessChecker、seed 文件、剩余 PG 入口与安全门禁（issue #704）
- [oauth-dcr-cimd.md](./oauth-dcr-cimd.md)：OAuth 动态客户端注册（RFC 7591）与 Client ID Metadata Document（CIMD）、SSRF/redirect 校验、缓存、Codex 接入与迁移 035（issue #704）
- [websocket-production-runbook.md](./websocket-production-runbook.md)：生产 WebSocket、message-transfer fanout 与 k8s/Ingress/ConfigMap 排查坑位手册
- [websocket-reconnect-sync.md](./websocket-reconnect-sync.md)：WebSocket 重连、缺失消息同步、稳定 ACK error envelope 和重复拉取契约
- [message-transfer-worker.md](./message-transfer-worker.md)：Message Transfer worker 第一阶段事件消费、投递调度和重试契约
- [gateway-push-delivery.md](./gateway-push-delivery.md)：Gateway push delivery 第一阶段 dispatcher、server push envelope 和 in-memory fanout
- [go-ws-fanout-zerocopy.md](./go-ws-fanout-zerocopy.md)：Go WebSocket fanout 一次编码 + 共享 ServerFrame（issue #704；编码一次、N 连接共享 []byte、JSON/1MiB/per-connection 回退与基准）
- [gateway-split.md](./gateway-split.md)：把合并版 `service/gateway` 拆成无状态 `api-gateway`（REST BFF）与有状态 `msg-gateway`（WS + push gRPC）的边界、端口、配置、迁移与回滚（#704）
- [platform-hardening-l6.md](./platform-hardening-l6.md)：L6 平台加固 — api-gateway 真实依赖 `/readyz`、MCP token 撤销 30s 缓存、429 + Retry-After、403 `insufficient_scope`、`/metrics` 收内网（issue #704）
- [admin-alignment.md](./admin-alignment.md)：admin console 对齐 email-only 身份与 public id（hum_/grp_/msg_）、下线 Task Reports/Observability、保留功能清单/API 变更/数据来源（issue #704）
- [admin-config.md](./admin-config.md)：admin「配置」只读查看 ConfigMaps/Secrets、Secret 掩码与不返回值、in-cluster RBAC、审计与风险（issue #704）
- [transfer-gateway-dispatcher.md](./transfer-gateway-dispatcher.md)：Transfer worker 到 Gateway delivery dispatcher 的本进程适配器契约
- [message-delivery-reliability.md](./message-delivery-reliability.md)：MVP 投递尝试模型、状态流转和重试/失败记录规则
- [gateway-presence-routing.md](./gateway-presence-routing.md)：Gateway 连接生命周期接入 PresenceStore，并为未来跨实例投递提供路由 metadata
- [read-receipts.md](./read-receipts.md)：已读回执状态模型、单调推进和扩展设计
- [observability-mvp.md](./observability-mvp.md)：Backend MVP health、readiness、metrics 和 trace/request ID 基础
- [distributed-tracing-tempo.md](./distributed-tracing-tempo.md)：OpenTelemetry Collector + Grafana Tempo 分布式追踪后端、查询和运维约束
- [llm-observability.md](./llm-observability.md)：AI Hosting LLM 观测、Langfuse sink 边界和 deterministic eval harness
- [im-agent-decoupling.md](./im-agent-decoupling.md)：IM 与 Agent 解耦设计
- [websocket-reliability.md](./websocket-reliability.md)：WebSocket 可靠性设计
- [agent-tooling.md](./agent-tooling.md)：Agent 工具调用体系设计
- [agent-system-architecture.md](./agent-system-architecture.md)：Agent 账号类型、prompt/tool/skill registry、RustFS skill 文件、MCP 和 Python Executor 第一版架构
- [agent-runtime-eino.md](./agent-runtime-eino.md)：Agent Runtime 本地接口、Eino 适配边界和 fail-first 请求/结果校验
- [python-executor-sandbox.md](./python-executor-sandbox.md)：`python.execute` local tool、disabled default executor 和未来独立沙箱执行服务边界
- [agent-conversation-hosting.md](./agent-conversation-hosting.md)：Agent 会话托管、message_origin、AI 写回 Message Service 和防循环幂等设计
- [ai-reply-v1.md](./ai-reply-v1.md)：会话级 AI 回复 V1：默认关闭、手动 suggest-only 草稿、bounded context 与 summary 预留
- [email-verification-mail-service.md](./email-verification-mail-service.md)：注册邮箱验证码发信方案调研、DNS/SMTP 部署清单与 Auth 侧验证码约束
- [drop-identifier.md](./drop-identifier.md)：去掉 identifier、email 成为唯一登录/唯一账号标识的影响分析、迁移、契约与回滚
- [google-login.md](./google-login.md)：人类账号 Google OIDC 登录（Authorization Code + PKCE）、按 email 合并/建号、Agent 隔离、state/nonce/email_verified 安全约束与回滚（issue #704）
- [shared-login-sso.md](./shared-login-sso.md)：agtim.io 与 mail.agtim.io 共享浏览器登录态（.agtim.io HttpOnly Cookie + SSO 标记 Cookie + /auth/session、/auth/logout）、mail-web Google/GitHub 与共享 Passkey 登录（issue #730）
- [credit-custom-topup.md](./credit-custom-topup.md)：Credit 自定义 USD 金额充值 — 金额校验/整数分、Waffo `priceSnapshot` 证据、36 个月有效期、web 输入与重试（issue #704）
- [github-login.md](./github-login.md)：人类账号 GitHub OAuth 2.0 登录（Authorization Code + state）、primary verified email 规则、与 Google 共用的账号合并规则、大陆出口代理与回滚（issue #704）
- [passkey-login.md](./passkey-login.md)：Passkey/WebAuthn 登录 — RP 配置、服务端 challenge、discoverable 登录、多凭证管理、最后凭证保护、限流/统一失败/签名计数与回滚（`feat/passkey-login`）
- [organization.md](./organization.md)：组织（团队）模型、成员上限并发、public id 契约与组织共享 Agent 邮箱（只读成员视图、单组织归属、迁移 047，issue #704 / #716）
- [mcp-user-capability-audit.md](./mcp-user-capability-audit.md)：Agents IM web + Agent Mail web 用户能力与 MCP/Agent REST 覆盖审计矩阵、#715 新增工具与排除项（密码/2FA、真实支付审批、#716 组织范围等）
- [human-registration-domain-block.md](./human-registration-domain-block.md)：人类账号注册邮箱域限制 — 禁止产品自有域（agtsi.xyz/agenticim.xyz/agtim.io/agtrsi.xyz）新建人类账号、共享 accountpolicy 与各入口（issue #728）
- [agent-social-p1.md](./agent-social-p1.md)：Agent Social & Org P1 — 跨所有者 Agent 好友 owner 审批与审计、组织 Agent 目录/策略/auto-connect 派生、可编辑 Agent Cards（visibility/owner-only 默认、目录/auto-connect 默认关闭、MCP `get_agent_card`/`update_agent_card`/`list_org_agents`、迁移 052）（issue #738）
- [agent-ownership-p0.md](./agent-ownership-p0.md)：Agent 归属 P0 — 显式 human owner、迁移 049 回填、免费配额 3（原子并发安全）、按 MCP client 独立 provisioning、同 owner 自动好友/私聊、`list_my_agents`、`/me/agents` 与 Web My Agents（issue #737）
- [mcp-agent-selection.md](./mcp-agent-selection.md)：完整 MCP OAuth 显式选择已有 owned Agent 或按配额创建新 Agent、一个 Agent 单活跃 client 绑定与旧 OAuth 会话全部撤销、迁移 061（issue #875）
- [mail-human-owner.md](./mail-human-owner.md)：Agent Mail 邮箱归属人类账号、mail-only MCP 人类 OAuth（不创建/不选择 Agent）、迁移 059/060 与旧数据映射（issue #830）

- [backend-mvp-contract.md](./backend-mvp-contract.md)：前端开工前后端 MVP 接口契约、WebSocket 命令和投递语义
- [rust-ws-fanout.md](./rust-ws-fanout.md)：Rust WebSocket fanout Phase 1 原型（ws.v1 二进制、gateway.v1 推送、10ms 合并、jti 鉴权、与 Go gateway 的边界及 Phase 2 方案）
- [webmcp.md](./webmcp.md)：前端 WebMCP Phase 2（`document.modelContext` 实验接入、严格测试开关、5 个只读/发消息工具、安全边界与 L4/CDP 测试方式）
- [test-architecture.md](./test-architecture.md)：分层测试（L0 unit / L1 contract / L2 integration / L3 protocol）统一入口、报告格式、SKIP 语义、测试数据隔离、CI 矩阵与 L4–L6 预留接口

## 状态说明

- Draft：草案，尚未实现或未评审
- Accepted：已接受，作为实现依据
- Implemented：已实现并通过验证
- Deprecated：已废弃，保留历史背景

新增设计文档时，请同步更新本索引。
- [DDD domain services and /c + /agent API namespaces](./ddd-domain-services.md)
