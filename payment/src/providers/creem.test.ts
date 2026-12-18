import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { test } from "node:test";
import {
  CreemPaymentProvider,
  type CreemProviderOptions,
} from "./creem.js";
import type { ProviderCheckoutInput } from "./types.js";

const SECRET = "whsec_test_unit_dummy";

function provider(overrides: Partial<CreemProviderOptions> = {}) {
  return new CreemPaymentProvider({
    apiKey: "creem_test_unit_dummy",
    webhookSecret: SECRET,
    productId: "prod_topup",
    subscriptionProductIds: { starter: "prod_starter", pro: "prod_pro" },
    ...overrides,
  });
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
      referenceId: "hum_1",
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

function fakeFetch(responseBody: unknown, status = 200) {
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const fetchImpl = (async (url: string | URL | Request, init?: RequestInit) => {
    calls.push({ url: String(url), init: init ?? {} });
    return new Response(JSON.stringify(responseBody), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }) as typeof fetch;
  return { fetchImpl, calls };
}

function signed(body: string, secret = SECRET) {
  return createHmac("sha256", secret).update(body).digest("hex");
}

test("Creem top-up checkout posts the documented one-time body", async () => {
  const { fetchImpl, calls } = fakeFetch({
    id: "ch_1",
    checkout_url: "https://creem.io/test/checkout/ch_1",
    status: "pending",
  });
  const creem = provider({ fetchImpl });

  const result = await creem.createTopupCheckout(input());

  assert.deepEqual(result, {
    checkoutUrl: "https://creem.io/test/checkout/ch_1",
    expiresAt: undefined,
    sessionId: "ch_1",
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, "https://test-api.creem.io/v1/checkouts");
  assert.equal(calls[0].init.method, "POST");
  assert.equal((calls[0].init.headers as Record<string, string>)["x-api-key"], "creem_test_unit_dummy");
  const body = JSON.parse(String(calls[0].init.body));
  assert.deepEqual(body, {
    request_id: "topup_1",
    product_id: "prod_topup",
    units: 1,
    custom_price: 500,
    customer: { email: "buyer@example.test" },
    success_url: "https://uat.agtim.xyz/me/credit",
    metadata: input().metadata,
  });
});

test("Creem subscription checkout uses the plan product and never sends custom_price", async () => {
  const { fetchImpl, calls } = fakeFetch({
    id: "ch_sub_1",
    checkout_url: "https://creem.io/test/checkout/ch_sub_1",
  });
  const creem = provider({ fetchImpl });
  const subscriptionInput = input({
    id: "sub_1",
    amountUsd: "19.90",
    cents: 1990,
    creditAmount: "4000",
    plan: "starter",
    metadata: {
      referenceId: "hum_1",
      topup_id: "sub_1",
      subscription_id: "sub_1",
      buyer_identity: "hum_1",
      plan: "starter",
      credits: "4000",
      credit_amount: "4000",
      amount_usd: "19.90",
      environment: "uat",
    },
  });

  await creem.createSubscriptionCheckout(subscriptionInput);
  const body = JSON.parse(String(calls[0].init.body));
  assert.equal(body.product_id, "prod_starter");
  assert.equal(body.request_id, "sub_1");
  assert.equal(body.units, 1);
  assert.equal("custom_price" in body, false);
  assert.deepEqual(body.metadata, subscriptionInput.metadata);
});

test("Creem refuses a non-test API base URL", () => {
  assert.throws(
    () => provider({ apiBaseUrl: "https://api.creem.io" }),
    /test API/,
  );
  assert.throws(
    () => provider({ apiBaseUrl: "http://test-api.creem.io" }),
    /test API/,
  );
});

test("Creem checkout surfaces the upstream message without the API key", async () => {
  const { fetchImpl } = fakeFetch({ message: "product not found", code: "reference_not_found" }, 404);
  const creem = provider({ fetchImpl });

  await assert.rejects(
    () => creem.createTopupCheckout(input()),
    (error: unknown) => {
      const message = (error as Error).message;
      assert.match(message, /product not found/);
      assert.equal(message.includes("creem_test_unit_dummy"), false);
      return true;
    },
  );
});

test("Creem checkout.completed webhook is verified with HMAC over the raw body", () => {
  const body = JSON.stringify({
    id: "evt_checkout_1",
    eventType: "checkout.completed",
    created_at: 1728734327412,
    object: {
      id: "ch_1",
      object: "checkout",
      request_id: "topup_1",
      status: "completed",
      metadata: { topup_id: "topup_1", environment: "uat" },
      order: { id: "ord_1", transaction: "tran_1", status: "paid" },
      mode: "test",
    },
  });
  const creem = provider();

  const parsed = creem.verifyAndParseWebhook(Buffer.from(body), {
    "creem-signature": signed(body),
  });
  assert.equal(parsed.ok, true);
  if (!parsed.ok) return;
  assert.deepEqual(parsed.event, {
    provider: "creem",
    type: "topup.completed",
    dedupeKey: "creem:evt_checkout_1",
    eventType: "checkout.completed",
    eventId: "evt_checkout_1",
    topupId: "topup_1",
    orderId: "ord_1",
    paymentId: "tran_1",
    reason: "creem:ord_1",
  });

  assert.deepEqual(
    creem.verifyAndParseWebhook(Buffer.from(body), { "creem-signature": "0".repeat(64) }),
    { ok: false, status: 401, error: "invalid_signature" },
  );
  assert.deepEqual(
    creem.verifyAndParseWebhook(Buffer.from(`${body} `), { "creem-signature": signed(body) }),
    { ok: false, status: 401, error: "invalid_signature" },
  );
  assert.deepEqual(
    creem.verifyAndParseWebhook(Buffer.from(body), {}),
    { ok: false, status: 401, error: "missing_signature" },
  );
});

test("Creem subscription.paid reads metadata and current period end from object", () => {
  const periodEnd = "2026-05-01T00:00:00.000Z";
  const body = JSON.stringify({
    id: "evt_sub_paid_1",
    eventType: "subscription.paid",
    created_at: 1728734327355,
    object: {
      id: "sub_creem_1",
      object: "subscription",
      status: "active",
      metadata: {
        buyer_identity: "hum_1",
        subscription_id: "sub_topup_1",
        credit_amount: "4000",
        environment: "uat",
      },
      current_period_end_date: periodEnd,
      last_transaction_id: "tran_2",
      last_transaction: { id: "tran_2", period_end: 1777593600000 },
      mode: "test",
    },
  });
  const creem = provider();
  const parsed = creem.verifyAndParseWebhook(Buffer.from(body), {
    "creem-signature": signed(body),
  });
  assert.equal(parsed.ok, true);
  if (!parsed.ok) return;
  assert.equal(parsed.event.type, "subscription.grant");
  if (parsed.event.type !== "subscription.grant") return;
  assert.equal(parsed.event.dedupeKey, "creem:evt_sub_paid_1");
  assert.equal(parsed.event.ownerId, "hum_1");
  assert.equal(parsed.event.points, "4000");
  assert.equal(parsed.event.environment, "uat");
  assert.equal(parsed.event.expiresAt, periodEnd);
  assert.equal(parsed.event.topupId, "sub_topup_1");
  assert.equal(parsed.event.paymentId, "tran_2");
});

test("Creem rejects malformed webhook payloads and ignores other event types", () => {
  const creem = provider();

  const missing = JSON.stringify({ id: "evt_missing", eventType: "checkout.completed", object: {} });
  assert.deepEqual(
    creem.verifyAndParseWebhook(Buffer.from(missing), { "creem-signature": signed(missing) }),
    { ok: false, status: 400, error: "missing_topup_id" },
  );

  const noCredits = JSON.stringify({
    id: "evt_sub_bad",
    eventType: "subscription.paid",
    object: { metadata: { buyer_identity: "hum_1" } },
  });
  assert.deepEqual(
    creem.verifyAndParseWebhook(Buffer.from(noCredits), { "creem-signature": signed(noCredits) }),
    { ok: false, status: 400, error: "missing_credits" },
  );

  const other = JSON.stringify({ id: "evt_other", eventType: "subscription.canceled", object: {} });
  const parsed = creem.verifyAndParseWebhook(Buffer.from(other), {
    "creem-signature": signed(other),
  });
  assert.equal(parsed.ok, true);
  if (parsed.ok) {
    assert.equal(parsed.event.type, "ignored");
    assert.equal(parsed.event.dedupeKey, "creem:evt_other");
  }
});
