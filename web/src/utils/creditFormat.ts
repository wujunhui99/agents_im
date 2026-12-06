import type { CreditLedgerEntry } from '../api/credit';

/** The ledger returns numeric(20,4) as text; Number() normalizes it for Intl. */
export function creditAmountValue(value: string | number | null | undefined): number {
  const numeric = typeof value === 'number' ? value : Number.parseFloat(value ?? '');
  return Number.isFinite(numeric) ? numeric : 0;
}

/**
 * Formats a credit amount with exactly two fraction digits, e.g. `20.00 USD`.
 * The raw API value (`20.0000`) is intentionally not shown in the UI.
 */
export function formatCreditAmount(
  value: string | number | null | undefined,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
  currency = 'USD',
): string {
  const amount = formatNumber(creditAmountValue(value), {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });
  return `${amount} ${currency || 'USD'}`;
}

/** direction === 1 is a credit increase, -1 a decrease. */
export function isCreditIncome(entry: Pick<CreditLedgerEntry, 'direction'>): boolean {
  return entry.direction >= 0;
}

export function creditAmountWithSign(
  entry: Pick<CreditLedgerEntry, 'direction' | 'amount'>,
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string,
  currency = 'USD',
): string {
  const formatted = formatCreditAmount(entry.amount, formatNumber, currency);
  return isCreditIncome(entry) ? `+${formatted}` : `-${formatted}`;
}
