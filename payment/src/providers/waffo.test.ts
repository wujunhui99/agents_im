import assert from "node:assert/strict";
import { test } from "node:test";
import { TaxCategory } from "@waffo/pancake-ts";
import { WaffoPaymentProvider, type WaffoCheckoutClient, type WaffoWebhookVerifier } from "./waffo.js";
import type { ProviderCheckoutInput } from "./types.js";

function fakeClient() {
  const calls: Array<{ kind: string; params: Record<string, unknown> }> = [];
  const result = {
    sessionId: "sess_1",
    checkoutUrl: "https://waffo.test/checkout/1",
    expiresAt: "2026-01-01T00:00:00.000Z",
  };
  const client: WaffoCheckoutClient = {
    checkout: {
      async createSession(params) {
        calls.push({ kind: "topup", params });
        return result;
      },
      authenticated: {
        async create(params) {
          calls.push({ kind: "subscription", params });
          return result;
        },
      },
    },
  };
  return { client, calls };
}

function input(overrides: Partial<ProviderCheckoutInput> = {}): ProviderCheckoutInput {
  return {
    id: "topup_1",
    buyerIdentity: "hum_1",
    buyerEmail: "buyer@example.test",
    environment: "uat",
    successUrl: "https://uat.agtim.xyz/me/credit",
    expiresInSeconds: 7200,
    metadata: {
      topup_id: "topup_1",
      buyer_identity: "hum_1",
      credit_amount: "1000",
      amount_usd: "5.00",
      environment: "uat",
    },
    amountUsd: "5.00",
    cents: 500,
    creditAmount: "1000",
    ...overrides,
  };
}

const okVerifier: WaffoWebhookVerifier = (payload) => JSON.parse(payload);

function makeProvider(verify: WaffoWebhookVerifier = okVerifier) {
  const { client, calls } = fakeClient();
  return {
    calls,
    provider: new WaffoPaymentProvider({
      client,
      storeId: "STO_1",
      productId: "PROD_topup",
      subscriptionProductIds: { starter: "PROD_starter", pro: "PROD_pro" },
      webhookEnv: "test",
      verify,
    }),
  };
}

test("Waffo top-up checkout keeps the existing priceSnapshot contract", async () => {
  const { provider, calls } = makeProvider();
  const result = await provider.createTopupCheckout(input());
  assert.equal(result.sessionId, "sess_1");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].kind, "topup");
  assert.equal(calls[0].params.productId, "PROD_topup");
  assert.equal(calls[0].params.currency, "USD");
  assert.deepEqual(calls[0].params.priceSnapshot, {
    amount: "5.00",
    taxCategory: TaxCategory.DigitalGoods,
  });
  assert.equal(calls[0].params.buyerEmail, "buyer@example.test");
  assert.equal(calls[0].params.successUrl, "https://uat.agtim.xyz/me/credit");
});

test("Waffo subscription checkout uses the authenticated create path and plan product", async () => {
  const { provider, calls } = makeProvider();
  await provider.createSubscriptionCheckout(input({ plan: "pro" }));
  assert.equal(calls[0].kind, "subscription");
  assert.equal(calls[0].params.productId, "PROD_pro");
  assert.equal(calls[0].params.buyerIdentity, "hum_1");
  assert.equal(calls[0].params.priceSnapshot, undefined);
});

test("Waffo order.completed still maps to the existing topup event shape", () => {
  const { provider } = makeProvider();
  const body = {
    eventType: "order.completed",
    eventId: "PAY_1",
    storeId: "STO_1",
    mode: "test",
    data: {
      orderId: "ORD_1",
      paymentId: "PAY_1",
      orderMetadata: { topup_id: "topup_1", environment: "uat" },
    },
  };
  const parsed = provider.verifyAndParseWebhook(Buffer.from(JSON.stringify(body)), {
    "x-waffo-signature": "sig",
  });
  assert.deepEqual(parsed, {
    ok: true,
    event: {
      provider: "waffo",
      type: "topup.completed",
      dedupeKey: "order.completed:PAY_1",
      eventType: "order.completed",
      eventId: "PAY_1",
      topupId: "topup_1",
      orderId: "ORD_1",
      paymentId: "PAY_1",
      reason: "waffo:ORD_1",
    },
  });
});

test("Waffo subscription events keep their credit grant and end-of-day expiry", () => {
  const { provider } = makeProvider();
  const body = {
    eventType: "subscription.activated",
    eventId: "SUBPAY_1",
    storeId: "STO_1",
    mode: "test",
    data: {
      orderId: "ORD_SUB",
      paymentId: "PAY_SUB",
      currentPeriodEnd: "2026-05-01",
      merchantProvidedBuyerIdentity: "hum_1",
      orderMetadata: {
        subscription_id: "sub_1",
        credits: "4000",
        environment: "uat",
      },
    },
  };
  const parsed = provider.verifyAndParseWebhook(Buffer.from(JSON.stringify(body)), {
    "x-waffo-signature": "sig",
  });
  assert.equal(parsed.ok, true);
  if (!parsed.ok || parsed.event.type !== "subscription.grant") return;
  assert.equal(parsed.event.dedupeKey, "subscription.activated:SUBPAY_1");
  assert.equal(parsed.event.ownerId, "hum_1");
  assert.equal(parsed.event.points, "4000");
  assert.equal(parsed.event.environment, "uat");
  assert.equal(parsed.event.expiresAt, "2026-05-01T23:59:59.999Z");
  assert.equal(parsed.event.topupId, "sub_1");
  assert.equal(parsed.event.reason, "waffo-sub:ORD_SUB");
});

test("Waffo webhook rejects bad signatures and wrong store/mode", () => {
  const { provider, calls } = makeProvider(() => {
    throw new Error("bad signature");
  });
  assert.deepEqual(provider.verifyAndParseWebhook(Buffer.from("{}"), {}), {
    ok: false,
    status: 401,
    error: "missing_signature",
  });
  assert.deepEqual(provider.verifyAndParseWebhook(Buffer.from("{}"), { "x-waffo-signature": "bad" }), {
    ok: false,
    status: 401,
    error: "invalid_signature",
  });

  const wrongStore = makeProvider(() => ({
    eventType: "order.completed",
    eventId: "E1",
    storeId: "STO_other",
    mode: "test",
    data: {},
  } as never));
  assert.deepEqual(
    wrongStore.provider.verifyAndParseWebhook(Buffer.from("{}"), { "x-waffo-signature": "sig" }),
    { ok: false, status: 403, error: "store_or_mode_mismatch" },
  );
  assert.equal(calls.length, 0);
});
