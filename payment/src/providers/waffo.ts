import {
  TaxCategory,
  verifyWebhook,
  type VerifyWebhookOptions,
  type WebhookEvent,
} from "@waffo/pancake-ts";
import { endOfDateUTC } from "./time.js";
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

export type WaffoCheckoutSession = {
  sessionId?: string;
  checkoutUrl: string;
  expiresAt?: string;
};

export type WaffoCheckoutClient = {
  checkout: {
    createSession(params: any): Promise<WaffoCheckoutSession>;
    authenticated: { create(params: any): Promise<WaffoCheckoutSession> };
  };
};

export type WaffoWebhookVerifier = (
  payload: string,
  signature: string | undefined | null,
  options?: VerifyWebhookOptions,
) => WebhookEvent<Record<string, unknown>>;

export type WaffoProviderOptions = {
  client: WaffoCheckoutClient;
  storeId: string;
  productId: string;
  subscriptionProductIds: Record<SubscriptionPlanId, string>;
  webhookEnv: "test" | "prod";
  /** Test seam: defaults to the SDK's verifyWebhook. */
  verify?: WaffoWebhookVerifier;
};

export class WaffoConfigError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "WaffoConfigError";
  }
}

/**
 * Existing Waffo/Pancake provider. Checkout payloads and webhook event handling
 * intentionally preserve the pre-router behavior (metadata keys, expiry,
 * subscription activation events and dedupe key shape).
 */
export class WaffoPaymentProvider implements PaymentProvider {
  readonly name = "waffo" as const;
  private readonly client: WaffoCheckoutClient;
  private readonly storeId: string;
  private readonly productId: string;
  private readonly subscriptionProductIds: Record<SubscriptionPlanId, string>;
  private readonly webhookEnv: "test" | "prod";
  private readonly verify: WaffoWebhookVerifier;

  constructor(options: WaffoProviderOptions) {
    this.client = options.client;
    this.storeId = options.storeId;
    this.productId = options.productId;
    this.subscriptionProductIds = options.subscriptionProductIds;
    this.webhookEnv = options.webhookEnv;
    this.verify = options.verify ?? (verifyWebhook as unknown as WaffoWebhookVerifier);
  }

  async createTopupCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult> {
    const result = await this.client.checkout.createSession({
      productId: this.productId,
      currency: "USD",
      priceSnapshot: { amount: input.amountUsd, taxCategory: TaxCategory.DigitalGoods },
      buyerEmail: input.buyerEmail || undefined,
      metadata: input.metadata,
      expiresInSeconds: input.expiresInSeconds,
      successUrl: input.successUrl,
    });
    return {
      checkoutUrl: result.checkoutUrl,
      expiresAt: result.expiresAt,
      sessionId: result.sessionId,
    };
  }

  async createSubscriptionCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult> {
    if (!input.plan) {
      throw new WaffoConfigError("subscription plan is required");
    }
    const productId = this.subscriptionProductIds[input.plan];
    if (!productId) {
      throw new WaffoConfigError(`Waffo subscription product id is not configured for plan ${input.plan}`);
    }
    const result = await this.client.checkout.authenticated.create({
      productId,
      currency: "USD",
      buyerIdentity: input.buyerIdentity,
      buyerEmail: input.buyerEmail || undefined,
      metadata: input.metadata,
      expiresInSeconds: input.expiresInSeconds,
      successUrl: input.successUrl,
    });
    return {
      checkoutUrl: result.checkoutUrl,
      expiresAt: result.expiresAt,
      sessionId: result.sessionId,
    };
  }

  verifyAndParseWebhook(
    rawBody: Buffer,
    headers: Record<string, string | string[] | undefined>,
  ): WebhookParseResult {
    const signature = headerValue(headers, "x-waffo-signature");
    if (!signature) {
      return { ok: false, status: 401, error: "missing_signature" };
    }
    let event: WebhookEvent<Record<string, unknown>>;
    try {
      event = this.verify(rawBody.toString("utf8"), signature, { environment: this.webhookEnv });
    } catch {
      return { ok: false, status: 401, error: "invalid_signature" };
    }
    if (event.storeId !== this.storeId || event.mode !== this.webhookEnv) {
      return { ok: false, status: 403, error: "store_or_mode_mismatch" };
    }
    const eventType = asString(event.eventType);
    const eventId = asString(event.eventId);
    if (!eventType || !eventId) {
      return { ok: false, status: 400, error: "invalid_event" };
    }
    // Preserve the pre-router event key shape: existing events.json entries
    // remain effective after the upgrade.
    const dedupeKey = `${eventType}:${eventId}`;
    const data = asRecord(event.data);

    if (eventType === "order.completed") {
      const metadata = asRecord(data.orderMetadata);
      const topupId =
        asString(metadata.topup_id) || asString((data as Record<string, unknown>).orderMerchantExternalId);
      if (!topupId) {
        return { ok: false, status: 400, error: "missing_topup_id" };
      }
      const orderId = asString(data.orderId);
      const paymentId = asString(data.paymentId);
      return {
        ok: true,
        event: {
          provider: "waffo",
          type: "topup.completed",
          dedupeKey,
          eventType,
          eventId,
          topupId,
          orderId: orderId || undefined,
          paymentId: paymentId || undefined,
          reason: `waffo:${orderId || eventId}`,
        },
      };
    }

    if (eventType === "subscription.activated" || eventType === "subscription.payment_succeeded") {
      const metadata = asRecord(data.orderMetadata);
      const productMetadata = asRecord(data.productMetadata);
      const ownerId =
        asString(data.merchantProvidedBuyerIdentity) || asString(metadata.buyer_identity);
      const points = asString(metadata.credits) || asString(productMetadata.credits);
      const periodEnd = asString(data.currentPeriodEnd);
      if (!ownerId) {
        return { ok: false, status: 400, error: "missing_buyer_identity" };
      }
      if (!/^\d+$/.test(points)) {
        return { ok: false, status: 400, error: "missing_credits" };
      }
      if (!periodEnd) {
        return { ok: false, status: 400, error: "missing_current_period_end" };
      }
      let expiresAt: string;
      try {
        expiresAt = endOfDateUTC(periodEnd);
      } catch {
        return { ok: false, status: 400, error: "invalid_current_period_end" };
      }
      if (Number.isNaN(Date.parse(expiresAt))) {
        return { ok: false, status: 400, error: "invalid_current_period_end" };
      }
      const orderId = asString(data.orderId);
      const paymentId = asString(data.paymentId);
      const environment: PaymentEnvironment = metadata.environment === "uat" ? "uat" : "prod";
      return {
        ok: true,
        event: {
          provider: "waffo",
          type: "subscription.grant",
          dedupeKey,
          eventType,
          eventId,
          topupId: asString(metadata.subscription_id) || undefined,
          orderId: orderId || undefined,
          paymentId: paymentId || undefined,
          ownerId,
          points,
          environment,
          expiresAt,
          reason: `waffo-sub:${orderId || eventId}`,
        },
      };
    }

    return { ok: true, event: { provider: "waffo", type: "ignored", dedupeKey, eventType, eventId } };
  }
}
