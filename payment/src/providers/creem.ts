import { createHmac, timingSafeEqual } from "node:crypto";
import {
  asRecord,
  asString,
  headerValue,
  type PaymentEnvironment,
  type PaymentProvider,
  type ProviderCheckoutInput,
  type ProviderCheckoutResult,
  type SubscriptionPlanId,
  type WebhookParseResult,
} from "./types.js";

/** Creem's test API. This UAT integration must never point at the live API. */
export const CREEM_TEST_API_BASE = "https://test-api.creem.io";

export type CreemProviderOptions = {
  apiKey: string;
  webhookSecret: string;
  /** One-time template product; the actual charge goes through custom_price. */
  productId: string;
  subscriptionProductIds: Record<SubscriptionPlanId, string>;
  /** Test API base only (default https://test-api.creem.io). */
  apiBaseUrl?: string;
  fetchImpl?: typeof fetch;
};

export class CreemApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, message: string, code = "") {
    super(message);
    this.name = "CreemApiError";
    this.status = status;
    this.code = code;
  }
}

export class CreemConfigError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "CreemConfigError";
  }
}

/**
 * Creem stays test-mode-only by construction: the UAT rollout must not move
 * real money. A future production rollout has to make that decision explicitly
 * instead of inheriting a silently-misconfigured base URL.
 */
export function resolveCreemTestBaseUrl(value: string | undefined): string {
  const raw = (value?.trim() || CREEM_TEST_API_BASE).replace(/\/+$/, "");
  let parsed: URL;
  try {
    parsed = new URL(raw);
  } catch {
    throw new CreemConfigError(`CREEM_API_BASE_URL is not a valid URL`);
  }
  if (parsed.protocol !== "https:" || parsed.hostname !== "test-api.creem.io") {
    throw new CreemConfigError(
      "Creem is restricted to the test API (https://test-api.creem.io); refusing a non-test base URL",
    );
  }
  return raw;
}

function isTestBase(baseUrl: string): boolean {
  try {
    const parsed = new URL(baseUrl);
    return parsed.protocol === "https:" && parsed.hostname === "test-api.creem.io";
  } catch {
    return false;
  }
}

function signatureMatches(expectedHex: string, provided: string): boolean {
  const normalized = provided.trim().replace(/^sha256=/i, "").toLowerCase();
  if (!/^[0-9a-f]{64}$/.test(normalized)) {
    return false;
  }
  const expected = Buffer.from(expectedHex, "hex");
  const actual = Buffer.from(normalized, "hex");
  return expected.length === actual.length && timingSafeEqual(expected, actual);
}

function subscriptionPeriodEnd(object: Record<string, unknown>): string {
  const direct = asString(object.current_period_end_date);
  if (direct) {
    const parsed = Date.parse(direct);
    if (Number.isFinite(parsed)) {
      return new Date(parsed).toISOString();
    }
  }
  const transaction = asRecord(object.last_transaction);
  const periodEnd = transaction.period_end;
  if (typeof periodEnd === "number" && Number.isFinite(periodEnd)) {
    return new Date(periodEnd).toISOString();
  }
  if (typeof periodEnd === "string" && Number.isFinite(Date.parse(periodEnd))) {
    return new Date(periodEnd).toISOString();
  }
  return "";
}

type CreemCheckoutResponse = {
  id?: unknown;
  checkout_url?: unknown;
  expires_at?: unknown;
};

export class CreemPaymentProvider implements PaymentProvider {
  readonly name = "creem" as const;
  private readonly apiKey: string;
  private readonly webhookSecret: string;
  private readonly productId: string;
  private readonly subscriptionProductIds: Record<SubscriptionPlanId, string>;
  private readonly apiBaseUrl: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options: CreemProviderOptions) {
    if (!options.apiKey.trim()) {
      throw new CreemConfigError("CREEM_API_KEY is required for the Creem provider");
    }
    if (!isTestBase(resolveCreemTestBaseUrl(options.apiBaseUrl))) {
      throw new CreemConfigError("Creem is restricted to the test API");
    }
    this.apiKey = options.apiKey.trim();
    this.webhookSecret = options.webhookSecret.trim();
    this.productId = options.productId.trim();
    this.subscriptionProductIds = options.subscriptionProductIds;
    this.apiBaseUrl = resolveCreemTestBaseUrl(options.apiBaseUrl);
    this.fetchImpl = options.fetchImpl ?? fetch;
  }

  async createTopupCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult> {
    if (!this.productId) {
      throw new CreemConfigError("CREEM_PRODUCT_ID (one-time template product) is not configured");
    }
    if (!Number.isInteger(input.cents) || input.cents < 100 || input.cents > 99_999_999) {
      throw new CreemConfigError("custom_price must be an integer number of cents between 100 and 99999999");
    }
    const body: Record<string, unknown> = {
      request_id: input.id,
      product_id: this.productId,
      units: 1,
      custom_price: input.cents,
      success_url: input.successUrl,
      metadata: input.metadata,
    };
    if (input.buyerEmail) {
      body.customer = { email: input.buyerEmail };
    }
    return this.createCheckout(body);
  }

  async createSubscriptionCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult> {
    if (!input.plan) {
      throw new CreemConfigError("subscription plan is required");
    }
    const productId = this.subscriptionProductIds[input.plan]?.trim();
    if (!productId) {
      throw new CreemConfigError(
        `CREEM_SUBSCRIPTION_${input.plan.toUpperCase()}_ID is not configured for plan ${input.plan}`,
      );
    }
    const body: Record<string, unknown> = {
      request_id: input.id,
      product_id: productId,
      units: 1,
      success_url: input.successUrl,
      metadata: input.metadata,
    };
    if (input.buyerEmail) {
      body.customer = { email: input.buyerEmail };
    }
    return this.createCheckout(body);
  }

  private async createCheckout(body: Record<string, unknown>): Promise<ProviderCheckoutResult> {
    const data = (await this.post("/v1/checkouts", body)) as CreemCheckoutResponse;
    const checkoutUrl = asString(data.checkout_url);
    if (!checkoutUrl) {
      throw new CreemApiError(502, "Creem checkout response did not include checkout_url");
    }
    return {
      checkoutUrl,
      expiresAt: typeof data.expires_at === "string" ? data.expires_at : undefined,
      sessionId: asString(data.id) || undefined,
    };
  }

  private async post(path: string, body: unknown): Promise<unknown> {
    const response = await this.fetchImpl(`${this.apiBaseUrl}${path}`, {
      method: "POST",
      headers: {
        "x-api-key": this.apiKey,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(body),
    });
    const text = await response.text();
    let parsed: Record<string, unknown> = {};
    try {
      parsed = asRecord(JSON.parse(text));
    } catch {
      parsed = {};
    }
    if (!response.ok) {
      const message =
        asString(parsed.message) ||
        (Array.isArray(parsed.message) ? parsed.message.map(String).join(", ") : "") ||
        asString(parsed.error) ||
        `Creem API request failed with HTTP ${response.status}`;
      const code = asString(parsed.code) || asString(parsed.error_code);
      throw new CreemApiError(response.status, message, code);
    }
    return parsed;
  }

  verifyAndParseWebhook(rawBody: Buffer, headers: Record<string, string | string[] | undefined>): WebhookParseResult {
    if (!this.webhookSecret) {
      return { ok: false, status: 503, error: "creem_webhook_secret_missing" };
    }
    const signature = headerValue(headers, "creem-signature");
    if (!signature) {
      return { ok: false, status: 401, error: "missing_signature" };
    }
    const expected = createHmac("sha256", this.webhookSecret).update(rawBody).digest("hex");
    if (!signatureMatches(expected, signature)) {
      return { ok: false, status: 401, error: "invalid_signature" };
    }

    let parsed: unknown;
    try {
      parsed = JSON.parse(rawBody.toString("utf8"));
    } catch {
      return { ok: false, status: 400, error: "invalid_json" };
    }
    const root = asRecord(parsed);
    const eventId = asString(root.id);
    const eventType = asString(root.eventType);
    if (!eventId || !eventType) {
      return { ok: false, status: 400, error: "invalid_event" };
    }
    const dedupeKey = `creem:${eventId}`;

    if (eventType === "checkout.completed") {
      const object = asRecord(root.object);
      const metadata = asRecord(object.metadata);
      const topupId = asString(metadata.topup_id) || asString(object.request_id);
      if (!topupId) {
        return { ok: false, status: 400, error: "missing_topup_id" };
      }
      const order = asRecord(object.order);
      const orderId = asString(order.id);
      const paymentId = asString(order.transaction) || asString(order.id);
      return {
        ok: true,
        event: {
          provider: "creem",
          type: "topup.completed",
          dedupeKey,
          eventType,
          eventId,
          topupId,
          orderId: orderId || undefined,
          paymentId: paymentId || undefined,
          reason: `creem:${orderId || eventId}`,
        },
      };
    }

    if (eventType === "subscription.paid") {
      const object = asRecord(root.object);
      const metadata = asRecord(object.metadata);
      const ownerId = asString(metadata.buyer_identity) || asString(metadata.referenceId);
      const points =
        asString(metadata.credit_amount) || asString(metadata.credits);
      if (!ownerId) {
        return { ok: false, status: 400, error: "missing_buyer_identity" };
      }
      if (!/^\d+$/.test(points)) {
        return { ok: false, status: 400, error: "missing_credits" };
      }
      const expiresAt = subscriptionPeriodEnd(object);
      if (!expiresAt) {
        return { ok: false, status: 400, error: "missing_current_period_end" };
      }
      const objectId = asString(object.id);
      const lastTransaction = asRecord(object.last_transaction);
      const paymentId = asString(object.last_transaction_id) || asString(lastTransaction.id);
      const topupId =
        asString(metadata.subscription_id) || asString(metadata.topup_id) || undefined;
      const environment: PaymentEnvironment = metadata.environment === "uat" ? "uat" : "prod";
      return {
        ok: true,
        event: {
          provider: "creem",
          type: "subscription.grant",
          dedupeKey,
          eventType,
          eventId,
          topupId,
          orderId: objectId || undefined,
          paymentId: paymentId || undefined,
          ownerId,
          points,
          environment,
          expiresAt,
          reason: `creem-sub:${objectId || eventId}`,
        },
      };
    }

    // Other Creem events (subscription.active, refund.created, ...) are
    // acknowledged and recorded for idempotency without touching credits.
    return {
      ok: true,
      event: { provider: "creem", type: "ignored", dedupeKey, eventType, eventId },
    };
  }
}
