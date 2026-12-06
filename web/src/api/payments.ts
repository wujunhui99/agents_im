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

const paymentApiBase = (import.meta.env.VITE_PAYMENT_API_URL as string | undefined)?.replace(/\/$/, '') ?? 'http://localhost:8788';

export async function createCreditCheckout(request: CreditCheckoutRequest): Promise<CreditCheckoutResponse> {
  const response = await fetch(`${paymentApiBase}/api/payments/checkout`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(request),
  });
  if (!response.ok) {
    throw new Error(`checkout failed: ${response.status}`);
  }
  return response.json() as Promise<CreditCheckoutResponse>;
}
