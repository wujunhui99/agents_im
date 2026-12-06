import "dotenv/config";
import express from "express";
import { randomUUID } from "node:crypto";
import { readFileSync, writeFileSync, existsSync, mkdirSync } from "node:fs";
import { verifyWebhook } from "@waffo/pancake-ts";
import { client, storeId } from "./client.js";

const PORT = Number(process.env.PORT || 8787);
const PRODUCT_ID = process.env.WAFFO_PRODUCT_ID || "PROD_25HcDbzbecEpeF9vAC8aaU";
const WEBHOOK_ENV = (process.env.WAFFO_WEBHOOK_ENV || "test") as "test" | "prod";
const CREDIT_ADMIN_URL = process.env.CREDIT_ADMIN_URL || "http://127.0.0.1:18092";
const CREDIT_ADMIN_URL_UAT = process.env.CREDIT_ADMIN_URL_UAT || CREDIT_ADMIN_URL;
const CREDIT_ADMIN_TOKEN = process.env.CREDIT_ADMIN_TOKEN || "";
const DATA_DIR = process.env.DATA_DIR || "./data";
const TOPUPS_FILE = `${DATA_DIR}/topups.json`;
const EVENTS_FILE = `${DATA_DIR}/events.json`;

type Topup = {
  id: string;
  buyerIdentity: string;
  buyerEmail: string;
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
    const creditAmount = String(req.body?.credit_amount || "10").trim();
    const environment = req.body?.environment === "uat" ? "uat" : "prod";
    if (!buyerIdentity) return res.status(400).json({ error: "buyer_identity is required" });
    if (!/^\d+(\.\d{1,2})?$/.test(creditAmount)) return res.status(400).json({ error: "invalid credit_amount" });

    const id = `topup_${randomUUID().replaceAll("-", "")}`;
    const result = await client.checkout.authenticated.create({
      productId: PRODUCT_ID,
      currency: "USD",
      buyerIdentity,
      buyerEmail: buyerEmail || undefined,
      metadata: { topup_id: id },
      expiresInSeconds: Number(process.env.CHECKOUT_EXPIRES_SECONDS || 7200),
      successUrl: process.env.SUCCESS_URL || "http://localhost:8788/payment/success",
    });
    const topup: Topup = {
      id, buyerIdentity, buyerEmail, creditAmount, environment, status: "pending",
      checkoutUrl: result.checkoutUrl, expiresAt: result.expiresAt, createdAt: new Date().toISOString(),
    };
    topups.push(topup);
    save(TOPUPS_FILE, topups);
    res.json({ topup_id: id, checkout_url: result.checkoutUrl, expires_at: result.expiresAt });
  } catch (error) {
    console.error("checkout failed", error);
    res.status(502).json({ error: "checkout_failed" });
  }
});

app.get("/api/payments/topups/:id", (req, res) => {
  const topup = topups.find((t) => t.id === req.params.id);
  if (!topup) return res.status(404).json({ error: "not_found" });
  res.json(topup);
});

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
        const creditBase = topup.environment === "uat" ? CREDIT_ADMIN_URL_UAT : CREDIT_ADMIN_URL;
        const grant = await fetch(`${creditBase}/admin/credit/grant`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-Admin-Token": CREDIT_ADMIN_TOKEN },
          body: JSON.stringify({
            owner_type: "user",
            owner_id: topup.buyerIdentity,
            amount: topup.creditAmount,
            grant_kind: "expiring",
            expires_in_days: 28,
            currency: "USD",
            reason: `waffo:${event.data.orderId}`,
            idempotency_key: `waffo:${event.eventId}`,
          }),
        });
        if (!grant.ok) {
          console.error("credit grant failed", grant.status, await grant.text());
          return res.sendStatus(503);
        }
        topup.status = "completed";
        topup.orderId = event.data.orderId;
        topup.paymentId = event.data.paymentId;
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
