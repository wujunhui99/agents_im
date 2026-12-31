import { createApiClient, type ApiClient } from './client';

/**
 * Realtime credit balance for one owner. The credit service stores amounts as
 * numeric(20,4) and serializes them as strings, so the client keeps the string
 * values and only formats them for display.
 */
export type CreditAccount = {
  account_id: string;
  owner_type: string;
  owner_id: string;
  currency: string;
  total_amount: string;
  available_amount: string;
  permanent_available?: string;
  expiring_available?: string;
  frozen_amount: string;
  used_amount: string;
  version: number;
  updated_at: string;
  next_expiry_at?: string | null;
};

/** direction is 1 for an increase and -1 for a decrease (see credit_ledger). */
export type CreditLedgerEntry = {
  tx_id: string;
  grant_id?: string;
  biz_type: string;
  biz_id: string;
  direction: number;
  amount: string;
  balance_after: string;
  available_after: string;
  operator_id?: string;
  reason?: string;
  created_at: string;
};

/** One keyset page, newest first. next_cursor is absent on the last page. */
export type CreditLedgerPage = {
  items: CreditLedgerEntry[];
  next_cursor?: string;
};

export type CreditLedgerQuery = {
  limit?: number;
  cursor?: string;
  currency?: string;
};

/**
 * Per-request controls. `signal` lets the snapshot loader abort a request that
 * exceeded its timeout instead of leaving it pending forever.
 */
export type CreditRequestOptions = {
  signal?: AbortSignal;
};

export type CreditApi = {
  getBalance: (ownerId: string, currency?: string, options?: CreditRequestOptions) => Promise<CreditAccount>;
  getLedger: (
    ownerId: string,
    query?: CreditLedgerQuery,
    options?: CreditRequestOptions,
  ) => Promise<CreditLedgerPage>;
};

const DEFAULT_CURRENCY = 'USD';
const DEFAULT_LEDGER_LIMIT = 20;

function creditQuery(ownerId: string, currency: string, extra: Record<string, string> = {}) {
  const params = new URLSearchParams({
    owner_type: 'user',
    owner_id: ownerId,
    currency,
    ...extra,
  });
  return params.toString();
}

export function emptyCreditAccount(ownerId: string, currency = DEFAULT_CURRENCY): CreditAccount {
  return {
    account_id: '',
    owner_type: 'user',
    owner_id: ownerId,
    currency,
    total_amount: '0',
    available_amount: '0',
    permanent_available: '0',
    expiring_available: '0',
    frozen_amount: '0',
    used_amount: '0',
    version: 0,
    updated_at: '',
    next_expiry_at: null,
  };
}

export function createCreditApi(api: ApiClient = createApiClient()): CreditApi {
  return {
    async getBalance(ownerId, currency = DEFAULT_CURRENCY, options: CreditRequestOptions = {}) {
      const query = creditQuery(ownerId, currency);
      const result = await api.get<{ account?: CreditAccount }>(`/c/credit/balance?${query}`, {
        signal: options.signal,
      });
      return result.account ?? emptyCreditAccount(ownerId, currency);
    },
    async getLedger(
      ownerId,
      { limit = DEFAULT_LEDGER_LIMIT, cursor, currency = DEFAULT_CURRENCY } = {},
      options: CreditRequestOptions = {},
    ) {
      const extra: Record<string, string> = { limit: String(limit) };
      if (cursor) {
        extra.cursor = cursor;
      }
      const query = creditQuery(ownerId, currency, extra);
      const result = await api.get<CreditLedgerPage>(`/c/credit/ledger?${query}`, {
        signal: options.signal,
      });
      return {
        items: result.items ?? [],
        next_cursor: result.next_cursor ?? '',
      };
    },
  };
}
