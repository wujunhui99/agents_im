# Credit 自定义金额充值

> 状态：Implemented（payment BFF + web + tests）
> 分支：`refactor/claude/issue-704-credit-custom-amount`
> 代码：`payment/src/{server.ts,amount.ts}`、`web/src/features/credit/*`、
> `web/src/components/CreditTopUpCard.tsx`、`web/src/api/payments.ts`

## 1. 目标与非目标

目标：

- 直接充值不再固定 $1，用户输入任意 USD 金额（如 `1`、`5`、`19.9`、`100`）。
- 1 USD = 100 积分；金额校验：最小 1 USD、最大 500 USD（后端可用
  `MAX_TOPUP_USD` 调整）、最多 2 位小数。
- 后端按金额创建 Waffo checkout，充值积分有效期 36 个月。
- 前端实时显示 `= N 积分`、`支付 $X，获得 Y 积分`，失败可重试。

非目标：

- 不改订阅套餐：Starter 仍 $19.90 / 4000 积分，Pro 仍 $59.90 / 12000 积分。
- 不做人民币估算：仓库没有汇率配置，硬编码汇率会过期。
- 不引入嵌入式/iframe 支付，仍使用 Waffo hosted checkout 同标签跳转。

## 2. API 契约

`POST /api/payments/checkout`

```json
{
  "buyer_identity": "hum_...",
  "buyer_email": "alice@example.test",
  "amount_usd": "19.90",
  "environment": "uat"
}
```

成功响应：

```json
{
  "topup_id": "topup_...",
  "checkout_url": "https://pancake.waffo.ai/...",
  "expires_at": "2026-12-06T17:00:00.000Z",
  "amount_usd": "19.90",
  "credit_amount": "1990"
}
```

失败响应（400）：

```json
{ "error": "invalid_amount_usd", "reason": "min", "min_usd": 1, "max_usd": 500 }
```

`reason` 取值：`required | format | precision | min | max`。

兼容性：旧的 `credit_amount`（积分，100 积分 = $1）仍被接受，供仍持有旧
web bundle 的标签页完成支付；新代码只发送 `amount_usd`。若两者同时存在，
`amount_usd` 优先。

### 金额解析

`payment/src/amount.ts` 与 `web/src/features/credit/topUpAmount.ts` 使用同一套
规则，且都只在整数分（cents）上运算：

- 只接受 `^\d{1,12}(\.\d+)?$`；拒绝符号、指数、逗号。
- 小数位 > 2 → `precision`。
- `cents < 100` → `min`；`cents > maxUsd*100` → `max`。
- 规范化输出 `(cents / 100).toFixed(2)`，积分 = cents（1 分 = 1 积分）。

## 3. Waffo `priceSnapshot` 是否支持任意金额

**结论：支持，无需固定面额产品，也无需 fallback。**

证据来自仓库内实际安装的 SDK（`payment/package.json` →
`@waffo/pancake-ts ^0.6.0`）：

- `payment/node_modules/@waffo/pancake-ts/dist/index.d.ts`：
  `CreateCheckoutSessionParams.priceSnapshot?: PriceInfo`，注释为
  "Optional price snapshot override (reads from DB if omitted)"；
  `PriceInfo = { amount: string; taxCategory: TaxCategory }`。
- `payment/node_modules/@waffo/pancake-ts/README.md`：
  "`priceSnapshot` — override the product's stored price with a custom amount
  (e.g., coupon, volume discount)"，并给出
  `priceSnapshot: { amount: "19.99", taxCategory: "digital_goods" }` 示例。
- `payment/node_modules/@waffo/pancake-ts/docs/api-reference.md`：
  `CreateCheckoutSessionParams`、`AuthenticatedCheckoutParams`、
  `AnonymousCheckoutParams` 都列出 `priceSnapshot`，说明为
  "Price snapshot override (reads from DB if omitted)"。

因此 `WAFFO_PRODUCT_ID` 继续作为**价格模板产品**（存储价 $1.00），每次
checkout 用 `priceSnapshot` 覆盖实际金额：

```ts
await client.checkout.createSession({
  productId: PRODUCT_ID,
  currency: "USD",
  priceSnapshot: { amount: amountUsd, taxCategory: TaxCategory.DigitalGoods },
  metadata: { topup_id, buyer_identity, credit_amount: points, amount_usd, environment },
  ...
});
```

Fallback 决策：SDK 类型与文档均支持 per-session 价格覆盖，故本 PR 不保留
固定 $1 充值的业务分支。若 UAT 实测发现 Waffo 对某些金额拒绝
`priceSnapshot`，回退方案是新增一个固定 $1 产品并只在 fallback 时使用
（需要新的 `WAFFO_TOPUP_FALLBACK_PRODUCT_ID` 环境变量），而不是静默改价；
当前代码会让 checkout 返回 502，由前端重试。

## 4. 服务端流程

1. 校验 `buyer_identity` 与金额；金额规则见上。
2. 生成 `topup_<uuid>`，调用 `checkout.createSession`：
   - `currency: "USD"`
   - `priceSnapshot: { amount, taxCategory: "digital_goods" }`
   - metadata：`topup_id`、`buyer_identity`、`credit_amount`（积分）、
     `amount_usd`、`environment`
3. 持久化 top-up 记录：`amountUsd`（两位小数字符串）与 `creditAmount`
   （积分字符串）。
4. `order.completed` webhook：
   - 按 `topup_id` 找到记录；
   - 以**记录中的** `creditAmount` 发积分，不信任 webhook 里的金额字段；
   - `expires_at = addMonthsUtc(now, 36)`（UTC 日历月，短月钳制到月末）；
   - 幂等键仍是 `waffo:<eventId>`，记录状态 `pending → completed`。
5. 订阅 webhook 路径不变，仍按 `currentPeriodEnd` 过期。

安全边界：客户端只能决定支付金额；积分数量由服务端用整数分计算并落库，
webhook 只读记录，不读客户端可控的 metadata 积分。

## 5. 前端流程

- `creditPlans.ts` 只保留两个固定订阅套餐，并定义
  `CreditTopUpSelection = { plan: 'topup', amountUsd } | { plan: 'starter' | 'pro' }`。
- `CreditTopUpCard`：
  - 直接充值区域是带 `$` 前缀的金额输入框（`inputMode="decimal"`），
    初始为空，不再默认 $1；
  - 输入合法时实时显示 `= N 积分` 与 `支付 $X，获得 Y 积分`；
  - 非法时按 `min / max / precision / format / required` 显示对应错误，
    并禁用支付按钮；
  - 点击支付把选择交给 `useCreditTopUp.topUp(selection)`；
  - 失败后保留 picker，`重试` 复用完全相同的选择（含金额），并创建新 session；
  - 移除了 direct top-up 的 prefetch：自定义金额无法预知，预热错误金额的
    session 会收错钱。
- i18n：zh-CN / en-US 同步新增 `me.credit.plan.amount*`、
  `pointsPreview`、`payPreview`、`topUpAction/Aria`、`amountInvalid`。

## 6. 验证

```bash
cd payment && npx tsc --noEmit        # passed
npm --prefix payment test             # 16 tests passed
npm --prefix web run test:run         # 49 files / 398 tests passed
npm --prefix web run lint             # passed
npm --prefix web run build            # passed
bash scripts/verify-static.sh         # passed
```

测试覆盖：

- 后端金额边界、legacy `credit_amount`、36 个月 expiry
  （`payment/src/amount.test.ts`）；
- 前端金额解析与边界（`web/src/features/credit/topUpAmount.test.ts`）；
- 卡片输入 → 积分/价格预览 → `onTopUp` 选择、非法输入、订阅选择、失败重试
  （`CreditTopUpCard.test.tsx`）；
- hook 发送 `amount_usd`、失败后新 session、bfcache reset
  （`useCreditTopUp.test.tsx`）；
- API body 与响应（`web/src/api/payments.test.ts`）。

截图与布局证据：`docs/qa/credit-points-ui.md`、
`docs/qa/assets/credit-custom-topup/`。

## 7. 风险

- 未做真实 UAT 支付：`priceSnapshot` 的线上行为（尤其是高金额、税务计算）
  只有 SDK 文档/类型证据，需要部署后在 UAT 用测试卡验证一笔自定义金额。
- UI 的 500 上限是前端常量；后端 `MAX_TOPUP_USD` 改成其他值时，前端需要
  同步修改或改为从配置接口读取。
- `credit_amount` legacy 兼容是过渡逻辑，旧 bundle 退场后可删除。
- 36 个月有效期从原来的 `36 * 30` 天改为精确日历月，边界日（如 1 月 31 日）
  会钳制到目标月最后一天；这是有意的行为变化。
- 没有人民币估算；需要产品先提供汇率来源。
