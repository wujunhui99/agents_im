# MCP OAuth 显式选择 Agent 与单在线会话（issue #875）

> 状态：Implemented（2027-01-02，issue #875）
> 范围：`service/auth`（HTTP OAuth authorize/store）、`db/migrations/061_agent_single_active_client.sql`、相关 OAuth 测试与文档。
> 关联：[agent-identity-and-mcp.md](agent-identity-and-mcp.md)、[mcp-human-consent.md](mcp-human-consent.md)、[agent-ownership-p0.md](agent-ownership-p0.md)、[mail-human-owner.md](mail-human-owner.md)。

## 结果

- 人类注册/创建仍然**只创建人类账号**，不创建任何 Agent。
- 完整 MCP（`agtim.io/mcp`）OAuth 授权页不再按 MCP client 自动创建/复用 owned Agent。登录人类在页面上**显式选择**自己名下的 Agent（单选），或选择“创建一个新 Agent”。
- 新建 Agent 只在 owner 配额未满时发生，并与授权码/consent 在同一个事务中落库；配额已满时创建选项禁用，POST 返回稳定的 `AGENT_QUOTA_EXCEEDED`。
- 一个 Agent 同时只允许一个有效 OAuth 登录会话：授权某个 Agent 时，撤销该 Agent 之前全部 OAuth access token、refresh token 和未兑换 authorization code，并把该 Agent 的当前活跃 client 绑定替换成本次发起授权的 client。
- 旧 client 绑定失效：如果某个 client 之前绑定的是另一个 Agent，而这次人类把该 client 改绑到所选 Agent，被换下的 Agent 的会话也会被终止。

## 非目标

- mail-only（`mail.agtim.io/mcp`）仍是人类账号直接 OAuth，不展示/创建/选择 Agent。
- 独立注册 Agent 的 `client_credentials`、邮箱注册/登录/验证行为不变。
- 不做跨 owner 的 Agent 授权或共享。

## 授权页面与表单

`GET /c/auth/oauth/authorize`（DCR / CIMD 完整 MCP）：

- 只查询当前人类 `agent_owners` 下的 owned Agent（`ListOwnedAgents`），按 owner 创建时间排序；
- 每个已拥有 Agent 渲染一个 radio（`name=agent_id`，值为 `agt_...`）；
- 同时渲染“创建一个新 Agent”radio（值为 `__new__`）；配额已满时该 radio 禁用并显示
  `AGENT_QUOTA_EXCEEDED`，已暂停的 Agent 选项禁用并显示 `AGENT_SUSPENDED`；
- 页面展示 `已拥有 used/limit`，且**不根据旧 client 绑定预选**任何 Agent。

`POST /c/auth/oauth/authorize`：

- DCR / CIMD 必须提交 `agent_id`；缺失或格式非法 → 400 HTML 错误页，不创建、不撤销；
- `__new__` → 事务内检查 owner 配额并创建新 owned Agent（空邮箱，不启用 Agent 密码登录）；
- `agt_...` → 事务内校验该 Agent 确实由当前人类拥有；其他人的 Agent 返回 `ErrAgentNotOwned`，不会泄露/撤销；
- 已暂停的 Agent → `access_denied&error_description=AGENT_SUSPENDED`；
- source=agent 的旧预置 client 保留其 `oauth_clients.account_id` 全局绑定，不出现选择器。

## 单事务：授权 + 会话转移

`EnsureAgentAndSaveGrant` 在同一个 PostgreSQL 事务中完成：

1. 锁 `oauth_clients` 行；DCR/CIMD 再锁当前人类 owner 行（串行化同一 owner 的配额检查/选择/转移）。
2. 解析或创建议题 Agent：
   - 显式选中 → 通过 `agent_owners` 校验归属；
   - `__new__` → 在 owner 锁内重新统计 owned 数、读取有效付费席位并检查配额，然后写
     `accounts` / `profiles` / `agent_profiles` / `agent_owners`；
   - source=agent → 保留原全局/同邮箱回退绑定。
3. 检查 Agent 是否被 suspend（失败时直接返回，不撤销现有会话）。
4. 查询该 client 现有绑定，确定被换下的旧 Agent（若有）；按固定顺序锁受影响 Agent 的 accounts 行。
5. 对被换下的旧 Agent 与本次选中的 Agent 执行 `clearAgentOAuthSession`：
   - 先 `SELECT ... FOR UPDATE` 锁当前活跃 refresh token 行和未使用授权码行；
   - 撤销该 Agent 全部 access/refresh token（`oauth_tokens.revoked_at = now`）；
   - 将未兑换授权码标记为已用（`oauth_authorization_codes.used_at = now`，立即无法兑换）；
   - 删除该 Agent 的全部 `agent_client_bindings` 与 `oauth_consents`。
6. 写入本次 `agent_client_bindings(owner, client, agent)`、新授权码和 consent。

锁顺序保证并发的 refresh 轮换 / authorization_code 兑换不会在撤销之后提交新 token：
锁住活跃 refresh/code 行后再执行撤销 UPDATE；已在途的操作要么先提交并被后续 UPDATE 撤销，要么在撤销提交后因行状态变化失败（返回 `invalid_grant`）。

`db/migrations/061_agent_single_active_client.sql`：

- 对历史多绑定按 `(created_at, client_id, owner)` 保留每个 Agent 最新一条，淘汰旧绑定并撤销旧
  client 的 token/code、清理旧 consent；
- 新建唯一索引 `agent_client_bindings_agent_uniq (agent_account_id)`，由数据库保证同一 Agent 最多一个活跃 client 绑定；
- 迁移可重复执行；回滚应用代码前如需运行旧代码，先 `drop index if exists agent_client_bindings_agent_uniq`。

## 令牌撤销可见性说明

- refresh token 与未兑换 authorization_code 在 token 端点直接读库判断，授权转移后立即失败；
- access token 行已在数据库标记撤销。MCP gateway 通过现有撤销查询校验 access token，并受进程内
  `TokenCache.TTLMillis`（生产默认 30s）缓存影响，最迟在缓存 TTL 后拒绝旧 access token。该缓存是既有可用性取舍，本次不修改。

## 验证

- 单元（`go test ./service/auth/internal/http/server`）：页面显式选择、缺失/非法/跨 owner 选择、配额与并发创建、旧绑定/旧 token/旧 code 撤销、旧 refresh 续期失败、mail-only 不触达 Agent 列表/配额/授权存储。
- 集成（`go test -tags=integration ./service/auth/internal/http/store ./db`）：真实 PostgreSQL 上的显式选择/新建、并发配额、跨 owner、旧会话撤销、唯一索引迁移幂等。
- 生产：部署后通过真实 OAuth 授权页/接口验证，并运行部署后子代理测试。
