# 预付积分（Credit）服务设计

> Issue: #704 · 状态：P1 已实现（独立服务） · 迁移：`038_credit_service.sql` ·
> 目录：`service/credit` · 端口：`:8092`

本期引入一个**独立的预付积分 microservice**，只做代码、迁移、测试与文档；
不部署、不接前端。它解决的是「Admin 给用户/Agent/组织发有有效期的额度，消费时
按最早到期优先扣减」的问题。

**它不是授信、不是账期、不是后付费账单。** 没有负数余额、没有月结、没有信用额度
审批流；账户余额全部来自已经发放的 grant。

核心约束：

1. **预付**：先有 grant 才有 available；消费不能把 available 扣成负数。
2. **两类 grant，同一张表**：
   - `expiring`：有有效期（默认 28 天），过期后未用额度作废；
   - `permanent`：`expires_at = NULL`，永不过期。
3. **没有定时任务**：不启动 ticker/cron。任何读/写账户的请求先在同一事务内做懒
   过期；`next_expiry_at` 让快路径保持 O(1)，且只由 expiring grant 计算。
4. **FEFO + 永久最后**：先扣最早到期的 expiring grant；expiring 扣完后再扣
   permanent grant；同一优先级内按 `expires_at, created_at, grant_id` 升序。
5. **实时余额 + 独立流水**：`credit_account` 是实时字段（含 permanent/expiring
   两个快照桶），`credit_ledger` 是不可变流水；余额每次变动都写流水。
6. **幂等**：流水唯一键 + 业务幂等键；重复请求返回原结果，不重复扣减。

---

## 1. 总体形态

```
service/credit/
  main.go                          # go-zero rest server，默认 :8092
  etc/credit.yaml                  # 本地配置
  internal/config/                 # RestConf + DataSource + Auth/Admin/Internal
  internal/svc/                    # 进程级依赖装配
  internal/credit/
    amount.go                      # decimal 字符串校验/归一化（无 float）
    cursor.go                      # ledger keyset cursor 编解码
    errors.go                      # insufficient_credit / inconsistent
    service.go                     # 入参校验 + Store 接口
    postgres.go                    # PostgreSQL 事务、懒过期、FEFO、对账
    types.go                       # 领域 DTO
  internal/handler/
    auth.go                        # X-Admin-Token / JWT / X-Internal-Token
    handler.go                     # 路由、请求解析、owner 鉴权
    response.go                    # 统一 envelope + 错误映射
  internal/.../*_test.go           # 单元测试
  internal/credit/*_integration_test.go  # 真实 PostgreSQL 集成测试
```

- **HTTP**：go-zero `rest.Server`，端口 8092，hostNetwork（与现有服务一致）。
- **存储**：与其它服务同一个 PostgreSQL；表在独立 schema `credit`，SQL 使用不带
  schema 前缀的表名。生产 Deployment 通过 `CREDIT_SCHEMA=credit`（配置项 `Schema`）
  设置连接的 `search_path`；留空时沿用数据库角色的默认 `search_path`（UAT 角色
  `credit_uat` 为 `uat_credit`）。
- **日志**：5xx 请求日志会在写日志前整行脱敏 `Authorization`、`Cookie`、
  `Set-Cookie`、`X-Admin-Token`、`X-Internal-Token`、`X-Api-Key` 请求头，再由共享
  redacting logger 处理其余凭据字段。
- **中间件**：只依赖 PostgreSQL。没有 Redis、Kafka、定时任务、outbox。读路径有一个
  进程内、TTL 2 秒的余额快照缓存（见 §3.5），它不是独立中间件，也不做跨实例共享。
- **金额**：所有 API 入参/出参都是 decimal 字符串；服务内校验后交给 PostgreSQL
  `numeric(20,4)` 运算，Go 代码不做 float 运算。

---

## 2. 数据模型

迁移 `db/migrations/038_credit_service.sql`。文件头有完整的幂等/回滚说明。

### 2.1 credit.credit_account

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `account_id` | `text` PK | `crd_<22 base62>`（`pkg/publicid`） |
| `owner_type` | `text` | `user` / `agent` / `org` |
| `owner_id` | `text` | 对外公共 id：`hum_` / `agt_` / `org_` |
| `currency` | `char(3)` | 3 位大写，默认 `USD` |
| `total_amount` | `numeric(20,4)` | 当前总量 |
| `available_amount` | `numeric(20,4)` | 可消费总额 |
| `permanent_available` | `numeric(20,4)` | 可消费中的永久积分快照 |
| `expiring_available` | `numeric(20,4)` | 可消费中的有时效积分快照 |
| `frozen_amount` | `numeric(20,4)` | 预留（本期恒 0） |
| `used_amount` | `numeric(20,4)` | 已消费 |
| `version` | `bigint` | 每次余额变动 +1 |
| `next_expiry_at` | `timestamptz null` | 最早 active grant 的 `expires_at`；懒过期 O(1) 门闩 |
| `created_at` / `updated_at` | `timestamptz` | |

约束：

- `unique (owner_type, owner_id, currency)`：一个 owner 一种币种一个账户。
- `check (available_amount >= 0)`。
- `check (total_amount = available_amount + frozen_amount + used_amount)`：**余额不变式**。
- `check (available_amount = permanent_available + expiring_available)`：**拆分不变式**。
- owner_type 与 owner_id 前缀必须匹配（`user`↔`hum_`、`agent`↔`agt_`、`org`↔`org_`）。

### 2.2 credit.credit_grant

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `grant_id` | `text` PK | `grt_<22 base62>` |
| `account_id` | `text` FK → account，on delete cascade | |
| `source_type` | `text` | `admin_grant` / `refund` / `promo` |
| `source_biz_id` | `text` | admin 幂等键（或未来的 refund/promo 业务键） |
| `grant_kind` | `text` | `expiring` / `permanent`，默认 `expiring` |
| `initial_amount` | `numeric(20,4)` | 发放总额 |
| `available_amount` | `numeric(20,4)` | 未用 |
| `used_amount` | `numeric(20,4)` | 已消费 |
| `expired_amount` | `numeric(20,4)` | 已过期 |
| `frozen_amount` | `numeric(20,4)` | 预留（本期恒 0） |
| `expires_at` | `timestamptz null` | expiring 的到期时间；permanent 为 NULL |
| `status` | `text` | `active` / `exhausted` / `expired` / `revoked` |
| `operator_id` / `reason` | `text` | 审计 |
| `created_at` | `timestamptz` | |

约束：

- `check (available_amount >= 0)`、各桶非负。
- `check (available + used + expired + frozen <= initial)`。
- `check ((grant_kind='permanent' and expires_at is null) or (grant_kind='expiring' and expires_at is not null))`。
- 部分索引 `(account_id, expires_at, created_at, grant_id) where status='active'`：
  FEFO 主索引；`expires_at ASC` 默认 NULLS LAST，permanent 自然排在 expiring 后。
- 部分索引 `(account_id, expires_at, created_at, grant_id) where status in ('active','exhausted') and grant_kind='expiring'`：
  懒过期扫描；permanent 永不进入。
- 唯一索引 `(account_id, source_type, source_biz_id) where source_biz_id <> ''`：
  发放幂等的数据库兜底。

### 2.3 credit.credit_ledger

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `tx_id` | `text` PK | `ctx_<22 base62>` |
| `account_id` | `text` FK → account，on delete cascade | |
| `grant_id` | `text` FK → grant，nullable | |
| `biz_type` | `text` | `grant` / `revoke` / `expire`；spend 用调用方业务类型（如 `mcp_call`） |
| `biz_id` | `text` | 业务幂等键 |
| `direction` | `smallint` | `1` 增加 / `-1` 减少 |
| `amount` | `numeric(20,4)` | > 0 |
| `balance_after` | `numeric(20,4)` | 本行之后账户 `total_amount` |
| `available_after` | `numeric(20,4)` | 本行之后账户 `available_amount` |
| `operator_id` / `reason` | `text` | 审计 |
| `created_at` | `timestamptz` | |

约束/索引：

- `unique (biz_type, biz_id, grant_id)`：流水幂等键。
- `check (direction in (1,-1))`、`check (amount > 0)`、余额非负。
- `(account_id, created_at desc, tx_id desc)`：流水分页。

> **`total_amount` 的语义**：`total = available + frozen + used`。发放增加 total；
> 消费只在 available/used 之间搬移（total 不变）；**过期和回收会让额度离开系统，
> 因此同时减少 available 和 total**。这与「过期时 total 不变」的直觉不同，但只有
> 这样才满足数据库 CHECK 和验收要求的余额不变式；`used` 始终只表示真实消费。

---

## 3. 懒过期（核心）

### 3.1 为什么不用定时任务

定时任务会带来：部署时的 ticker 生命周期、多副本重复执行、时钟漂移、故障期间
漏过期等问题。预付额度的过期只影响「下一次访问该账户」的结果，因此放在请求路径
内、和业务操作同一个事务里做，语义更简单，也不需要额外中间件。

### 3.2 O(1) 门闩：next_expiry_at

`credit_account.next_expiry_at` 维护为「当前所有 `status='active'` 且
`grant_kind='expiring'` 的 grant 的最小 `expires_at`」；permanent 不参与：

- 发放 grant 时：
  `next_expiry_at = least(coalesce(next_expiry_at, expires_at), expires_at)`；
- 过期处理完（懒过期 / Admin 强制过期）后：
  `next_expiry_at = (select min(expires_at) from credit_grant where account_id=... and status='active' and grant_kind='expiring')`；
- 回收（revoke）可能把最早 grant 变成 `revoked`，因此 revoke 后也重算一次。

写入口先锁账户行，读到的 `next_expiry_at` 与 `now()` 比较；读入口先做一次**无锁
单行 SELECT**（`GET /c/credit/balance`），只有门闩到期时才升级为锁事务：

```
if next_expiry_at is not null and next_expiry_at <= now():
    进入过期事务（锁 grant、逐笔过期、重算 next_expiry_at）
else:
    直接执行正常逻辑        # 不扫 grant，O(1)
```

写路径的账户行锁承担「同一账户串行化」的职责：并发写不会同时进入过期分支。读路径
不再对账户行加 `FOR UPDATE`：单行 SELECT 本身就是一致的 MVCC 快照，读与读之间不再
互相阻塞，读也不会挡住写。代价是「与写并发的读」可能看到写提交前的一瞬间余额，
这与任何 read-committed 读一致；写请求返回后的下一次读一定能看到新值。

### 3.3 过期事务

对每个到期 grant（`grant_kind='expiring' and status in ('active','exhausted') and expires_at <= now()`）：

1. `available_amount -> expired_amount`（grant）；
2. `account.available_amount -= amount`、`account.total_amount -= amount`；
3. 写 `credit_ledger(biz_type='expire', biz_id=grant_id, direction=-1, amount)`；
4. `grant.status = 'expired'`；
5. 处理完后重算 `account.next_expiry_at`。

`available_amount = 0` 的 grant 只改状态、不写 0 金额流水（流水 `amount > 0`）。
同一 grant 只会过期一次：过期后状态不再满足条件，且 `(biz_type,biz_id,grant_id)`
唯一键是兜底。

### 3.4 读接口也触发

`GET /c/credit/balance` 和 `GET /c/credit/ledger` 读到已到期额度时会先懒过期，再返回
数据。这是本设计的刻意选择：读到的余额必须已经是「扣掉已到期额度」的真实可用余额。

- `GET /c/credit/balance`：先读 `credit_account` 单行（无事务、无锁），
  `next_expiry_at` 到期时才进入锁事务做懒过期；
- `GET /c/credit/ledger`：分页查询前需要保证账户与流水一致，仍走锁事务（一次
  `FOR UPDATE` + 一次索引分页查询，实测 < 1ms）。

permanent grant 永远不会被过期扫描命中；`next_expiry_at = NULL` 表示该账户没有
任何待过期的 expiring grant（可能仍有 permanent 余额）。

### 3.5 余额快照缓存（读路径）

`GET /c/credit/balance` 的结果在进程内缓存，键为
`(owner_type, owner_id, currency)`，用于折叠同一账户的突发读（Me 页 mount、多个
tab、明细页同时读余额）：

| 项 | 取值 | 说明 |
| --- | --- | --- |
| 位置 | 进程内 `map`（`balance_cache.go`） | 不引入 Redis；单行主键读比一次 Redis 网络往返更便宜 |
| TTL | 2 秒 | 只折叠突发；跨 Pod 的过期窗口上界 |
| 额外上限 | `next_expiry_at` | 缓存的余额绝不越过懒过期门闩；到期即 miss，走过期事务 |
| 失效 | 写事务返回后删除 + 全局代数校验 | grant/spend/revoke/force-expire 提交或回滚后都删；读请求在 SELECT 前记录代数，写入缓存前代数变了就放弃，避免「慢读把写前余额又写回缓存」 |
| 容量 | 4096 条 | 满了先清过期项，再随机淘汰一条；淘汰只造成 miss |
| 缺失账户 | 缓存 2 秒的零余额 | 第一次 grant 会立即失效；跨 Pod 最多 2 秒 |

跨实例一致性：当前 credit 是 `replicas: 1`（滚动更新时短暂 2 个 Pod）。写请求总是
经过 credit 进程，因此同进程内的「写后读」是强一致的；另一个 Pod 的缓存最多旧
2 秒，且受 `next_expiry_at` 约束。若将来多副本常驻且要求跨实例强一致，再引入 Redis
（键 `credit:balance:{env}:{owner_type}:{owner_id}:{currency}`，TTL ≤ 2s，写后
`DEL` + pub/sub 失效）；当前不引入，避免为一个主键读增加一条跨网络依赖。

直接改库（手工 SQL、迁移脚本）不会通知进程缓存，最多 2 秒后生效；这是缓存唯一的
「看不见的写」来源，已在 §13 风险中记录。实测数据与前端首屏方案见
`docs/design-docs/credit-balance-latency.md`。

---

## 4. FEFO 扣减

消费（spend）与回收（revoke）都按「最早到期的 expiring 优先，permanent 最后」：

```sql
order by expires_at asc nulls last, created_at, grant_id
```

PostgreSQL 的 `ASC` 默认就是 `NULLS LAST`，所以 permanent（`expires_at IS NULL`）
自然排在所有 expiring 之后；同一优先级内按 `created_at, grant_id` 稳定排序。

实现上使用一个带窗口函数的 SQL：先按顺序计算每笔 grant 的 `prior`（前面所有
available 之和），再算 `deduct = least(available, greatest(need - prior, 0))`，
最后一条 `UPDATE ... FROM` 完成扣减并返回每笔的 `deduct`、余额快照。

- **spend**：`available -= deduct`、`used += deduct`、扣到 0 时 `status='exhausted'`；
- **revoke**：`available -= deduct`、扣到 0 时 `status='revoked'`（`used` 不变）；
- 账户层：spend 只 `available -= amount, used += amount`；revoke 还要 `total -= amount`；
- 拆分快照：扣减先吃 `expiring_available`，不足部分再吃 `permanent_available`
  （SQL 用 `least`/`greatest` 基于扣减前的快照计算，保持
  `available = permanent_available + expiring_available`）；
- 如果请求金额超过 `available`，返回 `409 INSUFFICIENT_CREDIT`；不会产生负 grant。

一个 spend 可能跨多笔 grant，因此可能写多条 ledger；这些行的 `balance_after` /
`available_after` 是按 FEFO 顺序逐行递减的快照。

---

## 5. 幂等

| 操作 | 业务键 | 存储位置 |
| --- | --- | --- |
| Admin grant | `idempotency_key`（必填） | `grant.source_biz_id` + `ledger(biz_type='grant', biz_id=key)` |
| Admin revoke | `idempotency_key`（必填） | `ledger(biz_type='revoke', biz_id=key)` |
| Admin expire（强制） | `idempotency_key`（必填） | `ledger(biz_type='expire', biz_id='force:'+key)` |
| Spend | `(biz_type, biz_id)` | `ledger(biz_type=biz_type, biz_id=biz_id)` |

流程：

1. 锁账户行（同一账户的写操作串行）；
2. 懒过期（如果有）；
3. 按业务键查已有流水；命中则返回原始结果（`replayed=true`），不再扣减；
4. 未命中才执行扣减并写流水。

- 流水唯一键 `(biz_type, biz_id, grant_id)` 是数据库兜底；即使应用层判断漏掉，
  重复写也会被拒绝并回滚。
- **重复键返回原结果**：余额快照从原始流水重建；后续发生的其它操作不会改变
  幂等重放返回的历史快照。响应中的 `version`/`updated_at` 是当前账户元数据。
- 同一个 key 传不同金额不会报错，而是按幂等语义返回第一次的结果。调用方应保证
  一个 key 只对应一个业务意图。
- spend 的 `biz_type` 不能使用保留值 `grant` / `revoke` / `expire`，避免和生命周期
  流水冲突。

---

## 6. 并发与隔离

- PostgreSQL 默认 `READ COMMITTED`。
- **每个账户的入口都先 `SELECT ... FROM credit_account WHERE ... FOR UPDATE`**：
  同一账户的 grant/revoke/spend/expire/balance/ledger 串行化。
- 过期/扣减随后用 `FOR UPDATE` 锁 grant，顺序统一为 `(expires_at, created_at, grant_id)`，
  避免不同事务以相反顺序锁 grant 造成死锁。
- 并发消费同一账户不会超扣：第二个事务在账户行锁上等待，拿到锁后看到最新
  `available`，不足直接返回 `INSUFFICIENT_CREDIT`。
- 并发同 key 幂等请求：第一个事务写流水并提交；第二个事务拿锁后命中流水，返回
  `replayed=true`，不会重复扣减。
- 新建账户用 `insert ... on conflict do nothing` + 再锁读，两个并发 grant 不会
  创建两个账户。

### 锁顺序

```
account row
  -> expiring grants (FOR UPDATE, ordered)
  -> FEFO grants (UPDATE ... FROM ordered CTE)
  -> account update
  -> ledger insert
```

---

## 7. Admin 强制过期与对账

### 7.1 POST /admin/credit/expire

按 `owner_type/owner_id/currency`，可选 `grant_id`：

- 不传 `grant_id`：立即过期该账户所有还有 available 的 **expiring** grant；
- 传 `grant_id`：只过期这一笔（必须属于该账户且是 expiring；permanent 返回 4xx）；
- permanent grant 永不进入过期逻辑；
- 与懒过期共用 `expireGrantNow`：grant 的 available→expired、账户 available/total
  减少、写 `expire` 流水、重算 `next_expiry_at`；
- `idempotency_key` 必填；流水 `biz_id = 'force:' + key`，重复请求返回原结果；
- 账户不存在、grant 不存在 → 404。

### 7.2 POST /admin/credit/reconcile

只读对账，非热路径：

- 按 ledger 重算账户：`total = 发放 - 回收 - 过期`，`available = 所有 direction 之和`，
  `used = 非生命周期类型的 direction=-1 金额之和`；
- 与 `credit_account` 逐字段比较，返回 `differences`（account - ledger）；账户响应
  同时带 `permanent_available` / `expiring_available` 快照（DB CHECK 保证其和等于
  `available_amount`）；
- `consistent=false` 表示有差异；**不自动修正**，只报告；
- 不触发懒过期（保持只读），因此可能显示「账户还有 available、ledger 也一致」，
  即使有 grant 已到期但尚未被任何请求触发过期。这是预期行为。

---

## 8. API

所有金额都是 decimal 字符串（例如 `"100.0000"`），不使用 JSON number。响应统一为：

```json
{ "code": "OK", "message": "ok", "data": { ... } }
```

### 8.1 POST /admin/credit/grant

鉴权：`X-Admin-Token: <shared secret>`。

```json
{
  "owner_type": "user",
  "owner_id": "hum_...",
  "amount": "100",
  "grant_kind": "expiring",
  "expires_in_days": 28,
  "currency": "USD",
  "reason": "welcome",
  "idempotency_key": "grant-2026-12-05-001"
}
```

- `grant_kind` 省略 = `expiring`；可选 `expiring` / `permanent`；
- expiring：`expires_in_days` 省略/0 = 28，范围 1..3650；
- permanent：`expires_in_days` 忽略；
- `currency` 省略 = USD；
- account 不存在则创建；
- 响应：`{ account, grant, replayed }`。

### 8.2 POST /admin/credit/revoke

鉴权同上。FEFO 扣减 available；金额超过 available 返回 409。

```json
{
  "owner_type": "user",
  "owner_id": "hum_...",
  "amount": "50",
  "currency": "USD",
  "reason": "abuse",
  "idempotency_key": "revoke-2026-12-05-001"
}
```

响应：`{ account, revoked, allocations, replayed }`。

### 8.3 POST /admin/credit/expire

鉴权同上。强制过期。

```json
{
  "owner_type": "user",
  "owner_id": "hum_...",
  "currency": "USD",
  "grant_id": "grt_...",
  "reason": "policy violation",
  "idempotency_key": "expire-2026-12-05-001"
}
```

`grant_id` 可省略。响应：`{ account, expired, allocations, replayed }`。

### 8.4 POST /admin/credit/reconcile

鉴权同上。只读对账。

```json
{ "owner_type": "user", "owner_id": "hum_...", "currency": "USD" }
```

响应：

```json
{
  "account": { "...": "..." },
  "ledger": { "total": "8.0000", "available": "5.0000", "frozen": "0.0000", "used": "3.0000" },
  "differences": { "total": "0.0000", "available": "0.0000", "frozen": "0.0000", "used": "0.0000" },
  "entries": 3,
  "consistent": true
}
```

### 8.5 POST /c/credit/spend

鉴权：Agent/人类 JWT，或 `X-Internal-Token`（服务间）。

```json
{
  "owner_type": "agent",
  "owner_id": "agt_...",
  "amount": "1",
  "currency": "USD",
  "biz_type": "mcp_call",
  "biz_id": "call-...",
  "reason": "tool invocation"
}
```

- JWT 调用方只能操作自己的 owner（human→`user`、agent→`agent`）；org 账户只能由
  internal token 操作；
- 不足返回 `409 INSUFFICIENT_CREDIT`；
- 响应：`{ account, spent, allocations, replayed }`。

### 8.6 GET /c/credit/balance

```
GET /c/credit/balance?owner_type=user&owner_id=hum_...&currency=USD
```

鉴权/owner 规则同 spend。先懒过期，再返回：

```json
{
  "account": {
    "account_id": "crd_...",
    "owner_type": "user",
    "owner_id": "hum_...",
    "currency": "USD",
    "total_amount": "100.0000",
    "available_amount": "100.0000",
    "permanent_available": "20.0000",
    "expiring_available": "80.0000",
    "frozen_amount": "0.0000",
    "used_amount": "0.0000",
    "version": 2,
    "updated_at": "2026-12-05T00:00:00Z",
    "next_expiry_at": "2026-12-12T00:00:00Z"
  }
}
```

永久积分账户的 `next_expiry_at` 为 `null`。账户不存在时返回全 0
（`account_id` 为空，permanent/expiring 也为 0），**不会创建账户**。

### 8.7 GET /c/credit/ledger

```
GET /c/credit/ledger?owner_type=user&owner_id=hum_...&currency=USD&limit=50&cursor=...
```

- `limit` 默认 50，最大 200；
- `cursor` 是不透明 base64url keyset（`created_at`, `tx_id`），由上一页
  `next_cursor` 返回；
- 先懒过期，再按 `created_at desc, tx_id desc` 返回；

响应：`{ items: [...], next_cursor?: "..." }`。

### 8.8 GET /healthz

公开；检查数据库连通性，返回 `{"status":"ok"}` 或 503。

---

## 9. 鉴权

### 9.1 Admin：共享 secret

独立服务不依赖 admin，因此没有直接复用 api-gateway 的「JWT + admin role」
链路，而是按任务允许的 fallback：

- `X-Admin-Token` 与服务端 `Admin.Token` 做 SHA-256 后的 constant-time 比较；
- 未配置 token 时 admin 入口 fail-closed（503）；
- 审计操作人取 `X-Operator-Id`，缺省 `admin`；
- **`/admin/credit/*` 不暴露在公网 ingress**；只允许内网/管理后台携带 secret 调用。
  后续 Admin UI 应经 api-gateway 的 admin JWT 鉴权后再由服务端注入该 token。

### 9.2 业务：现有 JWT / internal token

- Bearer JWT 使用 `pkg/gateway/auth` 和与 auth 相同的 `Auth.AccessSecret`
  验签 + 过期校验；通过后把 claims 注入 context。
- **边缘路由强制认证**：`deploy/k8s/routes.yaml`（及本地副本
  `deploy/k8s/etc/routes.yaml`）的 `/c/credit/{spend,balance,ledger}` 均为
  `auth: required`，api-gateway 校验 JWT 签名 + 活跃 jti 会话后才透传。
- **本服务不连 Redis，因此不校验 jti 会话**。jti 撤销由 api-gateway 在边缘完成；
  绕过 api-gateway 直连本服务的已撤销 token 在过期前仍可能被接受。这是为了满足
  「不新增 Redis 依赖」的取舍，见风险。
- `X-Internal-Token` 供可信服务间调用，可操作任意 owner（含 org）。
- JWT 调用方只能操作自己的 owner；`X-Operator-Id` 不能伪造 JWT 调用方的审计身份。

### 9.3 路由

| 方法 | 路径 | 鉴权 |
| --- | --- | --- |
| POST | `/admin/credit/grant` | X-Admin-Token |
| POST | `/admin/credit/revoke` | X-Admin-Token |
| POST | `/admin/credit/expire` | X-Admin-Token |
| POST | `/admin/credit/reconcile` | X-Admin-Token |
| POST | `/c/credit/spend` | api-gateway 认证（JWT + 活跃 jti）；服务内 JWT / X-Internal-Token |
| GET | `/c/credit/balance` | api-gateway 认证（JWT + 活跃 jti）；服务内 JWT / X-Internal-Token |
| GET | `/c/credit/ledger` | api-gateway 认证（JWT + 活跃 jti）；服务内 JWT / X-Internal-Token |
| GET | `/healthz` | 公开 |

---

## 10. 部署

只新增文件，不应用：

- `scripts/services.json`：注册 `credit`（Dockerfile 的 `ARG SERVICE` 映射）。
- `Dockerfile`：`EXPOSE` 增加 8092（多阶段构建本身复用 `ARG SERVICE`）。
- `Makefile`：`CFG_credit` 指向 `service/credit/etc/credit.yaml`。
- `deploy/k8s/deployments.yaml`：`credit` Deployment（hostNetwork、Recreate、
  镜像占位符 `__IMAGE_TAG_REQUIRED__`、`/healthz` 探针）。
- `deploy/k8s/services.yaml`：`credit` Service（8092）。
- `deploy/k8s/etc/credit.yaml`：生产配置（`${DATABASE_URL}`、`${CREDIT_SCHEMA}`、
  `${JWT_ACCESS_SECRET}`、`${CREDIT_ADMIN_TOKEN}`、`${CREDIT_INTERNAL_TOKEN}`）。
- `deploy/k8s/deployments.yaml`：Production credit Deployment 设置
  `CREDIT_SCHEMA=credit`；UAT 留空以沿用角色 `search_path=uat_credit`。
- `deploy/k8s/kustomization.yaml`：把 `etc/credit.yaml` 加入 ConfigMap。
- `deploy/k8s/ingress-agtim.yaml`：`agtim.io/credit` → `credit:8092`；
  **不代理 `/admin/credit`**。
- `deploy/k8s/ingress-uat.yaml`：`uat.agtim.xyz/credit` → `credit-uat:8092`；
  浏览器 `Authorization: Bearer <JWT>` 原样转发，`/c/credit/balance` 与
  `/c/credit/ledger` 均可从 UAT Web 直接读取。
- `deploy/k8s/secrets.example.yaml`：新增两个 credit secret 占位符。

---

## 11. 测试

### 11.1 单元测试（无数据库）

`go test ./service/credit/... -count=1`

覆盖：

- decimal 字符串解析/归一化（拒绝 float、负数、超过 4 位小数）；
- cursor 编解码；
- 入参校验（owner 前缀、currency、idempotency key、biz_type/biz_id、limit）；
- HTTP 鉴权（JWT owner 隔离、internal token、admin token、operator 防伪）；
- 错误映射（`insufficient_credit` → 409）；健康检查。

### 11.2 PostgreSQL 集成测试

```bash
DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55434/agents_im?sslmode=disable \
  go test -tags integration ./db ./service/credit/... -count=1
```

覆盖：

- 发放/余额/幂等重放；
- Admin 发放 permanent（`expires_at = NULL`、`permanent_available` 增加、
  `next_expiry_at = NULL`）；
- permanent + expiring 混合消费顺序（expiring 先扣完，再扣 permanent）；
- 过期只影响 expiring，permanent 余额/状态/`expires_at` 不变；
- 读 balance 触发懒过期、重复读不重复过期；
- 写 spend 触发懒过期；
- FEFO：两笔不同到期时间，先扣早到期；
- 过期后 available 减少、expired 增加、流水正确；
- revoke FEFO + 幂等 + 余额不足；
- 并发消费同一账户不超扣（10 成功 / 10 不足）；
- 并发同 key 发放只产生一笔 grant；
- 余额不变式；
- 流水分页 keyset 不重不漏；
- `next_expiry_at` 发放维护、门闩命中/未命中、过期后重算为 null/下一笔；
- Admin 强制过期（全部/单笔/幂等/404）；
- 对账一致/注入差异/只读不触发过期；
- 迁移 038 重复执行、约束生效、`next_expiry_at` 回填、permanent/expiring CHECK、
  `available = permanent + expiring` CHECK。

> 集成测试的 `TestMain` 与 `db` 包的迁移测试共用 PostgreSQL advisory lock，
> 避免 `go test` 并行跑包时两个 writer 在 `credit.*` 上死锁。

### 11.3 完整验收

```bash
go build ./...
go test ./... -count=1
DATABASE_URL=... go test -tags integration ./db ./service/credit/... -count=1
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/dev/null
```

---

## 12. 未做项 / 后续

- **冻结 / 预授权**：`frozen_amount` 字段保留但本期恒 0；没有 freeze/unfreeze 流水。
- **permanent 的提前回收**：revoke 可以按 FEFO 扣到 permanent（排在最后），但没有
  单独「只回收 permanent」的接口；Admin 可用 revoke 指定金额，由 FEFO 决定来源。
- **授信 / 账期 / 后付费**：明确不做；没有负余额、账单周期、还款。
- **refund**：`source_type='refund'` 和 ledger `refund` 语义预留，但本期没有 API。
- **Admin UI**：由后续任务接；本服务只提供 HTTP API。
- **多币种换算**：一个账户一种 currency；没有汇率/换算。
- **对账自动修正**：reconcile 只报告，不修复。
- **jti 撤销**：本服务不连 Redis；直连业务 API 的 token 撤销依赖边缘网关。
- **过期批量优化**：一次请求内如果到期 grant 很多，会逐笔写流水；后续可批量，
  但当前数据量下不是瓶颈。
- **ledger 归档/分区**：本期单表；后续按时间分区或归档。
- **未实现内部调用方白名单**：`X-Internal-Token` 是共享 secret，拿到即可操作任意
  owner；生产必须限制网络入口和轮换 secret。

---

## 13. 风险与取舍

1. **total_amount 语义**：过期/回收同时减少 total，否则违反
   `total = available + frozen + used` 的 CHECK 与验收不变式。已在迁移/文档明确。
2. **不校验 jti**：JWT 签名有效即接受；已撤销 token 在过期前仍可直连本服务。
   缓解：生产 ingress 只暴露 `/credit`，jti 撤销由 api-gateway 负责；后续可给本服务
   增加 Redis 会话校验（会引入 Redis 依赖，本期明确不做）。
3. **共享 secret**：`X-Admin-Token` / `X-Internal-Token` 一旦泄露影响面大；必须
   只放在 Secret、限制内网、定期轮换。Admin 路由不暴露公网。
4. **`next_expiry_at` 是派生字段**：如果直接改库（例如手工改 `expires_at`）而不同步
   它，懒过期可能延后。所有应用写路径都维护它；运维手工修数据需同时重算。
5. **同 key 不同参数**：返回第一次结果，不检测参数冲突；调用方需保证 key 与业务
   意图一一对应。
6. **一次请求多笔过期**：逐笔写流水，grant 很多时请求会变长；当前按账户维度可接受，
   后续可批量化。
7. **拆分快照只在余额/对账/首次变更响应中返回**：ledger 没有 permanent/expiring 快照
   列，幂等重放响应会省略这两个字段（`omitempty`），避免展示与历史 total/available
   不一致的拆分。
8. **余额快照缓存最多旧 2 秒**：跨 Pod、以及绕过 credit 进程直接改库的场景下，
   `GET /c/credit/balance` 可能返回最多 2 秒前的余额；同一进程内 grant/spend/revoke/
   force-expire 提交后会立即失效，支付 webhook 也是经 credit 进程写 grant，所以
   正常业务链路是写后立即可见。缓存条目还会被 `next_expiry_at` 提前截断，不会
   返回已过期但未结算的额度。
