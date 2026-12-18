import express from "express";
import { randomUUID } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import {
  TOPUP_MIN_USD,
  resolveTopUpAmount,
  topUpExpiresAt,
} from "./amount.js";
import { CreemConfigError } from "./providers/creem.js";
import {
  PaymentProviderUnavailableError,
  PaymentRouterConfigError,
  type PaymentRouter,
} from "./providers/router.js";
import {
  SUBSCRIPTION_PLANS,
  isSubscriptionPlanId,
  type CreditGranter,
  type NormalizedWebhookEvent,
  type PaymentEnvironment,
  type PaymentProvider,
  type PaymentProviderName,
  type Topup,
} from "./providers/types.js";
import { WaffoConfigError } from "./providers/waffo.js";

export type PaymentAppLogger = Pick<Console, "log" | "warn" | "error">;

export type PaymentAppOptions = {
  dataDir: string;
  corsOrigins: string[];
  successUrls: Record<PaymentEnvironment, string>;
  router: PaymentRouter;
  creditPointsPerUsd: number;
  maxTopupUsd: number;
  checkoutExpiresSeconds: number;
  grantCredit: CreditGranter;
  now?: () => Date;
  logger?: PaymentAppLogger;
  /** Read-only extras for /healthz (kept for backward compatibility). */
  waffoStoreId?: string;
  webhookEnv?: string;
};

export function createCreditGranter(options: {
  url: string;
  urlUat: string;
  token: string;
  pointsPerUsd: number;
  fetchImpl?: typeof fetch;
  logger?: PaymentAppLogger;
}): CreditGranter {
  const fetchImpl = options.fetchImpl ?? fetch;
  const logger = options.logger ?? console;
  return async (input) => {
    const base = (input.environment === "uat" ? options.urlUat : options.url).replace(/\/+$/, "");
    const body = {
      owner_type: "user",
      owner_id: input.ownerId,
      amount: (Number(input.points) / options.pointsPerUsd).toFixed(2),
      grant_kind: "expiring",
      currency: "USD",
      reason: input.reason,
      idempotency_key: input.idempotencyKey,
      expires_at: input.expiresAt,
    };
    try {
      const response = await fetchImpl(`${base}/admin/credit/grant`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Admin-Token": options.token },
        body: JSON.stringify(body),
      });
      if (!response.ok) {
        logger.error("credit grant failed", response.status);
        return false;
      }
      return true;
    } catch (error) {
      logger.error("credit grant request failed", (error as Error).message);
      return false;
    }
  };
}

function loadJson<T>(file: string, fallback: T): T {
  if (!existsSync(file)) return fallback;
  try {
    return JSON.parse(readFileSync(file, "utf8")) as T;
  } catch {
    return fallback;
  }
}

function saveJson(file: string, value: unknown) {
  mkdirSync(dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, JSON.stringify(value, null, 2));
  renameSync(tmp, file);
}

function errorStatus(error: unknown): number {
  if (
    error instanceof PaymentRouterConfigError ||
    error instanceof PaymentProviderUnavailableError ||
    error instanceof CreemConfigError ||
    error instanceof WaffoConfigError
  ) {
    return 503;
  }
  return 502;
}

function errorCode(error: unknown): string {
  if (error instanceof PaymentRouterConfigError) return "payment_router_config_error";
  if (error instanceof PaymentProviderUnavailableError) return "payment_provider_unavailable";
  if (error instanceof CreemConfigError || error instanceof WaffoConfigError) {
    return "payment_provider_config_error";
  }
  return "checkout_failed";
}

export function createPaymentApp(options: PaymentAppOptions): express.Express {
  const logger = options.logger ?? console;
  const now = options.now ?? (() => new Date());
  const dataDir = options.dataDir;
  const topupsFile = join(dataDir, "topups.json");
  const eventsFile = join(dataDir, "events.json");

  const topups: Topup[] = loadJson<Topup[]>(topupsFile, []).map((topup) => ({
    ...topup,
    // Legacy records predate the provider field and were all Waffo.
    provider: topup.provider ?? "waffo",
  }));
  const processed = new Set<string>(loadJson<string[]>(eventsFile, []));
  const inFlight = new Set<string>();

  const saveTopups = () => saveJson(topupsFile, topups);
  const saveEvents = () => saveJson(eventsFile, [...processed]);

  function successUrlFor(req: express.Request, environment: PaymentEnvironment): string {
    const origin = req.get("origin")?.trim();
    if (origin === "https://uat.agtim.xyz") return options.successUrls.uat;
    if (origin === "https://agtim.xyz") return options.successUrls.prod;
    return options.successUrls[environment];
  }

  function sendCheckoutError(res: express.Response, error: unknown, context: string) {
    const status = errorStatus(error);
    const code = errorCode(error);
    if (status === 503) {
      logger.error(`${context} unavailable`, code, (error as Error).message);
    } else {
      logger.error(`${context} failed`, error);
    }
    const body: Record<string, unknown> = { error: code };
    if (status === 503) {
      // Provider/router errors are constructed without credentials. Returning
      // the message makes a missing key or invalid ConfigMap value actionable.
      body.message = (error as Error).message;
    }
    res.status(status).json(body);
  }

  const app = express();
  const allowedOrigins = options.corsOrigins;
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

  app.get("/healthz", (_req, res) => {
    const inspection = options.router.inspect();
    res.json({
      ok: true,
      storeId: options.waffoStoreId ?? "",
      env: options.webhookEnv ?? "",
      provider: inspection.provider,
      strategy: inspection.strategy,
      config_source: inspection.source,
      provider_available: inspection.available,
      ...(inspection.error ? { router_error: inspection.error } : {}),
    });
  });

  app.post("/api/payments/checkout", express.json(), async (req, res) => {
    const buyerIdentity = String(req.body?.buyer_identity || "").trim();
    const buyerEmail = String(req.body?.buyer_email || "").trim();
    const environment: PaymentEnvironment = req.body?.environment === "uat" ? "uat" : "prod";
    if (!buyerIdentity) return res.status(400).json({ error: "buyer_identity is required" });

    const amount = resolveTopUpAmount(req.body, {
      minUsd: TOPUP_MIN_USD,
      maxUsd: options.maxTopupUsd,
      creditPointsPerUsd: options.creditPointsPerUsd,
    });
    if (!amount.ok) {
      return res.status(400).json({
        error: "invalid_amount_usd",
        reason: amount.reason,
        min_usd: TOPUP_MIN_USD,
        max_usd: options.maxTopupUsd,
      });
    }
    const { amountUsd, points, cents } = amount.value;

    let resolved: ReturnType<PaymentRouter["resolve"]>;
    try {
      resolved = options.router.resolve();
    } catch (error) {
      return sendCheckoutError(res, error, "checkout");
    }
    const providerName = resolved.providerName;
    const id = `topup_${randomUUID().replaceAll("-", "")}`;
    const metadata: Record<string, string> = {
      referenceId: buyerIdentity,
      topup_id: id,
      buyer_identity: buyerIdentity,
      credit_amount: String(points),
      amount_usd: amountUsd,
      environment,
    };
    try {
      const result = await resolved.provider.createTopupCheckout({
        id,
        buyerIdentity,
        buyerEmail,
        environment,
        successUrl: successUrlFor(req, environment),
        expiresInSeconds: options.checkoutExpiresSeconds,
        metadata,
        amountUsd,
        cents,
        creditAmount: String(points),
      });
      const topup: Topup = {
        id,
        kind: "topup",
        buyerIdentity,
        buyerEmail,
        amountUsd,
        creditAmount: String(points),
        environment,
        status: "pending",
        checkoutUrl: result.checkoutUrl,
        expiresAt: result.expiresAt,
        createdAt: now().toISOString(),
        provider: providerName,
        providerSessionId: result.sessionId,
        providerMetadata: metadata,
      };
      topups.push(topup);
      saveTopups();
      res.json({
        topup_id: id,
        checkout_url: result.checkoutUrl,
        expires_at: result.expiresAt,
        amount_usd: amountUsd,
        credit_amount: String(points),
        provider: providerName,
      });
    } catch (error) {
      sendCheckoutError(res, error, "checkout");
    }
  });

  app.post("/api/payments/subscription", express.json(), async (req, res) => {
    const buyerIdentity = String(req.body?.buyer_identity || "").trim();
    const buyerEmail = String(req.body?.buyer_email || "").trim();
    const planRaw = String(req.body?.plan || "").trim().toLowerCase();
    const environment: PaymentEnvironment = req.body?.environment === "uat" ? "uat" : "prod";
    if (!buyerIdentity) return res.status(400).json({ error: "buyer_identity is required" });
    if (!isSubscriptionPlanId(planRaw)) return res.status(400).json({ error: "invalid plan" });
    const plan = planRaw;
    const selected = SUBSCRIPTION_PLANS[plan];

    let resolved: ReturnType<PaymentRouter["resolve"]>;
    try {
      resolved = options.router.resolve();
    } catch (error) {
      return sendCheckoutError(res, error, "subscription checkout");
    }
    const providerName = resolved.providerName;
    const id = `sub_${randomUUID().replaceAll("-", "")}`;
    const metadata: Record<string, string> = {
      referenceId: buyerIdentity,
      topup_id: id,
      subscription_id: id,
      buyer_identity: buyerIdentity,
      plan,
      credits: String(selected.credits),
      credit_amount: String(selected.credits),
      amount_usd: selected.priceUsd,
      environment,
    };
    try {
      const result = await resolved.provider.createSubscriptionCheckout({
        id,
        buyerIdentity,
        buyerEmail,
        environment,
        successUrl: successUrlFor(req, environment),
        expiresInSeconds: options.checkoutExpiresSeconds,
        metadata,
        amountUsd: selected.priceUsd,
        cents: Math.round(Number(selected.priceUsd) * 100),
        creditAmount: String(selected.credits),
        plan,
      });
      const topup: Topup = {
        id,
        kind: "subscription",
        plan,
        buyerIdentity,
        buyerEmail,
        amountUsd: selected.priceUsd,
        creditAmount: String(selected.credits),
        environment,
        status: "pending",
        checkoutUrl: result.checkoutUrl,
        expiresAt: result.expiresAt,
        createdAt: now().toISOString(),
        provider: providerName,
        providerSessionId: result.sessionId,
        providerMetadata: metadata,
      };
      topups.push(topup);
      saveTopups();
      res.json({
        topup_id: id,
        checkout_url: result.checkoutUrl,
        expires_at: result.expiresAt,
        provider: providerName,
      });
    } catch (error) {
      sendCheckoutError(res, error, "subscription checkout");
    }
  });

  app.get("/api/payments/topups/:id", (req, res) => {
    const topup = topups.find((candidate) => candidate.id === req.params.id);
    if (!topup) return res.status(404).json({ error: "not_found" });
    res.json(topup);
  });

  function markProcessed(dedupeKey: string) {
    if (!processed.has(dedupeKey)) {
      processed.add(dedupeKey);
      saveEvents();
    }
  }

  async function applyWebhookEvent(
    event: NormalizedWebhookEvent,
  ): Promise<{ status: number; error?: string }> {
    if (event.type === "ignored") {
      markProcessed(event.dedupeKey);
      return { status: 200 };
    }

    if (event.type === "topup.completed") {
      const topup = topups.find((candidate) => candidate.id === event.topupId);
      if (!topup) return { status: 404, error: "topup_not_found" };
      if ((topup.provider ?? "waffo") !== event.provider) {
        return { status: 400, error: "provider_mismatch" };
      }
      if (topup.kind === "subscription") {
        // Creem sends checkout.completed for a subscription checkout too. The
        // credit grant for a subscription (first payment and renewals) comes
        // from subscription.paid, so acknowledge this event without granting.
        markProcessed(event.dedupeKey);
        return { status: 200 };
      }
      if (topup.status !== "completed") {
        const granted = await options.grantCredit({
          environment: topup.environment,
          ownerId: topup.buyerIdentity,
          points: topup.creditAmount,
          reason: event.reason,
          idempotencyKey: `${event.provider}:${event.eventId}`,
          expiresAt: topUpExpiresAt(now()),
        });
        if (!granted) return { status: 503, error: "credit_grant_failed" };
        topup.status = "completed";
        topup.orderId = event.orderId;
        topup.paymentId = event.paymentId;
        topup.completedAt = now().toISOString();
        saveTopups();
      }
      markProcessed(event.dedupeKey);
      return { status: 200 };
    }

    if (event.type === "subscription.grant") {
      const topup = event.topupId
        ? topups.find((candidate) => candidate.id === event.topupId)
        : undefined;
      if (topup && (topup.provider ?? "waffo") !== event.provider) {
        return { status: 400, error: "provider_mismatch" };
      }
      const granted = await options.grantCredit({
        environment: event.environment,
        ownerId: event.ownerId,
        points: event.points,
        reason: event.reason,
        idempotencyKey: `${event.provider}:${event.eventId}`,
        expiresAt: event.expiresAt,
      });
      if (!granted) return { status: 503, error: "credit_grant_failed" };
      if (topup && topup.status !== "completed") {
        topup.status = "completed";
        topup.orderId = event.orderId;
        topup.paymentId = event.paymentId;
        topup.completedAt = now().toISOString();
        saveTopups();
      }
      markProcessed(event.dedupeKey);
      return { status: 200 };
    }

    return { status: 200 };
  }

  async function handleWebhook(
    providerName: PaymentProviderName,
    provider: PaymentProvider | undefined,
    req: express.Request,
    res: express.Response,
  ) {
    if (!provider) {
      return res.status(503).json({ error: "provider_not_configured" });
    }
    const rawBody = Buffer.isBuffer(req.body)
      ? req.body
      : Buffer.from(typeof req.body === "string" ? req.body : JSON.stringify(req.body ?? {}));
    const parsed = provider.verifyAndParseWebhook(rawBody, req.headers);
    if (!parsed.ok) {
      logger.warn(`${providerName} webhook rejected`, parsed.error);
      return res.status(parsed.status).json({ error: parsed.error });
    }
    const event = parsed.event;
    if (event.type !== "ignored") {
      if (processed.has(event.dedupeKey)) return res.sendStatus(200);
      if (inFlight.has(event.dedupeKey)) {
        return res.status(503).json({ error: "webhook_in_progress" });
      }
      inFlight.add(event.dedupeKey);
    }
    try {
      logger.log(`${providerName} webhook`, event.eventType, event.eventId);
      const result = await applyWebhookEvent(event);
      if (result.status !== 200) {
        return res.status(result.status).json({ error: result.error ?? "webhook_failed" });
      }
      return res.sendStatus(200);
    } catch (error) {
      logger.error("webhook failed", error);
      return res.sendStatus(503);
    } finally {
      inFlight.delete(event.dedupeKey);
    }
  }

  const providers = options.router.providers;

  app.post(
    "/api/payments/webhook",
    express.raw({ type: "application/json" }),
    (req, res) => void handleWebhook("waffo", providers.waffo, req, res),
  );

  app.post(
    "/api/payments/webhook/creem",
    express.raw({ type: "application/json" }),
    (req, res) => void handleWebhook("creem", providers.creem, req, res),
  );

  app.get("/payment/success", (_req, res) =>
    res.type("html").send("<h1>Payment complete</h1><p>You can return to Agents IM.</p>"),
  );

  return app;
}
