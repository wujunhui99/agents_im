export type CreditCheckoutRequest = {
  buyer_identity: string;
  buyer_email?: string;
  credit_amount: string;
  environment?: 'uat' | 'prod';
};

export type CreditCheckoutResponse = {
  topup_id: string;
  checkout_url: string;
  expires_at?: string;
};

export type SubscriptionPlanId = 'starter' | 'pro';

export type SubscriptionCheckoutRequest = {
  buyer_identity: string;
  buyer_email?: string;
  plan: SubscriptionPlanId;
  environment?: 'uat' | 'prod';
};

const paymentApiBase = (import.meta.env.VITE_PAYMENT_API_URL as string | undefined)?.replace(/\/$/, '') ?? 'http://localhost:8788';

async function postCheckout(path: string, body: unknown): Promise<CreditCheckoutResponse> {
  const response = await fetch(`${paymentApiBase}${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!response.ok) {
    throw new Error(`checkout failed: ${response.status}`);
  }
  return response.json() as Promise<CreditCheckoutResponse>;
}

/** `credit_amount` is the points to grant (100 points = $1). */
export async function createCreditCheckout(request: CreditCheckoutRequest): Promise<CreditCheckoutResponse> {
  return postCheckout('/api/payments/checkout', request);
}

/**
 * Creates a hosted subscription checkout. Waffo needs the stable buyer
 * identity for subscriptions, so `buyer_identity` is mandatory here.
 */
export async function createSubscriptionCheckout(
  request: SubscriptionCheckoutRequest,
): Promise<CreditCheckoutResponse> {
  return postCheckout('/api/payments/subscription', request);
}
