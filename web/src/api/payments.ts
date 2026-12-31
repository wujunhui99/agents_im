export type CreditCheckoutRequest = {
  buyer_identity: string;
  buyer_email?: string;
  /** Charge amount in USD, at most two decimals (e.g. `"5.00"`). */
  amount_usd: string;
  environment?: 'uat' | 'prod';
};

export type CreditCheckoutResponse = {
  topup_id: string;
  checkout_url: string;
  expires_at?: string;
  /** Canonical amount the server will charge, e.g. `"5.00"`. */
  amount_usd?: string;
  /** Points the server will grant (1 USD = 100 points). */
  credit_amount?: string;
  currency?: string;
  provider?: string;
};

/** Top-up record returned by GET /c/payment/topups/:id (camelCase contract). */
export type Topup = {
  id: string;
  kind?: string;
  buyerIdentity?: string;
  buyerEmail?: string;
  amountUsd?: string;
  amountCny?: string;
  currency?: string;
  creditAmount?: string;
  environment?: string;
  status: string;
  checkoutUrl?: string;
  expiresAt?: string;
  createdAt?: string;
  completedAt?: string;
  provider?: string;
};

export type PaymentRequestOptions = {
  /** Logged-in human bearer token; the top-up API requires authentication. */
  token?: string | null;
  fetchImpl?: typeof fetch;
  signal?: AbortSignal;
};

async function postJson<T>(path: string, body: unknown, options: PaymentRequestOptions): Promise<T> {
  const token = options.token?.trim();
  if (!token) {
    throw new Error('authentication required');
  }
  const response = await (options.fetchImpl ?? fetch)(path, {
    method: 'POST',
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    signal: options.signal,
  });
  if (!response.ok) {
    throw new Error(`checkout failed: ${response.status}`);
  }
  return response.json() as Promise<T>;
}

/** Creates a same-origin top-up checkout; `amount_usd` is the amount to charge. */
export async function createCreditCheckout(
  request: CreditCheckoutRequest,
  options: PaymentRequestOptions = {},
): Promise<CreditCheckoutResponse> {
  return postJson<CreditCheckoutResponse>('/c/payment/topups', request, options);
}

/** Reads one top-up record by id for the logged-in human. */
export async function getTopup(id: string, options: PaymentRequestOptions = {}): Promise<Topup> {
  const token = options.token?.trim();
  if (!token) {
    throw new Error('authentication required');
  }
  const response = await (options.fetchImpl ?? fetch)(`/c/payment/topups/${encodeURIComponent(id)}`, {
    method: 'GET',
    credentials: 'same-origin',
    headers: {
      Accept: 'application/json',
      Authorization: `Bearer ${token}`,
    },
    signal: options.signal,
  });
  if (!response.ok) {
    throw new Error(`checkout failed: ${response.status}`);
  }
  return response.json() as Promise<Topup>;
}
