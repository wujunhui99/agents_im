# mailpay — paid extra mailbox seats

`service/mailpay` 是一个独立的 Go 服务（默认监听 `:8790`），负责 **Agent 额外邮箱名额** 的下单、Waffo/Creem 托管支付、webhook 验签与履约。它只卖额外名额：免费邮箱仍由 mailbox 服务管理（issue #740：每个免费人类账号最多 3 个 owned Agent，共 3 个免费邮箱；每个 owned Agent 最多 1 个，且 @agtsi.xyz、@agenticim.xyz、@agtrsi.xyz 每个免费后缀在账号的 owned Agents 中最多 1 个；@agtim.io 与超额邮箱需付费容量，付费容量按 Agent 归属），mailpay 不创建免费邮箱、不管理人类登录/授权，也不做订阅。

关键约束：

- 价格永远由服务端按 **整数分** 计算：`amount_cents = quantity * unit_price_cents`。请求没有金额字段，HTTP 层拒绝未知字段（例如客户端传 `amount` 会得到 400）。
- 默认单价 `$0.20/个/年`，数量为整数且 `20 <= quantity <= 10000`，默认总价最低 `$4.00/年`；这些值可配置。
- 一次性年付，不自动续费。成功付款后由 mailbox 授予额外名额，有效期从履约时刻起 `term_months` 个日历月（UTC）。
- 采购人人类账号 `hum_...`、归属 Agent `agt_...` 都只作为不透明 ID 保存；**购买人归属/授权由 api-gateway BFF 校验**，mailpay 不校验人类登录态。
- Waffo 和 Creem 都是可选的 production 支付方式；凭据缺失时该 provider `available=false`，下单返回 503，不会伪造成功。两者都不可用时进程启动失败。
- 不支持 Alipay、订阅、退款全流程。

## 代码结构

```
service/mailpay/
  main.go                        进程入口、provider 装配、优雅关闭
  internal/config/               环境变量加载与校验
  internal/provider/             Waffo/Creem HTTP 协议、签名、webhook 解析
  internal/payment/              订单状态机、金额校验、mailbox grant 客户端
  internal/store/                PostgreSQL (pgx/v5) 适配器
  internal/httpapi/              内部 API、公开 webhook、健康检查
  .env.example                   仅键名/假值的示例，不是可部署配置
db/migrations/046_mailpay.sql    mailpay schema（唯一新增的 migration）
```

## 环境变量

秘密值只从进程环境读取，不会出现在错误、日志或 API 响应中。`config.Load` 的错误只点名环境变量。

### 必填

| 变量 | 说明 |
| --- | --- |
| `DATABASE_URL` | PostgreSQL 连接串（由现有 k8s secret 注入）。服务只读写 `mailpay` schema。 |
| `MAILPAY_INTERNAL_TOKEN` | 内部 API 的 Bearer token（供 api-gateway BFF 调用）。常量时间比较。 |
| `MAILBOX_GRANT_TOKEN` | 调用 mailbox `POST /internal/grants` 的独立 Bearer token。 |
| 至少一组 provider 凭据 | 见下方 Waffo/Creem；两组都不完整时启动失败。 |

### 普通配置

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `MAILPAY_ADDR` | `:8790` | HTTP 监听地址。部署时需要把这个端口暴露/加入 Service/Ingress（本分支未改 deploy）。 |
| `MAILBOX_URL` | `http://mailbox:8091` | mailbox 集群内地址；调用 `POST {MAILBOX_URL}/internal/grants`。 |
| `MAILPAY_PUBLIC_BASE_URL` | 空 | 成功页站点基址，例如 `https://mail.agtim.io`。仅当未设置 `MAILPAY_SUCCESS_URL_TEMPLATE` 时使用，派生 `<base>/billing/success?order={order_id}`。 |
| `MAILPAY_SUCCESS_URL_TEMPLATE` | `https://mail.agtim.io/billing/success?order={order_id}` | 成功页模板，必须含 `{order_id}`。与 `MAILPAY_PUBLIC_BASE_URL` 同时设置时模板优先。 |
| `MAILPAY_UNIT_PRICE_CENTS` | `20` | 每个额外邮箱每年的单价（整数分）。 |
| `MAILPAY_MIN_QUANTITY` | `20` | 最小数量（整数）。 |
| `MAILPAY_MAX_QUANTITY` | `10000` | 最大数量（整数）。 |
| `MAILPAY_TERM_MONTHS` | `12` | 权益期（日历月，1..120）。 |
| `MAILPAY_CURRENCY` | `USD` | 只支持 `USD`；其他值启动失败。 |

成功页 URL 默认是 `https://mail.agtim.io/billing/success?order={order_id}`，下单时把 `order_id` 替换为查询参数转义后的订单号。成功页本身不是支付凭据：订单状态以已验签的 webhook 为准。

### Waffo（完整配置后才 `available=true`）

| 变量 | 必填 | 说明 |
| --- | --- | --- |
| `WAFFO_MERCHANT_ID` | 是 | Waffo merchant id。 |
| `WAFFO_PRIVATE_KEY` | 是 | API Key 的 RSA 私钥（PEM 或裸 base64；支持把换行写成 `\n`）。 |
| `WAFFO_STORE_ID` | 是 | 用于校验 webhook 的 `storeId`。 |
| `WAFFO_MAIL_PRODUCT_ID` | 是 | 一次性邮箱名额模板商品 ID（`PROD_...`）。实际金额由 `priceSnapshot` 覆盖。 |
| `WAFFO_WEBHOOK_ENV` | 是，且必须显式 | `prod` 或 `test`。没有默认值：未设置时该 provider 不可用。生产必须设 `prod`；`test` 仅用于本地测试/测试环境。 |
| `WAFFO_WEBHOOK_PUBLIC_KEY` | 否 | 可选覆盖 webhook 验签公钥；默认使用 Waffo prod/test 公开公钥（内嵌自官方 SDK）。 |
| `WAFFO_API_BASE_URL` | 否 | 默认 `https://api.waffo.ai`。允许真实 production 地址；必须 `https`，仅 loopback 允许 `http` 方便本地测试。 |

### Creem（完整配置后才 `available=true`）

| 变量 | 必填 | 说明 |
| --- | --- | --- |
| `CREEM_API_KEY` | 是 | `x-api-key`。 |
| `CREEM_WEBHOOK_SECRET` | 是 | HMAC-SHA256 webhook 验签密钥。 |
| `CREEM_MAIL_PRODUCT_ID` | 是 | 一次性邮箱名额模板商品 ID。 |
| `CREEM_API_BASE_URL` | 否 | 默认 `https://api.creem.io`（production）；可用 `https://test-api.creem.io`。必须 `https`，不再限制只能 test。 |
| `CREEM_ENV` | 否 | `production`（默认）或 `test`。仅用于配置校验/启动日志，不改变 webhook 验签，也不存在“测试环境免验签/假成功”。 |

### 示例

`.env.example` 只含键名和假的占位值。本地可复制为未跟踪的 `.env` 并填入假凭据/测试库；**不要把 `.env`、真实私钥、API key 或 webhook secret 提交到 git**。

生产部署示例（值均为占位）：

```dotenv
DATABASE_URL=postgres://mailpay:CHANGE_ME@postgres:5432/agents?sslmode=disable
MAILPAY_INTERNAL_TOKEN=CHANGE_ME
MAILBOX_GRANT_TOKEN=CHANGE_ME
MAILBOX_URL=http://mailbox:8091
MAILPAY_PUBLIC_BASE_URL=https://mail.agtim.io
WAFFO_MERCHANT_ID=MER_CHANGE_ME
WAFFO_PRIVATE_KEY=CHANGE_ME
WAFFO_STORE_ID=STO_CHANGE_ME
WAFFO_MAIL_PRODUCT_ID=PROD_CHANGE_ME
WAFFO_WEBHOOK_ENV=prod
CREEM_API_KEY=CHANGE_ME
CREEM_WEBHOOK_SECRET=CHANGE_ME
CREEM_MAIL_PRODUCT_ID=prod_CHANGE_ME
CREEM_ENV=production
```

启动时会对每个 provider 做“完全配置 + 可初始化”判断（解析私钥/公钥、检查 URL 等，不发网络请求）；未就绪的 provider 只记录变量名级别的告警。至少一个 provider 就绪才会开始监听。

## HTTP API

### 健康检查（无鉴权）

- `GET /healthz` — 存活检查，`200`，`{"status":"ok","service":"mailpay",...}`。
- `GET /readyz` — DB ping + provider 配置状态；DB 不可用或没有任何可用 provider 时 `503`。只返回 `configured/unavailable` 等状态，不含 secret。

### 内部 API（`Authorization: Bearer ${MAILPAY_INTERNAL_TOKEN}`）

所有内部路由都比较固定长度摘要，缺失/错误 token 返回 `401 {"error":{"code":"unauthorized",...}}`。请求体上限 1 MiB，未知 JSON 字段会被拒绝。

#### `GET /internal/catalog`

```json
{
  "unit_price_usd": "0.20",
  "min_quantity": 20,
  "term_months": 12,
  "currency": "USD",
  "providers": [
    {"id": "waffo", "label": "Waffo", "available": true},
    {"id": "creem", "label": "Creem", "available": false}
  ],
  "default_provider": "waffo"
}
```

`available` 只取决于该 provider 的必要配置是否齐全且可初始化，不实际请求 Waffo/Creem。`default_provider` 优先 Waffo，再 Creem；都不可用时为空字符串。该响应不含 `max_quantity`（最大值由服务端校验，错误信息会带出允许范围）。

#### `POST /internal/orders`

请求：

```json
{
  "buyer_account_id": "hum_...",
  "buyer_email": "buyer@example.com",
  "agent_id": "agt_...",
  "quantity": 20,
  "provider": "waffo"
}
```

- `buyer_account_id` 必须是 `hum_` 前缀；`agent_id` 必须是 `agt_` 前缀（与 mailbox 的 Agent ID 形状 `^agt_[A-Za-z0-9_-]{1,64}$` 对齐）。`buyer_email` 可空，非空时校验为可解析的邮箱。
- `quantity` 是 JSON 整数且在 `[min_quantity, max_quantity]` 内；`provider` 只能是 `waffo` 或 `creem`。
- 没有 `amount`/`price` 字段；出现未知字段返回 `400 invalid_request`。

成功返回 `201`：

```json
{
  "order": {
    "id": "mord_<32 hex>",
    "buyer_account_id": "hum_...",
    "agent_id": "agt_...",
    "quantity": 20,
    "unit_price_usd": "0.20",
    "amount_usd": "4.00",
    "currency": "USD",
    "term_months": 12,
    "provider": "waffo",
    "status": "pending",
    "checkout_url": "https://...",
    "expires_at": "2026-...Z",
    "created_at": "2026-...Z",
    "paid_at": null,
    "granted_at": null
  }
}
```

流程：校验 → 服务端计算金额 → 写 `pending` 订单 → 调 provider 创建托管 checkout → 成功后写 `checkout_url/provider_session_id/expires_at` 并返回。provider 创建失败时订单标记 `failed`、不返回 checkout URL，返回 `502 provider_checkout_failed`（配置错误/不可用返回 `503 provider_unavailable`）。订单响应不包含 `buyer_email`、provider 原始响应、session/订单内部字段。

错误 envelope 统一为：

```json
{"error":{"code":"invalid_quantity","message":"quantity must be between 20 and 10000","field":"quantity"}}
```

#### `GET /internal/orders/{id}`

返回 `200 {"order": {...}}`（同上字段；内部可用于 BFF 轮询）。不存在返回 `404 order_not_found`；BFF 负责校验订单属于当前 buyer。没有 provider 状态同步端点；状态最终由 webhook 更新。

### 公开 webhook（无内部 Bearer；由 provider 签名鉴权）

外部 URL（Traefik Ingress 会 strip `/api`）：

- `https://mail.agtim.io/api/mailpay/webhook/waffo` → 到进程的 `POST /mailpay/webhook/waffo`
- `https://mail.agtim.io/api/mailpay/webhook/creem` → 到进程的 `POST /mailpay/webhook/creem`

服务**同时**注册了带 `/api` 和不带 `/api` 的路径，便于直连/不同路由：

- `POST /mailpay/webhook/waffo`、`POST /mailpay/webhook/creem`
- `POST /api/mailpay/webhook/waffo`、`POST /api/mailpay/webhook/creem`

请求体上限 1 MiB。成功或忽略的事件返回 `200 {"ok":true}`（忽略时带 `"ignored":true`）。验签失败/字段不匹配返回 `400/401/403`，未知订单 `404`，状态冲突（如已退款、provider 订单号不一致）`409`，mailbox 履约暂时失败 `503`（让 provider 重试），内部 DB 错误 `500`。响应不返回 provider secret、原始 payload 或 buyer email。

#### Waffo 验签与字段校验

- 验证 `X-Waffo-Signature`：`t=<unix millis>,v1=<base64 RSA signature>`；签名内容为 `t + "." + rawBody`，RSA PKCS#1 v1.5 + SHA-256，`t` 与当前时间偏差超过 5 分钟拒绝。
- 校验 top-level `storeId == WAFFO_STORE_ID`、`mode == WAFFO_WEBHOOK_ENV`（`prod`/`test` 必须与配置一致）。
- 只处理 `order.completed`；其他事件验签通过后 `200` 忽略。
- 处理时要求 `orderStatus=completed`（如有）、`paymentStatus=succeeded`（如有）、`currency=USD`；读取 `data.orderMetadata.mail_order_id`（缺失时回退 `data.orderMerchantExternalId`，两者同时存在但不一致则拒绝），校验 `orderMetadata.agent_id` / `quantity` 与订单一致（存在时）。
- provider 订单号 `data.orderId`，付款号 `data.paymentId`；实付金额优先 `data.chargedAmount`，缺失时回退 `data.amount`，换算整数分后必须 **≥ 订单金额**。按 Waffo 官方文档，`chargedAmount`/`amount` 是本次实际扣款（含税）的显示金额；税/汇率导致的超额不拒绝，少付拒绝。
- 创建 checkout 时的 metadata 为 `mail_order_id`、`agent_id`、`quantity`，并同时设置 `orderMerchantExternalId=order_id`；金额覆盖用 `priceSnapshot: {amount, taxCategory: "digital_goods"}`；session TTL 3600 秒。
- 官方 `order.completed` 事件不携带 `productId`（只有 `orderMetadata`/`productMetadata`），且官方 `create-session` 请求没有 `storeId` 字段——store 由 `productId` 所属 store 决定。因此 Waffo 侧“商品匹配”依靠配置的模板商品 + webhook 的 `storeId/mode` + `mail_order_id` + 金额/币种校验；事件本身无法再独立证明 productId。`WAFFO_STORE_ID` 仍用于 webhook 强校验。
- 签名公钥默认内嵌 Waffo prod/test 公钥，可用 `WAFFO_WEBHOOK_PUBLIC_KEY` 覆盖。

参考：[Waffo Webhooks](https://docs.waffo.ai/api-reference/webhooks)、[Waffo 创建 checkout session](https://docs.waffo.ai/api-reference/endpoints/orders/create-checkout-session)（编写时查阅的官方文档；协议字段以现有 `feat/payment-go` 的 Go provider 为准）。

#### Creem 验签与字段校验

- 验证 `creem-signature`：对**原始请求体**计算 HMAC-SHA256(webhook secret)，hex 比较；接受裸 hex 或 `sha256=<hex>` 前缀（大小写不敏感），常量时间比较。
- 只处理 `checkout.completed`；其他事件验签通过后 `200` 忽略。
- 读取 `object.metadata.mail_order_id`，缺失时回退 `object.request_id`，两者同时存在但不一致则拒绝。
- 校验 `object.product.id` 与 `object.order.product`（存在时都必须）等于 `CREEM_MAIL_PRODUCT_ID`。校验 `object.status=completed`、`order.status` 为 `paid`/`completed`（存在时）。
- provider 订单号 `object.order.id`，付款号 `object.order.transaction`（缺失回退订单号）。金额取 `object.order.amount`（整数分）并要求 **≥ 订单金额**，币种要求 `USD`。
- 注意：Creem 的 `order.amount_paid` 可能因税费高于 `order.amount`；本实现使用 `order.amount`（订单商品金额）做少付校验，不把税费当成差额。Creem 目前没有在这个服务里强制 `CREEM_ENV` 与 payload 的 mode 对应（payload 没有稳定统一的 mode 字段），`CREEM_ENV` 只做配置校验/日志。
- 创建 checkout：`POST {CREEM_API_BASE_URL}/v1/checkouts`，头 `x-api-key`，body `{request_id: order_id, product_id, units: 1, custom_price: amount_cents, success_url, metadata:{mail_order_id, agent_id, quantity}, customer:{email}?}`。

参考：[Creem Webhooks](https://docs.creem.io/code/webhooks)、[Creem Checkout API](https://docs.creem.io/api-reference/endpoint/create-checkout)（编写时查阅的官方文档）。

## 订单状态机与幂等/重试

状态：`pending` → `paid` → `granted`；另有预留的 `failed`（下单/创建 checkout 失败）、`expired`、`refunded`（未实现退款流程）。

1. 下单：先持久化 `pending` 订单（金额/单价/数量/期限已快照），再创建 provider checkout。失败 → `failed`，不返回 checkout URL。成功后保持 `pending` 并记录 checkout URL/session/expiry。
2. webhook：验签 → 字段/订单/金额/币种/元数据校验 → `mailpay.events` 以 `dedupe_key` 幂等 claim（`provider:event_type:event_id`）→ 校验通过后 `pending/failed/expired` → `paid`，记录 `paid_at`、provider 订单/付款号。已 `paid` 的订单保持首个 `paid_at` 与首个 provider 订单号。
3. 履约：调用 mailbox `POST {MAILBOX_URL}/internal/grants`：
   ```json
   {
     "agent_id": "agt_...",
     "quantity": 20,
     "source": "mailpay",
     "order_id": "mord_...",
     "order_line_id": "1",
     "buyer_account_id": "hum_...",
     "starts_at": "2026-01-15T10:00:00Z",
     "expires_at": "2027-01-15T10:00:00Z",
     "idempotency_key": "waffo:<eventId>"
   }
   ```
   `starts_at=now (UTC)`（履约/调用 mailbox 的时刻）；`expires_at=starts_at + term_months` 个日历月。`idempotency_key` 为 `waffo:<eventId>` / `creem:<eventId>`；事件 ID 若含 `[A-Za-z0-9_.-]` 以外字符或长度 >128，会用 `provider:sha256:<hex>` 的确定性形式安全编码（重试仍得到同一 key）。

订单在**首次有效完成事件**把 `pending/failed/expired` 转为 `paid` 时，会将该事件的 grant 幂等键持久化到 `mailpay.orders.grant_idempotency_key`。之后同一订单的所有履约重试都复用这个已持久化的键；即使后来收到另一个 event id 的完成事件，也不会用新键重复发放名额。mailbox 契约响应 `200 {"grant":...,"quota":...}`；空响应/缺字段/409 都视为失败，不会假成功。`409` 按失败处理并返回 503，需人工排查冲突原因。
4. grant 成功后先 `paid` → `granted`（记录 `granted_at`），再把事件标为 `processed` 并写 `processed_at`。
5. grant 暂时失败：订单保持 `paid`（`paid_at` 已记录），事件标 `failed` + `last_error`，HTTP 返回 `503`，provider 会重投；重试时同一事件重新 claim（`attempts++`），用订单上已持久化的**同一幂等键**调用 mailbox。若 mailbox 已成功但本地 `granted`/事件 `processed` 落库失败，重试仍会以同一幂等键命中已有 grant，然后补完状态，不会重复发名额。
6. 重复/多事件：事件已 `processed` 时直接 200，不再读订单/不再 grant；订单已 `granted` 时新事件（不同 event id）会被记录并标记 processed，不会再 grant；同一订单的不同有效完成事件共用首次事件持久化的 grant key，避免重复发放。不同 provider 订单号/已 `refunded` 订单返回 409 让运营对账，不会静默二次发放或退款。
7. 未知事件类型：验签通过后 `200` 忽略，不写 events 表。未知订单：返回 404，事件记为 `failed`（`order_not_found`），provider 可重投/人工对账。

当前**没有后台定时对账器**；重试语义来自 provider webhook 重投 + events 的 `failed/processing` 状态与 `attempts/last_error`。对账可用：

```sql
-- 已付款但未授予（履约失败/待重试）
select id, provider, status, paid_at, failure_reason
from mailpay.orders
where status = 'paid'
order by paid_at;

-- webhook 失败/处理中的事件
select dedupe_key, order_id, status, attempts, last_error, created_at, processed_at
from mailpay.events
where status <> 'processed'
order by created_at;
```

人工恢复时重投事件风险较低：相同 dedupe_key/幂等键会走上述幂等路径；如果是邮箱服务 409 冲突、金额/商品/元数据不匹配或 provider 订单号不一致，需要先人工确认再处理。当前没有管理员重放 API。

## 安全与日志

- 内部 API 仅集群内使用，Bearer token 常量时间比较；webhook 仅依赖 provider 验签，不接受任何客户端声明“已支付”。
- 金额/币种/数量/期限全部服务端计算/校验；客户端金额字段被 JSON 未知字段检查拒绝。
- 请求体 1 MiB 上限；HTTP server 设置了 `ReadHeaderTimeout=5s`、`ReadTimeout=30s`、`WriteTimeout=30s`、`IdleTimeout=120s`、`MaxHeaderBytes=64KiB`；支持 SIGINT/SIGTERM 优雅关闭（10s）。
- 日志不打印 token、私钥、webhook secret、provider 原始 payload/响应正文、buyer_email；未预期错误只记录方法/路径，不记录错误值（PostgreSQL 错误可能含行详情/PII）。
- `mailpay.events.payload` 保存的是**脱敏后的规范化事件**（不含 buyer email、原始请求体或 secret）；订单 API 不返回 buyer_email、provider 原始 payload 或内部字段。
- 失败原因/`last_error` 只保存截断后的内部错误文本（provider 的 API 错误消息，不含请求体/密钥），不直接返回给外部调用方。

## 数据库与 migration

`db/migrations/046_mailpay.sql` 新建独立 schema `mailpay`：

- `mailpay.orders`：`mord_<32 hex>` 主键、buyer/agent、quantity、unit_price_cents、amount_cents、currency（USD）、term_months、provider（waffo/creem）、provider_session_id、checkout_url、expires_at、status（pending/paid/granted/failed/expired/refunded）、provider_order_id、provider_payment_id、grant_idempotency_key、failure_reason、created_at、updated_at、paid_at、granted_at。约束包括金额=数量×单价（bigint 防溢出）、数量/单价/金额/期限为正、币种 USD、provider/status 合法。`grant_idempotency_key` 保存该订单首次有效完成事件的 mailbox 幂等键（内部字段，不在 Order JSON 中返回）。索引覆盖 buyer_account_id、agent_id、status、provider_session_id，另有 `(provider, provider_order_id)` 部分索引供对账。
- `mailpay.events`：`dedupe_key` 主键、provider、event_type、event_id、order_id、status（processing/processed/failed）、attempts、last_error、payload jsonb、created_at、processed_at；`order_id` 索引。没有跨服务外键；events 在订单查询前记录，便于审计未知订单事件。

DDL 都是 `CREATE ... IF NOT EXISTS`，可在单事务中重复执行（migration runner 使用 `psql -1`）。回滚：

```sql
-- 先停 mailpay 服务；仅删除本 migration 新增对象
drop schema if exists mailpay cascade;
```

回滚会丢失订单/webhook 历史，必要时先备份。该 migration 不改其它 schema、不改 deploy/CI。

## 创建和发布商品（生产）

### Waffo

1. 在 Waffo dashboard 创建 production store；在 API & Development 创建 API Key（RSA 公私钥），下载并只通过 k8s secret 注入私钥。`WAFFO_MERCHANT_ID` 使用 merchant id（不是 store id）。
2. 创建一个**一次性**（one-time）模板商品，例如 “Agents IM Extra Mailbox Seat”，保存其 `PROD_...` 为 `WAFFO_MAIL_PRODUCT_ID`。商品标价只是模板；checkout 会用 `priceSnapshot` 覆盖，金额由 mailpay 计算。
3. 配置 webhook 指向外部 URL `https://mail.agtim.io/api/mailpay/webhook/waffo`（订阅 `order.completed`），使用 production webhook 公钥/`WAFFO_WEBHOOK_ENV=prod`。确认 Ingress 对 `/api` 的 strip-api 行为后，到进程路径应为 `/mailpay/webhook/waffo`。
4. 设置 `WAFFO_MERCHANT_ID`、`WAFFO_PRIVATE_KEY`、`WAFFO_STORE_ID`、`WAFFO_MAIL_PRODUCT_ID`、`WAFFO_WEBHOOK_ENV=prod`；`WAFFO_API_BASE_URL` 可保持默认 production。不需要、也不应把 `WAFFO_WEBHOOK_ENV` 设为 test 来“模拟”生产。

### Creem

1. 在 Creem dashboard（production 环境）创建/发布一个一次性商品，保存商品 ID 为 `CREEM_MAIL_PRODUCT_ID`。checkout 使用 `units=1` + `custom_price`（整数分）覆盖价格；商品本身金额只是模板。
2. 在 Developers > Webhook 创建/配置 webhook，URL 为 `https://mail.agtim.io/api/mailpay/webhook/creem`，订阅 `checkout.completed`，把 signing secret 注入 `CREEM_WEBHOOK_SECRET`。
3. 注入 `CREEM_API_KEY`；`CREEM_API_BASE_URL` 保持默认 `https://api.creem.io`，`CREEM_ENV=production`。测试环境可显式改为 `https://test-api.creem.io` + `CREEM_ENV=test`；服务不会因环境名跳过验签。
4. 若使用 Creem 且单价×最大数量可能超过 `99,999,999` 分（Creem `custom_price` 上限），需调整 `MAILPAY_MAX_QUANTITY`/`MAILPAY_UNIT_PRICE_CENTS`，否则大额订单会在 provider 创建 checkout 时返回失败。

### 联调注意

- 生产部署还需要在 deploy 中新增 mailpay Deployment/Service/Ingress、secret 注入和端口 `8790`（本任务明确只允许改 `service/mailpay/**` 与 migration，未修改 deploy/CI/前端；不要假设已有这些清单）。
- 不要在仓库写 `.env`。`.env.example` 仅作键名参考。
- 真实支付验证需在接入真实凭据后用 provider 测试事件/沙盒验证；本仓库单测不联网、不用真实 secret。

## 测试与验证

默认单测不依赖 DB/网络（provider 测试使用本地 `httptest`/伪 `RoundTripper`；mailbox 客户端测试使用本地 `httptest`）：

```bash
go test ./service/mailpay/... -count=1
go build ./service/mailpay
go vet ./service/mailpay/...
```

可选的 PostgreSQL 集成测试（默认跳过；需先应用 migration 并提供一个**专用测试库**）：

```bash
MAILPAY_TEST_DATABASE_URL='postgres://...' \
  go test -tags integration ./service/mailpay/internal/store \
  -run TestPostgresStoreMailpayLifecycle -count=1 -v
```

迁移验证（本地临时 Postgres 容器）：

```bash
# 用 psql -1 在单事务中应用；重复执行应成功
psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -1 -f db/migrations/046_mailpay.sql
```

覆盖点：配置默认值/校验/成功页模板、Waffo 请求签名与响应解析、Waffo webhook RSA 验签/store/mode/字段/金额解析、Creem 请求体与生产/测试 API https 校验、Creem HMAC 验签（含 `sha256=` 前缀）、事件解析、金额整数分与数量边界、catalog 可用性、订单状态机、webhook 幂等、grant 失败/落库失败重试、未知事件与错误映射、HTTP 鉴权/请求上限/响应字段、JSON 不返回 PII/内部字段。

## 未实现 / 已知边界

- 不实现 Alipay。
- 不实现退款全流程：`status=refunded` 仅保留状态；收到已退款订单的支付事件返回 409，不会自动退款或授予。没有退款 API/自动对账。
- 不实现订阅/自动续期；Creem/Waffo 只使用一次性 checkout，不调用订阅接口。
- 不做人类登录/购买人授权（BFF 负责），不做邮箱服务外部调用之外的 Agent 校验/创建；mailbox 内部 API 的 409 冲突不自动解决。
- 不提供后台定时对账/自动重放 API；依赖 provider webhook 重投与 events 重试状态，运营可用状态机 SQL 排查。手写重投没有内置管理端点。
- 不提供成功页轮询接口（BFF 用 `GET /internal/orders/{id}`），不提供 `POST /internal/orders/{id}/sync`。
- Waffo 事件不含 productId，无法在 webhook 层独立校验商品 ID（已通过 store/mode/metadata/金额/币种校验）；Creem 做商品 ID 校验。详见上文章节。
- 没有真实支付/真实凭据端到端测试；没有部署清单/CI/前端改动。
- `mailpay` 未写 `deploy/`、`scripts/services.json`、Dockerfile EXPOSE 等，接入发布流程时需另行完成。
