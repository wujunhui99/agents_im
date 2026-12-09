import "dotenv/config";
import express from "express";
import { randomUUID } from "node:crypto";
import { readFileSync, writeFileSync, existsSync, mkdirSync } from "node:fs";
import { TaxCategory, verifyWebhook } from "@waffo/pancake-ts";
import { client, storeId } from "./client.js";
import {
  TOPUP_MIN_USD,
  creditPointsPerUsdFromEnv,
  maxTopUpUsdFromEnv,
  resolveTopUpAmount,
  topUpExpiresAt,
} from "./amount.js";

const PORT = Number(process.env.PORT || 8787);
const PRODUCT_ID = process.env.WAFFO_PRODUCT_ID || "PROD_25HcDbzbecEpeF9vAC8aaU";
const SUBSCRIPTION_PRODUCTS: Record<string, { productId: string; credits: number; priceUsd: string }> = {
  starter: {
    productId: process.env.WAFFO_SUBSCRIPTION_STARTER_ID || "PROD_5suiuBQBrDV9c2GV2AkCAs",
    credits: 4000,
    priceUsd: "19.90",
  },
  pro: {
    productId: process.env.WAFFO_SUBSCRIPTION_PRO_ID || "PROD_3LC05KYOjPZfAf52av9Q0a",
    credits: 12000,
    priceUsd: "59.90",
  },
};
/** Upper bound for a single custom top-up; override with MAX_TOPUP_USD. */
const MAX_TOPUP_USD = maxTopUpUsdFromEnv(process.env.MAX_TOPUP_USD);
const CREDIT_POINTS_PER_USD = creditPointsPerUsdFromEnv(process.env.CREDIT_POINTS_PER_USD);
const WEBHOOK_ENV = (process.env.WAFFO_WEBHOOK_ENV || "test") as "test" | "prod";
const CREDIT_ADMIN_URL = process.env.CREDIT_ADMIN_URL || "http://127.0.0.1:18092";
const CREDIT_ADMIN_URL_UAT = process.env.CREDIT_ADMIN_URL_UAT || CREDIT_ADMIN_URL;
const CREDIT_ADMIN_TOKEN = process.env.CREDIT_ADMIN_TOKEN || "";
const DATA_DIR = process.env.DATA_DIR || "./data";
const TOPUPS_FILE = `${DATA_DIR}/topups.json`;
const EVENTS_FILE = `${DATA_DIR}/events.json`;

const SUCCESS_URLS: Record<"uat" | "prod", string> = {
  uat: process.env.SUCCESS_URL_UAT || "https://uat.agtim.xyz/me/credit",
  prod: process.env.SUCCESS_URL_PROD || "https://agtim.xyz/me/credit",
};

/** Origin wins over the request body so a cached old bundle cannot cross the environments. */
function successUrlFor(req: express.Request, environment: "uat" | "prod"): string {
  const origin = req.get("origin")?.trim();
  if (origin === "https://uat.agtim.xyz") return SUCCESS_URLS.uat;
  if (origin === "https://agtim.xyz") return SUCCESS_URLS.prod;
  return SUCCESS_URLS[environment];
}

type Topup = {
  id: string;
  kind: "topup" | "subscription";
  plan?: string;
  buyerIdentity: string;
  buyerEmail: string;
  /** USD charged for this purchase, canonical two-decimal string. */
  amountUsd: string;
  /** Points purchased/granted. Internal credit ledger remains USD: points / configured ratio. */
  creditAmount: string;
  environment: "uat" | "prod";
  status: "pending" | "completed";
  checkoutUrl?: string;
  expiresAt?: string;
  orderId?: string;
  paymentId?: string;
  createdAt: string;
  completedAt?: string;
};

function load<T>(file: string, fallback: T): T {
  if (!existsSync(file)) return fallback;
  try { return JSON.parse(readFileSync(file, "utf8")) as T; } catch { return fallback; }
}
function save(file: string, value: unknown) {
  mkdirSync(DATA_DIR, { recursive: true });
  writeFileSync(file, JSON.stringify(value, null, 2));
}
const topups = load<Topup[]>(TOPUPS_FILE, []);
const processed = new Set<string>(load<string[]>(EVENTS_FILE, []));

const app = express();
const allowedOrigins = (process.env.CORS_ORIGIN || "http://localhost:5173").split(",").map((value) => value.trim()).filter(Boolean);
app.use((req, res, next) => {
  const origin = req.headers.origin;
  if (origin && allowedOrigins.includes(origin)) {
    res.setHeader("Access-Control-Allow-Origin", origin);
    res.setHeader("Vary", "Origin");
  }
  res.setHeader("Access-Control-Allow-Headers", "Content-Type, Authorization");
  res.setHeader("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  if (req.method === "OPTIONS") return res.sendStatus(204);
  next();
});

app.get("/healthz", (_req, res) => res.json({ ok: true, storeId, env: WEBHOOK_ENV }));

app.post("/api/payments/checkout", express.json(), async (req, res) => {
  try {
    const buyerIdentity = String(req.body?.buyer_identity || "").trim();
    const buyerEmail = String(req.body?.buyer_email || "").trim();
    const environment = req.body?.environment === "uat" ? "uat" : "prod";
    if (!buyerIdentity) return res.status(400).json({ error: "buyer_identity is required" });

    // The server owns the charge: the browser sends a USD amount, and the
    // metadata/points granted later come from this validated value.
    const amount = resolveTopUpAmount(req.body, {
      minUsd: TOPUP_MIN_USD,
      maxUsd: MAX_TOPUP_USD,
      creditPointsPerUsd: CREDIT_POINTS_PER_USD,
    });
    if (!amount.ok) {
      return res.status(400).json({
        error: "invalid_amount_usd",
        reason: amount.reason,
        min_usd: TOPUP_MIN_USD,
        max_usd: MAX_TOPUP_USD,
      });
    }
    const { amountUsd, points } = amount.value;

    const id = `topup_${randomUUID().replaceAll("-", "")}`;
    // One reusable fixed-price product, with the actual charge supplied per
    // session through Waffo's priceSnapshot override.
    const result = await client.checkout.createSession({
      productId: PRODUCT_ID,
      currency: "USD",
      priceSnapshot: { amount: amountUsd, taxCategory: TaxCategory.DigitalGoods },
      buyerEmail: buyerEmail || undefined,
      metadata: {
        topup_id: id,
        buyer_identity: buyerIdentity,
        credit_amount: String(points),
        amount_usd: amountUsd,
        environment,
      },
      expiresInSeconds: Number(process.env.CHECKOUT_EXPIRES_SECONDS || 7200),
      successUrl: successUrlFor(req, environment),
    });
    const topup: Topup = {
      id, kind: "topup", buyerIdentity, buyerEmail, amountUsd, creditAmount: String(points),
      environment, status: "pending",
      checkoutUrl: result.checkoutUrl, expiresAt: result.expiresAt, createdAt: new Date().toISOString(),
    };
    topups.push(topup);
    save(TOPUPS_FILE, topups);
    res.json({
      topup_id: id,
      checkout_url: result.checkoutUrl,
      expires_at: result.expiresAt,
      amount_usd: amountUsd,
      credit_amount: String(points),
    });
  } catch (error) {
    console.error("checkout failed", error);
    res.status(502).json({ error: "checkout_failed" });
  }
});

app.post("/api/payments/subscription", express.json(), async (req, res) => {
  try {
    const buyerIdentity = String(req.body?.buyer_identity || "").trim();
    const buyerEmail = String(req.body?.buyer_email || "").trim();
    const plan = String(req.body?.plan || "").trim().toLowerCase();
    const environment = req.body?.environment === "uat" ? "uat" : "prod";
    const selected = SUBSCRIPTION_PRODUCTS[plan];
    if (!buyerIdentity) return res.status(400).json({ error: "buyer_identity is required" });
    if (!selected) return res.status(400).json({ error: "invalid plan" });

    const id = `sub_${randomUUID().replaceAll("-", "")}`;
    // A subscription needs Waffo to know the stable buyer; a top-up does not.
    const result = await client.checkout.authenticated.create({
      productId: selected.productId,
      currency: "USD",
      buyerIdentity,
      buyerEmail: buyerEmail || undefined,
      metadata: {
        subscription_id: id,
        buyer_identity: buyerIdentity,
        plan,
        credits: String(selected.credits),
        environment,
      },
      expiresInSeconds: Number(process.env.CHECKOUT_EXPIRES_SECONDS || 7200),
      successUrl: successUrlFor(req, environment),
    });
    const topup: Topup = {
      id, kind: "subscription", plan, buyerIdentity, buyerEmail,
      amountUsd: selected.priceUsd,
      creditAmount: String(selected.credits), environment, status: "pending",
      checkoutUrl: result.checkoutUrl, expiresAt: result.expiresAt, createdAt: new Date().toISOString(),
    };
    topups.push(topup);
    save(TOPUPS_FILE, topups);
    res.json({ topup_id: id, checkout_url: result.checkoutUrl, expires_at: result.expiresAt });
  } catch (error) {
    console.error("subscription checkout failed", error);
    res.status(502).json({ error: "checkout_failed" });
  }
});

app.get("/api/payments/topups/:id", (req, res) => {
  const topup = topups.find((t) => t.id === req.params.id);
  if (!topup) return res.status(404).json({ error: "not_found" });
  res.json(topup);
});

function endOfDateUTC(date: string): string {
  return new Date(`${date}T23:59:59.999Z`).toISOString();
}

async function grantCredit(input: {
  environment: "uat" | "prod";
  ownerId: string;
  points: string;
  reason: string;
  eventId: string;
  /** Explicit expiry: 36 months for top-ups, period end for subscriptions. */
  expiresAt: string;
}) {
  const creditBase = input.environment === "uat" ? CREDIT_ADMIN_URL_UAT : CREDIT_ADMIN_URL;
  const body: Record<string, unknown> = {
    owner_type: "user",
    owner_id: input.ownerId,
    amount: (Number(input.points) / CREDIT_POINTS_PER_USD).toFixed(2),
    grant_kind: "expiring",
    currency: "USD",
    reason: input.reason,
    idempotency_key: `waffo:${input.eventId}`,
    expires_at: input.expiresAt,
  };
  const grant = await fetch(`${creditBase}/admin/credit/grant`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Admin-Token": CREDIT_ADMIN_TOKEN },
    body: JSON.stringify(body),
  });
  if (!grant.ok) {
    console.error("credit grant failed", grant.status, await grant.text());
    return false;
  }
  return true;
}

app.post("/api/payments/webhook", express.raw({ type: "application/json" }), async (req, res) => {
  const signature = req.get("X-Waffo-Signature");
  if (!signature) return res.sendStatus(401);
  let event: any;
  try {
    event = verifyWebhook(req.body.toString("utf8"), signature, { environment: WEBHOOK_ENV });
  } catch (error) {
    console.warn("webhook signature failed", error);
    return res.sendStatus(401);
  }
  console.log("waffo webhook", event.eventType, event.eventId, event.mode, event.data?.orderMetadata, event.data?.orderId);
  if (event.storeId !== storeId || event.mode !== WEBHOOK_ENV) return res.sendStatus(403);

  const key = `${event.eventType}:${event.eventId}`;
  if (processed.has(key)) return res.sendStatus(200);

  try {
    if (event.eventType === "order.completed") {
      const topupId = event.data?.orderMetadata?.topup_id || event.data?.orderMerchantExternalId;
      if (!topupId) return res.status(400).json({ error: "missing_topup_id" });
      const topup = topups.find((t) => t.id === topupId);
      if (!topup) return res.status(404).json({ error: "topup_not_found" });
      if (topup.status !== "completed") {
        const ok = await grantCredit({
          environment: topup.environment,
          ownerId: topup.buyerIdentity,
          points: topup.creditAmount,
          reason: `waffo:${event.data.orderId}`,
          eventId: event.eventId,
          expiresAt: topUpExpiresAt(),
        });
        if (!ok) return res.sendStatus(503);
        topup.status = "completed";
        topup.orderId = event.data.orderId;
        topup.paymentId = event.data.paymentId;
        topup.completedAt = new Date().toISOString();
        save(TOPUPS_FILE, topups);
      }
    } else if (
      event.eventType === "subscription.activated" ||
      event.eventType === "subscription.payment_succeeded"
    ) {
      const data = event.data || {};
      const metadata = data.orderMetadata || {};
      const ownerId = String(
        data.merchantProvidedBuyerIdentity || metadata.buyer_identity || "",
      ).trim();
      const points = String(metadata.credits || data.productMetadata?.credits || "").trim();
      const periodEnd = String(data.currentPeriodEnd || "").trim();
      if (!ownerId) return res.status(400).json({ error: "missing_buyer_identity" });
      if (!/^\d+$/.test(points)) return res.status(400).json({ error: "missing_credits" });
      if (!periodEnd) return res.status(400).json({ error: "missing_current_period_end" });
      const ok = await grantCredit({
        environment: metadata.environment === "uat" ? "uat" : "prod",
        ownerId,
        points,
        reason: `waffo-sub:${data.orderId || event.eventId}`,
        eventId: event.eventId,
        expiresAt: endOfDateUTC(periodEnd),
      });
      if (!ok) return res.sendStatus(503);
      const subscriptionId = String(metadata.subscription_id || "");
      const topup = topups.find((t) => t.id === subscriptionId);
      if (topup && topup.status !== "completed") {
        topup.status = "completed";
        topup.orderId = data.orderId;
        topup.paymentId = data.paymentId;
        topup.completedAt = new Date().toISOString();
        save(TOPUPS_FILE, topups);
      }
    }
    processed.add(key);
    save(EVENTS_FILE, [...processed]);
    res.sendStatus(200);
  } catch (error) {
    console.error("webhook failed", error);
    res.sendStatus(503);
  }
});

app.get("/payment/success", (_req, res) => res.type("html").send("<h1>Payment complete</h1><p>You can return to Agents IM.</p>"));

app.listen(PORT, () => console.log(`payment-bff listening on :${PORT} store=${storeId} env=${WEBHOOK_ENV}`));
