import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { once } from "node:events";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createCreditGranter, createPaymentApp } from "./app.js";
import { CreemPaymentProvider } from "./providers/creem.js";
import { PaymentRouter } from "./providers/router.js";
import type {
  CreditGrantInput,
  PaymentProvider,
  PaymentProviderName,
  Topup,
} from "./providers/types.js";
import { WaffoPaymentProvider, type WaffoCheckoutClient } from "./providers/waffo.js";

const silentLogger = { log() {}, warn() {}, error() {} };
const CREEM_SECRET = "whsec_test_app_dummy";
const FIXED_NOW = new Date("2026-01-01T00:00:00.000Z");

type Harness = {
  base: string;
  root: string;
  dataDir: string;
  configDir: string;
  grants: CreditGrantInput[];
  close: () => Promise<void>;
};

async function launch(options: {
  providers: Partial<Record<PaymentProviderName, PaymentProvider>>;
  provider?: string;
  now?: Date;
}): Promise<Harness> {
  const root = mkdtempSync(join(tmpdir(), "payment-app-"));
  const dataDir = join(root, "data");
  const configDir = join(root, "config");
  mkdirSync(dataDir, { recursive: true });
  mkdirSync(configDir, { recursive: true });
  if (options.provider !== undefined) {
    writeFileSync(join(configDir, "provider"), options.provider);
  }
  writeFileSync(join(configDir, "strategy"), "single");
  const grants: CreditGrantInput[] = [];
  const router = new PaymentRouter({ providers: options.providers, configDir, defaultProvider: "waffo" });
  const app = createPaymentApp({
    dataDir,
    corsOrigins: ["https://uat.agtim.xyz"],
    successUrls: {
      uat: "https://uat.agtim.xyz/me/credit",
      prod: "https://agtim.xyz/me/credit",
    },
    router,
    creditPointsPerUsd: 200,
    maxTopupUsd: 500,
    checkoutExpiresSeconds: 7200,
    grantCredit: async (grant) => {
      grants.push(grant);
      return true;
    },
    now: () => options.now ?? FIXED_NOW,
    logger: silentLogger,
    waffoStoreId: "STO_test",
    webhookEnv: "test",
  });
  const server = app.listen(0);
  await once(server, "listening");
  const address = server.address() as AddressInfo;
  return {
    base: `http://127.0.0.1:${address.port}`,
    root,
    dataDir,
    configDir,
    grants,
    close: async () => {
      await new Promise<void>((resolve, reject) => server.close((error) => (error ? reject(error) : resolve())));
      rmSync(root, { recursive: true, force: true });
    },
  };
}

function fakeProvider(name: PaymentProviderName): PaymentProvider {
  return {
    name,
    async createTopupCheckout(input) {
      return {
        checkoutUrl: `https://${name}.test/checkout/${input.id}`,
        expiresAt: "2026-01-01T02:00:00.000Z",
        sessionId: `${name}_session_${input.id}`,
      };
    },
    async createSubscriptionCheckout(input) {
      return {
        checkoutUrl: `https://${name}.test/subscription/${input.id}`,
        sessionId: `${name}_sub_session_${input.id}`,
      };
    },
    verifyAndParseWebhook() {
      return { ok: false, status: 401, error: "unused" };
    },
  };
}

function signed(body: string, secret = CREEM_SECRET): string {
  return createHmac("sha256", secret).update(body).digest("hex");
}

function creemFetch(calls: Array<Record<string, unknown>>) {
  return (async (url: string | URL | Request, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body ?? "{}"));
    calls.push({ url: String(url), body });
    return new Response(
      JSON.stringify({
        id: "ch_test",
        checkout_url: `https://creem.io/test/checkout/${body.request_id}`,
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    );
  }) as typeof fetch;
}

function makeCreem(fetchImpl: typeof fetch): CreemPaymentProvider {
  return new CreemPaymentProvider({
    apiKey: "creem_test_app_dummy",
    webhookSecret: CREEM_SECRET,
    productId: "prod_topup",
    subscriptionProductIds: { starter: "prod_starter", pro: "prod_pro" },
    fetchImpl,
  });
}

test("credit granter posts the USD amount and provider-prefixed idempotency key to credit-admin", async () => {
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const fetchImpl = (async (url: string | URL | Request, init?: RequestInit) => {
    calls.push({ url: String(url), init: init ?? {} });
    return new Response(JSON.stringify({ code: "OK" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  }) as typeof fetch;
  const grant = createCreditGranter({
    url: "http://credit.invalid",
    urlUat: "http://credit-uat.invalid",
    token: "credit-admin-test-token",
    pointsPerUsd: 200,
    fetchImpl,
  });

  const granted = await grant({
    environment: "uat",
    ownerId: "hum_test",
    points: "1000",
    reason: "creem:ord_test",
    idempotencyKey: "creem:evt_test_1",
    expiresAt: "2029-01-01T00:00:00.000Z",
  });
  assert.equal(granted, true);
  assert.equal(calls[0].url, "http://credit-uat.invalid/admin/credit/grant");
  assert.equal((calls[0].init.headers as Record<string, string>)["X-Admin-Token"], "credit-admin-test-token");
  assert.deepEqual(JSON.parse(String(calls[0].init.body)), {
    owner_type: "user",
    owner_id: "hum_test",
    amount: "5.00",
    grant_kind: "expiring",
    currency: "USD",
    reason: "creem:ord_test",
    idempotency_key: "creem:evt_test_1",
    expires_at: "2029-01-01T00:00:00.000Z",
  });
});

test("checkout uses the provider in the ConfigMap file, and a hot switch changes the next checkout", async () => {
  const harness = await launch({
    providers: { creem: fakeProvider("creem"), waffo: fakeProvider("waffo") },
    provider: "creem",
  });
  try {
    const request = {
      buyer_identity: "hum_test",
      buyer_email: "buyer@example.test",
      amount_usd: "5.00",
      environment: "uat",
    };
    const firstResponse = await fetch(`${harness.base}/api/payments/checkout`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Origin: "https://uat.agtim.xyz" },
      body: JSON.stringify(request),
    });
    assert.equal(firstResponse.status, 200);
    assert.equal(firstResponse.headers.get("access-control-allow-origin"), "https://uat.agtim.xyz");
    const first = (await firstResponse.json()) as Record<string, string>;
    assert.equal(first.provider, "creem");
    assert.match(first.checkout_url, /^https:\/\/creem\.test\/checkout\/topup_/);
    assert.equal(first.amount_usd, "5.00");
    assert.equal(first.credit_amount, "1000");

    writeFileSync(join(harness.configDir, "provider"), "waffo\n");

    const secondResponse = await fetch(`${harness.base}/api/payments/checkout`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request),
    });
    assert.equal(secondResponse.status, 200);
    const second = (await secondResponse.json()) as Record<string, string>;
    assert.equal(second.provider, "waffo");
    assert.match(second.checkout_url, /^https:\/\/waffo\.test\/checkout\/topup_/);

    const topups = JSON.parse(readFileSync(join(harness.dataDir, "topups.json"), "utf8")) as Topup[];
    assert.equal(topups.length, 2);
    assert.deepEqual(
      topups.map((topup) => topup.provider),
      ["creem", "waffo"],
    );
    assert.equal(topups[0].providerSessionId, `creem_session_${topups[0].id}`);
    assert.equal(topups[0].providerMetadata?.referenceId, "hum_test");
    assert.equal(topups[0].providerMetadata?.credit_amount, "1000");
    assert.equal(topups[0].providerMetadata?.environment, "uat");
    assert.equal(topups[0].kind, "topup");
    assert.equal(topups[0].status, "pending");
  } finally {
    await harness.close();
  }
});

test("an unknown active provider fails loudly instead of silently falling back", async () => {
  const harness = await launch({
    providers: { creem: fakeProvider("creem"), waffo: fakeProvider("waffo") },
    provider: "stripe",
  });
  try {
    const response = await fetch(`${harness.base}/api/payments/checkout`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        buyer_identity: "hum_test",
        amount_usd: "5.00",
        environment: "uat",
      }),
    });
    assert.equal(response.status, 503);
    const body = (await response.json()) as Record<string, string>;
    assert.equal(body.error, "payment_router_config_error");
    assert.match(body.message, /Unsupported payment provider/);

    const health = await fetch(`${harness.base}/healthz`);
    assert.equal(health.status, 200);
    const healthBody = (await health.json()) as Record<string, unknown>;
    assert.equal(healthBody.ok, true);
    assert.equal(healthBody.provider_available, false);
    assert.match(String(healthBody.router_error), /Unsupported payment provider/);
  } finally {
    await harness.close();
  }
});

test("a Creem webhook still completes an old Creem checkout after switching to Waffo, with idempotency", async () => {
  const calls: Array<Record<string, unknown>> = [];
  const creem = makeCreem(creemFetch(calls));
  const harness = await launch({
    providers: { creem, waffo: fakeProvider("waffo") },
    provider: "creem",
  });
  try {
    const checkoutResponse = await fetch(`${harness.base}/api/payments/checkout`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        buyer_identity: "hum_test",
        buyer_email: "buyer@example.test",
        amount_usd: "5.00",
        environment: "uat",
      }),
    });
    assert.equal(checkoutResponse.status, 200);
    const checkout = (await checkoutResponse.json()) as Record<string, string>;
    assert.equal(checkout.provider, "creem");
    assert.equal(calls.length, 1);
    assert.equal((calls[0].body as Record<string, unknown>).custom_price, 500);

    // The active provider is now Waffo. A Creem endpoint webhook for the older
    // checkout must still be verified by Creem and completed.
    writeFileSync(join(harness.configDir, "provider"), "waffo\n");

    const eventBody = JSON.stringify({
      id: "evt_test_1",
      eventType: "checkout.completed",
      created_at: 1767225600000,
      object: {
        id: "ch_test",
        object: "checkout",
        request_id: checkout.topup_id,
        status: "completed",
        metadata: {
          topup_id: checkout.topup_id,
          buyer_identity: "hum_test",
          credit_amount: "1000",
          amount_usd: "5.00",
          environment: "uat",
        },
        order: { id: "ord_test", transaction: "tran_test", status: "paid" },
        mode: "test",
      },
    });
    const webhook = () =>
      fetch(`${harness.base}/api/payments/webhook/creem`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "creem-signature": signed(eventBody),
        },
        body: eventBody,
      });

    assert.equal((await webhook()).status, 200);
    assert.equal(harness.grants.length, 1);
    assert.deepEqual(harness.grants[0], {
      environment: "uat",
      ownerId: "hum_test",
      points: "1000",
      reason: "creem:ord_test",
      idempotencyKey: "creem:evt_test_1",
      expiresAt: "2029-01-01T00:00:00.000Z",
    });

    // Replayed delivery: processed events.json suppresses a second grant.
    assert.equal((await webhook()).status, 200);
    assert.equal(harness.grants.length, 1);

    const topups = JSON.parse(readFileSync(join(harness.dataDir, "topups.json"), "utf8")) as Topup[];
    assert.equal(topups[0].status, "completed");
    assert.equal(topups[0].orderId, "ord_test");
    assert.equal(topups[0].paymentId, "tran_test");
    assert.equal(topups[0].completedAt, FIXED_NOW.toISOString());
    const events = JSON.parse(readFileSync(join(harness.dataDir, "events.json"), "utf8")) as string[];
    assert.ok(events.includes("creem:evt_test_1"));
  } finally {
    await harness.close();
  }
});

test("Creem subscription checkout.completed does not grant; subscription.paid grants once for the period", async () => {
  const calls: Array<Record<string, unknown>> = [];
  const creem = makeCreem(creemFetch(calls));
  const harness = await launch({ providers: { creem }, provider: "creem" });
  try {
    const checkoutResponse = await fetch(`${harness.base}/api/payments/subscription`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        buyer_identity: "hum_test",
        buyer_email: "buyer@example.test",
        plan: "starter",
        environment: "uat",
      }),
    });
    assert.equal(checkoutResponse.status, 200);
    const checkout = (await checkoutResponse.json()) as Record<string, string>;
    assert.equal(checkout.provider, "creem");
    const subscriptionId = checkout.topup_id;
    assert.match(subscriptionId, /^sub_/);
    const subscriptionRequest = calls[0].body as Record<string, unknown>;
    assert.equal(subscriptionRequest.product_id, "prod_starter");
    assert.equal("custom_price" in subscriptionRequest, false);
    const metadata = subscriptionRequest.metadata as Record<string, string>;
    assert.equal(metadata.subscription_id, subscriptionId);
    assert.equal(metadata.credit_amount, "4000");

    const checkoutCompleted = JSON.stringify({
      id: "evt_sub_checkout_1",
      eventType: "checkout.completed",
      object: {
        id: "ch_test",
        request_id: subscriptionId,
        metadata: { topup_id: subscriptionId, environment: "uat" },
        order: { id: "ord_sub_1", transaction: "tran_sub_1" },
        subscription: { id: "sub_creem_1" },
        status: "completed",
      },
    });
    const first = await fetch(`${harness.base}/api/payments/webhook/creem`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "creem-signature": signed(checkoutCompleted) },
      body: checkoutCompleted,
    });
    assert.equal(first.status, 200);
    assert.equal(harness.grants.length, 0);

    const periodEnd = "2026-04-01T00:00:00.000Z";
    const subscriptionPaid = JSON.stringify({
      id: "evt_sub_paid_1",
      eventType: "subscription.paid",
      object: {
        id: "sub_creem_1",
        metadata: {
          buyer_identity: "hum_test",
          subscription_id: subscriptionId,
          credit_amount: "4000",
          environment: "uat",
        },
        current_period_end_date: periodEnd,
        last_transaction_id: "tran_sub_1",
        last_transaction: { id: "tran_sub_1", period_end: Date.parse(periodEnd) },
        status: "active",
      },
    });
    const paid = () =>
      fetch(`${harness.base}/api/payments/webhook/creem`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "creem-signature": signed(subscriptionPaid) },
        body: subscriptionPaid,
      });
    assert.equal((await paid()).status, 200);
    assert.equal(harness.grants.length, 1);
    assert.deepEqual(harness.grants[0], {
      environment: "uat",
      ownerId: "hum_test",
      points: "4000",
      reason: "creem-sub:sub_creem_1",
      idempotencyKey: "creem:evt_sub_paid_1",
      expiresAt: periodEnd,
    });
    assert.equal((await paid()).status, 200);
    assert.equal(harness.grants.length, 1);

    const topups = JSON.parse(readFileSync(join(harness.dataDir, "topups.json"), "utf8")) as Topup[];
    assert.equal(topups[0].kind, "subscription");
    assert.equal(topups[0].status, "completed");
    assert.equal(topups[0].paymentId, "tran_sub_1");
  } finally {
    await harness.close();
  }
});

test("the legacy Waffo webhook endpoint still grants credits through the Waffo provider", async () => {
  const calls: Array<{ kind: string; params: Record<string, unknown> }> = [];
  const client: WaffoCheckoutClient = {
    checkout: {
      async createSession(params) {
        calls.push({ kind: "topup", params });
        return { sessionId: "waffo_sess_1", checkoutUrl: "https://waffo.test/checkout/1", expiresAt: "2026-01-01T02:00:00.000Z" };
      },
      authenticated: {
        async create(params) {
          calls.push({ kind: "subscription", params });
          return { sessionId: "waffo_sess_sub", checkoutUrl: "https://waffo.test/sub/1" };
        },
      },
    },
  };
  const waffo = new WaffoPaymentProvider({
    client,
    storeId: "STO_test",
    productId: "PROD_topup",
    subscriptionProductIds: { starter: "PROD_starter", pro: "PROD_pro" },
    webhookEnv: "test",
    verify: (payload) => JSON.parse(payload) as never,
  });
  const harness = await launch({ providers: { waffo }, provider: "waffo" });
  try {
    const checkoutResponse = await fetch(`${harness.base}/api/payments/checkout`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        buyer_identity: "hum_waffo",
        buyer_email: "buyer@example.test",
        amount_usd: "5.00",
        environment: "uat",
      }),
    });
    assert.equal(checkoutResponse.status, 200);
    const checkout = (await checkoutResponse.json()) as Record<string, string>;
    assert.equal(checkout.provider, "waffo");
    assert.equal(calls[0].kind, "topup");
    assert.equal((calls[0].params.priceSnapshot as Record<string, string>).amount, "5.00");

    const body = JSON.stringify({
      eventType: "order.completed",
      eventId: "EVT_WAFFO_1",
      storeId: "STO_test",
      mode: "test",
      data: {
        orderId: "ORD_WAFFO",
        paymentId: "PAY_WAFFO",
        orderMetadata: { topup_id: checkout.topup_id, environment: "uat" },
      },
    });
    const response = await fetch(`${harness.base}/api/payments/webhook`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "x-waffo-signature": "test-signature" },
      body,
    });
    assert.equal(response.status, 200);
    assert.equal(harness.grants.length, 1);
    assert.equal(harness.grants[0].idempotencyKey, "waffo:EVT_WAFFO_1");
    assert.equal(harness.grants[0].reason, "waffo:ORD_WAFFO");
    assert.equal(harness.grants[0].ownerId, "hum_waffo");
    assert.equal(harness.grants[0].points, "1000");

    const replay = await fetch(`${harness.base}/api/payments/webhook`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "x-waffo-signature": "test-signature" },
      body,
    });
    assert.equal(replay.status, 200);
    assert.equal(harness.grants.length, 1);
  } finally {
    await harness.close();
  }
});
