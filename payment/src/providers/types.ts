/**
 * Shared payment-provider contracts.
 *
 * The BFF keeps the HTTP/credit-ledger policy in app.ts and delegates the
 * provider-specific work (checkout payloads, signature verification, webhook
 * payload parsing) to these ports. A provider never grants credits itself; it
 * only returns a normalized event that app.ts applies idempotently.
 */

export const SUBSCRIPTION_PLANS = {
  starter: { credits: 4000, priceUsd: "19.90" },
  pro: { credits: 12000, priceUsd: "59.90" },
} as const;

export type SubscriptionPlanId = keyof typeof SUBSCRIPTION_PLANS;

export function isSubscriptionPlanId(value: string): value is SubscriptionPlanId {
  return Object.prototype.hasOwnProperty.call(SUBSCRIPTION_PLANS, value);
}

export type PaymentProviderName = "waffo" | "creem";
export type PaymentEnvironment = "uat" | "prod";
export type PaymentCheckoutKind = "topup" | "subscription";
export type RequestHeaders = Record<string, string | string[] | undefined>;

export type Topup = {
  id: string;
  kind: PaymentCheckoutKind;
  plan?: string;
  buyerIdentity: string;
  buyerEmail: string;
  /** USD charged for this purchase, canonical two-decimal string. */
  amountUsd: string;
  /** Points purchased/granted. Internal credit ledger remains USD: points / configured ratio. */
  creditAmount: string;
  environment: PaymentEnvironment;
  status: "pending" | "completed";
  checkoutUrl?: string;
  expiresAt?: string;
  orderId?: string;
  paymentId?: string;
  createdAt: string;
  completedAt?: string;
  /**
   * Merchant of record that created this checkout. Records loaded from an old
   * topups.json (before the provider field existed) are treated as Waffo.
   */
  provider?: PaymentProviderName;
  /** Provider-side session id (Waffo sessionId, Creem checkout id). */
  providerSessionId?: string;
  /** Non-secret metadata sent to the provider (never a key or signature). */
  providerMetadata?: Record<string, string>;
};

export type ProviderCheckoutInput = {
  id: string;
  buyerIdentity: string;
  buyerEmail: string;
  environment: PaymentEnvironment;
  successUrl: string;
  expiresInSeconds: number;
  metadata: Record<string, string>;
  amountUsd: string;
  /** Integer cents, the canonical charge amount for providers that use cents. */
  cents: number;
  /** Points purchased/granted. */
  creditAmount: string;
  plan?: SubscriptionPlanId;
};

export type ProviderCheckoutResult = {
  checkoutUrl: string;
  expiresAt?: string;
  sessionId?: string;
};

export type WebhookParseError = {
  ok: false;
  status: number;
  error: string;
};

export type NormalizedWebhookEvent =
  | {
      provider: PaymentProviderName;
      type: "topup.completed";
      /** Key persisted in events.json, e.g. "waffo:<eventId>" or "creem:<eventId>". */
      dedupeKey: string;
      eventType: string;
      eventId: string;
      topupId: string;
      orderId?: string;
      paymentId?: string;
      reason: string;
    }
  | {
      provider: PaymentProviderName;
      type: "subscription.grant";
      dedupeKey: string;
      eventType: string;
      eventId: string;
      topupId?: string;
      orderId?: string;
      paymentId?: string;
      ownerId: string;
      points: string;
      environment: PaymentEnvironment;
      /** Absolute ISO expiry (the subscription's current period end). */
      expiresAt: string;
      reason: string;
    }
  | {
      provider: PaymentProviderName;
      type: "ignored";
      dedupeKey: string;
      eventType: string;
      eventId: string;
    };

export type WebhookParseResult =
  | { ok: true; event: NormalizedWebhookEvent }
  | WebhookParseError;

export type CreditGrantInput = {
  environment: PaymentEnvironment;
  ownerId: string;
  points: string;
  reason: string;
  /** Provider-prefixed idempotency key: "waffo:<eventId>" / "creem:<eventId>". */
  idempotencyKey: string;
  /** Explicit ledger expiry (ISO 8601). */
  expiresAt: string;
};

export type CreditGranter = (input: CreditGrantInput) => Promise<boolean>;

export type PaymentProvider = {
  readonly name: PaymentProviderName;
  createTopupCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult>;
  createSubscriptionCheckout(input: ProviderCheckoutInput): Promise<ProviderCheckoutResult>;
  verifyAndParseWebhook(rawBody: Buffer, headers: RequestHeaders): WebhookParseResult;
};

export function headerValue(headers: RequestHeaders, name: string): string | undefined {
  const wanted = name.toLowerCase();
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() !== wanted) {
      continue;
    }
    if (Array.isArray(value)) {
      return value[0];
    }
    return value;
  }
  return undefined;
}

export function asString(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

export function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}
