import type { CreditAccount, CreditApi, CreditLedgerEntry, CreditLedgerPage } from '../../api/credit';

/**
 * Short-lived, per-user snapshots of the credit balance and the first ledger
 * page.
 *
 * They exist only for the first paint: the Me card and the ledger page read the
 * last snapshot synchronously, then revalidate over the network. Every read is
 * followed by a request, so a snapshot can never become the permanent source of
 * truth; the TTL just stops a week-old value from being painted after a long
 * absence. Writes that the user performs (top-up checkout) reload the page and
 * therefore replace the snapshot with the post-payment balance.
 */
export const CREDIT_SNAPSHOT_TTL_MS = 30 * 60 * 1000;

/**
 * Hard upper bound for one balance/ledger request. A browser fetch has no
 * timeout of its own: without this, a wedged connection (proxy, Cloudflare,
 * service pod) leaves the Me card on "loading" forever. The request is also
 * aborted so the connection is released.
 */
export const CREDIT_REQUEST_TIMEOUT_MS = 9_000;

/** Rejection used when a credit request exceeds CREDIT_REQUEST_TIMEOUT_MS. */
export class CreditRequestTimeoutError extends Error {
  constructor(message = 'credit request timed out') {
    super(message);
    this.name = 'CreditRequestTimeoutError';
  }
}

const BALANCE_KEY_PREFIX = 'agents-im.credit.balance.v1';
const LEDGER_KEY_PREFIX = 'agents-im.credit.ledger.v1';
const PREFETCH_THROTTLE_MS = 30 * 1000;

const DEFAULT_CURRENCY = 'USD';
const DEFAULT_LEDGER_LIMIT = 20;

type Envelope<T> = {
  value: T;
  cachedAt: number;
};

export type CreditLedgerSnapshot = {
  items: CreditLedgerEntry[];
  nextCursor: string;
};

function defaultStorage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage;
  } catch {
    return null;
  }
}

function balanceKey(userId: string, currency: string): string {
  return `${BALANCE_KEY_PREFIX}:${userId}:${currency}`;
}

function ledgerKey(userId: string, currency: string): string {
  return `${LEDGER_KEY_PREFIX}:${userId}:${currency}`;
}

function isCreditAccount(value: unknown): value is CreditAccount {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const account = value as Partial<CreditAccount>;
  return (
    typeof account.available_amount === 'string' &&
    typeof account.currency === 'string' &&
    typeof account.owner_id === 'string'
  );
}

function isLedgerSnapshot(value: unknown): value is CreditLedgerSnapshot {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const snapshot = value as Partial<CreditLedgerSnapshot>;
  return (
    Array.isArray(snapshot.items) &&
    snapshot.items.every(
      (entry) =>
        typeof entry === 'object' &&
        entry !== null &&
        typeof (entry as Partial<CreditLedgerEntry>).tx_id === 'string' &&
        typeof (entry as Partial<CreditLedgerEntry>).amount === 'string',
    ) &&
    typeof snapshot.nextCursor === 'string'
  );
}

function readEnvelope<T>(
  key: string,
  valid: (value: unknown) => value is T,
  now: number,
  storage: Storage | null,
): T | null {
  if (!storage) {
    return null;
  }
  let raw: string | null;
  try {
    raw = storage.getItem(key);
  } catch {
    return null;
  }
  if (!raw) {
    return null;
  }
  try {
    const parsed = JSON.parse(raw) as Partial<Envelope<T>>;
    const fresh =
      typeof parsed.cachedAt === 'number' &&
      // Reject timestamps in the future (clock moved backwards) and anything
      // older than the TTL, so the snapshot is a first-paint hint, not state.
      parsed.cachedAt <= now + 60_000 &&
      now - parsed.cachedAt <= CREDIT_SNAPSHOT_TTL_MS;
    if (!fresh || !valid(parsed.value)) {
      storage.removeItem(key);
      return null;
    }
    return parsed.value;
  } catch {
    try {
      storage.removeItem(key);
    } catch {
      // Ignore a storage that cannot remove the corrupt entry.
    }
    return null;
  }
}

function writeEnvelope<T>(key: string, value: T, now: number, storage: Storage | null): void {
  if (!storage) {
    return;
  }
  try {
    const envelope: Envelope<T> = { value, cachedAt: now };
    storage.setItem(key, JSON.stringify(envelope));
  } catch {
    // Quota/private-mode failures must never break the page.
  }
}

export function readBalanceSnapshot(
  userId: string,
  currency = DEFAULT_CURRENCY,
  options: { now?: number; storage?: Storage | null } = {},
): CreditAccount | null {
  return readEnvelope(
    balanceKey(userId, currency),
    isCreditAccount,
    options.now ?? Date.now(),
    options.storage ?? defaultStorage(),
  );
}

export function writeBalanceSnapshot(
  userId: string,
  account: CreditAccount,
  options: { now?: number; storage?: Storage | null } = {},
): void {
  writeEnvelope(
    balanceKey(userId, account.currency || DEFAULT_CURRENCY),
    account,
    options.now ?? Date.now(),
    options.storage ?? defaultStorage(),
  );
}

export function readLedgerSnapshot(
  userId: string,
  currency = DEFAULT_CURRENCY,
  options: { now?: number; storage?: Storage | null } = {},
): CreditLedgerSnapshot | null {
  return readEnvelope(
    ledgerKey(userId, currency),
    isLedgerSnapshot,
    options.now ?? Date.now(),
    options.storage ?? defaultStorage(),
  );
}

export function writeLedgerSnapshot(
  userId: string,
  page: CreditLedgerSnapshot,
  currency = DEFAULT_CURRENCY,
  options: { now?: number; storage?: Storage | null } = {},
): void {
  writeEnvelope(
    ledgerKey(userId, currency),
    { items: page.items, nextCursor: page.nextCursor },
    options.now ?? Date.now(),
    options.storage ?? defaultStorage(),
  );
}

export function clearCreditSnapshots(userId: string): void {
  const storage = defaultStorage();
  if (!storage) {
    return;
  }
  const prefixes = [`${BALANCE_KEY_PREFIX}:${userId}:`, `${LEDGER_KEY_PREFIX}:${userId}:`];
  try {
    for (let index = storage.length - 1; index >= 0; index -= 1) {
      const key = storage.key(index);
      if (key && prefixes.some((prefix) => key.startsWith(prefix))) {
        storage.removeItem(key);
      }
    }
  } catch {
    // Ignore storage failures.
  }
}

function raceWithTimeout<T>(promise: Promise<T>, timeoutMs: number, onTimeout: () => void): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) {
        return;
      }
      settled = true;
      onTimeout();
      reject(new CreditRequestTimeoutError());
    }, timeoutMs);
    promise.then(
      (value) => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        resolve(value);
      },
      (error) => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        reject(error);
      },
    );
  });
}

// One in-flight request per (user, resource). The Me card and the ledger page
// mount close together, and a hover prefetch can run just before navigation;
// sharing the promise keeps those from turning into duplicate round trips.
const balanceInflight = new Map<string, Promise<CreditAccount>>();
const ledgerInflight = new Map<string, Promise<CreditLedgerPage>>();
const lastPrefetchAt = new Map<string, number>();

export function loadCreditBalance(
  userId: string,
  api: CreditApi,
  currency = DEFAULT_CURRENCY,
  options: { timeoutMs?: number } = {},
): Promise<CreditAccount> {
  const key = balanceKey(userId, currency);
  const existing = balanceInflight.get(key);
  if (existing) {
    return existing;
  }
  const controller = new AbortController();
  const request = raceWithTimeout(
    api
      .getBalance(userId, currency, { signal: controller.signal })
      .then((account) => {
        writeBalanceSnapshot(userId, account);
        return account;
      }),
    options.timeoutMs ?? CREDIT_REQUEST_TIMEOUT_MS,
    () => controller.abort(),
  ).finally(() => {
    balanceInflight.delete(key);
  });
  balanceInflight.set(key, request);
  return request;
}

export function loadCreditLedger(
  userId: string,
  api: CreditApi,
  {
    limit = DEFAULT_LEDGER_LIMIT,
    currency = DEFAULT_CURRENCY,
    timeoutMs,
  }: { limit?: number; currency?: string; timeoutMs?: number } = {},
): Promise<CreditLedgerPage> {
  const key = `${ledgerKey(userId, currency)}:${limit}`;
  const existing = ledgerInflight.get(key);
  if (existing) {
    return existing;
  }
  const controller = new AbortController();
  const request = raceWithTimeout(
    api
      .getLedger(userId, { limit, currency }, { signal: controller.signal })
      .then((page) => {
        writeLedgerSnapshot(userId, { items: page.items, nextCursor: page.next_cursor ?? '' }, currency);
        return page;
      }),
    timeoutMs ?? CREDIT_REQUEST_TIMEOUT_MS,
    () => controller.abort(),
  ).finally(() => {
    ledgerInflight.delete(key);
  });
  ledgerInflight.set(key, request);
  return request;
}

/**
 * Warm the ledger page on hover/focus of the Credit row. Throttled and
 * best-effort: a failed prefetch is simply retried by the page's own mount.
 */
export function prefetchCredit(userId: string, api: CreditApi): void {
  const now = Date.now();
  const last = lastPrefetchAt.get(userId) ?? 0;
  if (now - last < PREFETCH_THROTTLE_MS) {
    return;
  }
  lastPrefetchAt.set(userId, now);
  void loadCreditBalance(userId, api).catch(() => undefined);
  void loadCreditLedger(userId, api).catch(() => undefined);
}
