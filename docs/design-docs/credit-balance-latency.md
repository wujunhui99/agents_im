# Credit 余额 / 明细首屏延迟排查（issue #704）

> 状态：已实施（credit 服务读路径 + web 首屏快照）
> 代码：`service/credit/internal/credit/{postgres.go,balance_cache.go}`、
> `web/src/features/credit/creditSnapshot.ts`、`web/src/components/CreditTopUpCard.tsx`、
> `web/src/pages/CreditLedgerPage.tsx`

## 1. 现象与约束

进入 Me 页时，Credit 卡片先显示「加载中…」，之后才出现余额；`/me/credit` 明细页
同样先 loading。目标：

- 进入 Me / 明细页 100ms 内出现一个可信的余额（有快照时用快照，冷启动用骨架）；
- 不牺牲 grant/spend 后的一致性；
- 不做长期不失效的缓存。

本次排查只读生产/UAT 的外部 HTTP 与本地可复现环境，**没有 SSH、没有部署、没有写
UAT 数据**。UAT 的 `GET /c/credit/balance` 没有可用测试账号 JWT，因此只能量到鉴权
失败的 401 往返；DB 与服务内部耗时在本地同构环境（同一份迁移 + 同一份二进制）实测。

## 2. 实测数据

### 2.1 UAT 外部往返（2026-12-06 12:29 CST，本机 → uat.agtim.xyz）

同一 keep-alive 连接，TLS 建连 432.6ms（跨境 RTT 主导）：

| 请求 | 耗时 | 说明 |
| --- | --- | --- |
| `GET /features` | 367.0 / 375.7 / 379.2 / 381.5 ms（4 次） | 纯 gateway 环境变量 handler，**无 DB** |
| `GET /c/credit/balance`（无 token） | 407.3 ms | 401；只经过 ingress + credit 鉴权中间件，未进 DB |
| 冷启动 `curl` `/features`（含 DNS+TLS） | 1533 ms（首次）/ 760-960ms（后续） | 首次连接成本 |

结论：外部单次请求 ≈ 370-400ms，几乎全是网络往返；`/features` 服务端没有可优化
空间。前端旧实现先 `/features` 再 `/c/credit/balance`，**串行 ≈ 770ms 起步**（冷 TLS
更高），这就是「加载中」的主要来源。

### 2.2 本地 credit 服务 + PostgreSQL（同一台 Mac，排除网络）

环境：PostgreSQL 16（Docker），迁移 `038_credit_service.sql`，credit 二进制本地
监听；客户端 keep-alive，本地回环。数据：无账户、1 个 permanent grant、200 个
expiring grant、到期 grant 各一组。

改造前（事务 + `FOR UPDATE` + 懒过期 + 再读）：

| 场景 | p50 | p95 | 备注 |
| --- | --- | --- | --- |
| 顺序读（300 次，混合账户） | 3.20 ms（服务端日志） | 15.4 ms | 每请求 BEGIN → SELECT FOR UPDATE →（必要时过期）→ 再 SELECT → COMMIT |
| 无账户 | 2.08 ms | 5.46 ms | 仍然是完整事务 |
| 200 grants 正常账户 | 2.37 ms | 4.84 ms | 与 grant 数量无关（`next_expiry_at` O(1) 门闩） |
| 到期首读 | 5.52 ms | — | 懒过期事务；第二次 2.33 ms |
| 同账户 16 并发 × 20 次 | 30.85 ms | 68.44 ms | 行锁把同账户读**串行化**，墙钟 723ms |

改造后（无锁单行读 + 2s 快照缓存）：

| 场景 | p50 | p95 | 备注 |
| --- | --- | --- | --- |
| 缓存命中 | 0.14-0.18 ms | 0.47 ms | 无 DB 往返 |
| 缓存未命中（无锁 SELECT） | 0.74 ms | 2.95 ms | 无 BEGIN/COMMIT、无行锁 |
| 同账户 16 并发 × 20 次 | 0.35 ms | 4.88 ms | 墙钟 54.7ms（前 723ms），无锁竞争 |

### 2.3 明细页 `GET /c/credit/ledger`

- 服务端 p50 **2.29ms**、p95 4.58ms，响应 5.7KB（20 条）；
- `EXPLAIN (ANALYZE)`：命中 `credit_ledger_account_created_idx`，执行 **0.45ms**，
  `Buffers: shared hit=5`；没有排序落盘、没有额外扫描；
- 无账户 1.7ms；
- 明细页**不请求 `/features`**（`grep fetchFeatureFlags` 只有 Credit 卡片调用）；
  页面本来就把 `balance` 与 `ledger` 两个请求并发发出。

结论：ledger 查询/分页不是瓶颈；明细页的「加载中」同样是一次 RTT + 没有首屏快照
+ 冷启动只有一行 loading 文案。

### 2.4 根因

1. **前端串行**：`CreditTopUpCard` 先等 `/features` 返回 `enabled`，再发
   `/c/credit/balance`，把两个**互不依赖**的请求排成 2 个 RTT；
2. **没有首屏快照**：即使数据在 1 个 RTT 后到达，首帧也只能渲染「加载中…」，
   没有任何可立即展示的上次值；
3. **服务端读路径过重（次要）**：`GET /c/credit/balance` 为了懒过期，把一次单行读
   包成事务 + `FOR UPDATE`，同账户并发读互相阻塞（16 并发 p50 30ms），并让
   Me/明细页两个并发读在同一行上排队；
4. **DB 本身不慢**：单行读 ~0.7ms、ledger 索引分页 0.45ms，均不是用户可感知的量级。

## 3. 优化

### 3.1 服务端：无锁读 + 2 秒余额快照

- `GET /c/credit/balance` 先做一次无事务、无锁的单行 `SELECT`；只有
  `next_expiry_at <= now()` 才升级为原来的锁 + 懒过期 + 重读事务。语义不变：
  - 单行 SELECT 是原子的 MVCC 快照；
  - 读不再阻塞写、读与读不再互相阻塞；
  - 写请求返回后的下一次读一定读到新值。
- 进程内快照缓存（`balance_cache.go`），键 `(owner_type, owner_id, currency)`：
  - TTL **2 秒**，且**不超过 `next_expiry_at`**（缓存永远不会盖住一次到期）；
  - grant / spend / revoke / force-expire 事务返回后删除缓存（提交或回滚都删，
    回滚只是多一次 miss）；
  - 读请求在 SELECT 前记录全局代数，写缓存前代数变了就丢弃，堵住「慢读把写前
    余额写回缓存」的竞态；
  - 4096 条上限，满了先清过期项再随机淘汰；缺失账户的零余额也缓存 2 秒。
- 明细页的 balance/ledger 读仍在同一事务里先懒过期（保证流水与余额一致），
  实测 <1ms，暂不改成无锁。

### 3.2 Web：并行 + 首屏快照 + 预取 + 骨架

- `CreditTopUpCard`：
  - `/features` 与 `/c/credit/balance` **并行**（`enabled === null` 时也发余额请求）；
  - 上一帧的 feature flag 与余额快照从 `localStorage` 同步读取，**首帧直接显示上次
    余额**，随后后台 revalidate；刷新失败时保留快照，不退回错误态；
  - 卡片行 `pointerenter` / `focus` 触发 `prefetchCredit`（余额 + 明细第一页，30s
    节流），与页面 mount 共享 in-flight Promise，不会重复请求。
- `CreditLedgerPage`：
  - 余额与明细第一页都用快照做初始 state，首帧即可渲染；
  - 冷启动时渲染 3 行 **skeleton**（`.credit-ledger-skeleton-row`），不再是单行
    「加载中」，刷新失败也不会清掉已渲染内容；
  - 两个请求本来就并行，保持不变。
- `/features` 结果缓存 12 小时（只用于首帧判断是否渲染卡片；每次 mount 仍会 revalidate）。

### 3.3 冷启动 loading 必须有终态（2026-12-06 补丁）

线上 UAT 出现「首次进入 Me 页 Credit 一直显示加载中」：冷启动（无 feature flag
缓存、无余额快照）时 `enabled === null`，余额请求先发出；`/features` 先返回
`true` 触发 React effect cleanup（旧请求的 `cancelled = true`），新 effect 又被
`requestedFor.current === user_id` 提前 return，不再发请求，于是旧请求即使成功
返回也被丢弃，`balanceState` 永远停在 `loading`。管理员账号有缓存 flag/快照，
`enabled` 首帧就是 `true`，所以不复现；新 Google 账号（如 UAT `wubuntu`）冷启动
必现。

补丁：

- 去掉 `requestedFor` 守卫，改为 request sequence：flag 变化、重试、切换账号都会
  重新 attach 或重新发请求；旧响应按 seq 丢弃，不会再出现「请求被取消且没人接
  管」的中间态。
- `loadCreditBalance` / `loadCreditLedger` 增加 **9s** 超时并 `AbortController`
  abort 底层 fetch；超时 reject `CreditRequestTimeoutError`。
- Me 卡片增加 **10s** loading watchdog（第二道保险）和错误态「重试」按钮；
  `/me/credit` 明细页余额错误也提供重试。
- 保留首帧快照：有快照时后台刷新失败仍显示旧值；无快照时失败显示错误 + 重试，
  账户不存在返回 0 也按正常 `ready` 渲染为「0 积分」。

回归测试：`web/src/components/CreditTopUpCard.test.tsx`、
`web/src/features/credit/creditSnapshot.test.ts`、`web/src/pages/CreditLedgerPage.test.tsx`
覆盖 flag/balance 竞态、pending、timeout、500 + retry、无 snapshot、已有 snapshot、
零余额。

### 3.4 预期时间线

| 场景 | 改造前 | 改造后 |
| --- | --- | --- |
| 再次进入 Me（有快照） | ~770ms 后出数 | 首帧（<100ms）出上次余额，~370ms 后静默更新 |
| 首次进入 Me（冷缓存） | ~770ms + DB | ~370-400ms（两个请求并行，取较慢者）+ DB |
| 再次进入明细页（有快照） | ~400ms loading | 首帧出快照，后台 revalidate |
| 首次进入明细页 | ~400ms 单行 loading | 立即 skeleton，~400ms 出数 |
| hover Credit 行后点击明细 | 页面 mount 才发请求 | 预取已发出（或已完成），通常直接命中 |

（UAT 单 RTT ≈ 370-400ms；<100ms 指的是有快照时的首帧渲染，冷启动受物理 RTT 限制。）

## 4. 为什么不用 Redis / ETag

- **Redis**：缓存的是一次主键单行读（本地实测 0.7ms），跨网络访问 Redis 的往返
  通常不低于它，还会引入新的失效通道（多副本必须 pub/sub 或短 TTL），与
  `docs/design-docs/credit-service.md` 中「credit 只依赖 PostgreSQL」的约束冲突。
  当前 `replicas: 1`，进程缓存已足够；将来多副本常驻再评估
  `credit:balance:{env}:{owner_type}:{owner_id}:{currency}` + `DEL`/pub-sub。
- **HTTP ETag / 304**：仍需一个 RTT，解决不了「首帧没有东西可画」；余额又是
  强个性化、写后需立即变化的资源，收益只有带宽。前端快照 + 并行已经覆盖目标。
- **把余额写进 profile**：需要用户服务与 credit 双写/一致性协议，收益与进程缓存
  相同却扩大故障面，不做。

## 5. 风险

1. **余额短暂过期（客户端）**：快照最多 30 分钟，仅用于首帧，随即 revalidate；
   支付回跳会整页刷新并写入新快照。
2. **余额短暂过期（服务端）**：同进程写后立即可见；跨 Pod、或绕过 credit 进程
   直接改库时最多旧 2 秒；`next_expiry_at` 会把缓存提前截断，不会返回已过期额度。
3. **滚动更新期间两个 Pod**：最坏 2 秒不一致，可用性不受影响。
4. **支付后延迟**：支付 webhook 调 `/admin/credit/grant` 走 credit 进程，写后
   缓存立即失效；用户回跳刷新页面即可看到新余额。若 webhook 失败，余额本就不会
   增加（与缓存无关）。
5. **localStorage 不可用**（隐私模式/配额满）：快照读写静默失败，退回 loading +
   网络请求路径；请求仍有 9s 超时和错误 + 重试，不会永久 loading。
6. **时钟回拨**：客户端拒绝未来时间戳的快照；服务端缓存用进程时钟，与 DB 的
   `now()` 偏差会体现在 2 秒窗口内，可接受。

## 6. 复现与验收

```bash
# 服务端（本地 PostgreSQL；先 apply 038，再建一个 search_path 含 credit 的 role）
DATABASE_URL='postgres://...' go test -tags integration ./service/credit/internal/credit/ -count=1

go test ./service/credit/...
npm --prefix web run test:run
npm --prefix web run lint
npm --prefix web run build
bash scripts/verify-static.sh
```

本地复现注意：`service/credit` 的 SQL 使用不带 `credit.` 前缀的表名，本地 role 需要
`search_path` 包含 `credit`，否则 `/admin/credit/*` 与 `/c/credit/balance` 会返回
500（`relation "credit_account" does not exist`）。生产 Deployment 现在显式设置
`CREDIT_SCHEMA=credit`；UAT 仍由 `CREDIT_DATABASE_URL` 的 role（`search_path=uat_credit`）
提供 schema。集成测试通过 `NewPostgresStore(..., "credit")` 显式指定 schema。
