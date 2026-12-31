import { createApiClient, type ApiClient } from './client';

export type SubscriptionPlanId = 'starter' | 'plus' | 'pro' | 'max';

export type SubscriptionStatus =
  | 'pending'
  | 'active'
  | 'scheduled_cancel'
  | 'canceled'
  | 'expired'
  | 'past_due'
  | 'unpaid'
  | 'paused';

export type SubscriptionPlan = {
  code: string;
  name: string;
  price_usd: string;
  price_cents: number;
  agents: number;
  mailboxes: number;
  available: boolean;
};

export type SubscriptionCatalog = {
  currency: string;
  plans: SubscriptionPlan[];
};

export type SubscriptionEntitlements = {
  agents: number;
  mailboxes: number;
};

/** Subscription projection returned by GET /subscription (snake_case contract). */
export type Subscription = {
  id: string;
  owner_account_id?: string;
  plan: string;
  plan_name?: string;
  status: SubscriptionStatus | string;
  pending_plan?: string | null;
  cancel_at_period_end?: boolean;
  current_period_start?: string | null;
  current_period_end?: string | null;
  entitlements?: SubscriptionEntitlements;
  checkout_url?: string | null;
  created_at?: string;
  updated_at?: string;
};

export type SubscriptionMailboxUsage = {
  used: number;
  service_capacity: number;
  plan_seats: number;
  base_quantity: number;
  purchased_quantity: number;
  available_quantity: number;
  over_quota: number;
};

export type SubscriptionUsage = {
  agents: {
    used: number;
    limit: number;
  };
  mailboxes: SubscriptionMailboxUsage;
};

export type SubscriptionOverview = {
  subscription: Subscription | null;
  usage: SubscriptionUsage;
};

export type CreateCheckoutResult = {
  checkout_url: string;
  subscription: Subscription;
};

export type SubscriptionMutationResult = {
  subscription: Subscription;
};

export type PortalResult = {
  url: string;
};

export type SubscriptionRequestOptions = {
  signal?: AbortSignal;
};

export type SubscriptionApi = {
  getPlans: (options?: SubscriptionRequestOptions) => Promise<SubscriptionCatalog>;
  getSubscription: (options?: SubscriptionRequestOptions) => Promise<SubscriptionOverview>;
  createCheckout: (plan: string) => Promise<CreateCheckoutResult>;
  upgrade: (plan: string) => Promise<SubscriptionMutationResult>;
  cancel: () => Promise<SubscriptionMutationResult>;
  resume: () => Promise<SubscriptionMutationResult>;
  getPortal: () => Promise<PortalResult>;
};

export const SUBSCRIPTION_PLAN_ORDER: readonly SubscriptionPlanId[] = ['starter', 'plus', 'pro', 'max'];

export function planRank(code: string | null | undefined): number {
  return SUBSCRIPTION_PLAN_ORDER.indexOf((code ?? '').trim().toLowerCase() as SubscriptionPlanId);
}

export function catalogPlanName(code: string, catalog: SubscriptionCatalog | null): string {
  const normalized = (code ?? '').trim().toLowerCase();
  const fromCatalog = catalog?.plans.find((plan) => plan.code.trim().toLowerCase() === normalized);
  if (fromCatalog && fromCatalog.name.trim() !== '') {
    return fromCatalog.name;
  }
  if (normalized === '') {
    return '';
  }
  return normalized.charAt(0).toUpperCase() + normalized.slice(1);
}

function invalidResponse(message: string): Error {
  return new Error(message);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function requireCatalog(value: unknown): SubscriptionCatalog {
  if (!isRecord(value) || !Array.isArray(value.plans)) {
    throw invalidResponse('Invalid subscription plans response');
  }
  return value as unknown as SubscriptionCatalog;
}

function requireOverview(value: unknown): SubscriptionOverview {
  if (
    !isRecord(value) ||
    !isRecord(value.usage) ||
    !isRecord(value.usage.agents) ||
    !isRecord(value.usage.mailboxes)
  ) {
    throw invalidResponse('Invalid subscription response');
  }
  return value as unknown as SubscriptionOverview;
}

function requireSubscription(value: unknown): SubscriptionMutationResult {
  if (!isRecord(value) || !isRecord(value.subscription)) {
    throw invalidResponse('Invalid subscription response');
  }
  return value as unknown as SubscriptionMutationResult;
}

export function createSubscriptionApi(
  api: ApiClient = createApiClient(),
): SubscriptionApi {
  return {
    async getPlans(options: SubscriptionRequestOptions = {}) {
      const result = await api.get<SubscriptionCatalog>('/c/payment/subscription/plans', { signal: options.signal });
      return requireCatalog(result);
    },
    async getSubscription(options: SubscriptionRequestOptions = {}) {
      const result = await api.get<SubscriptionOverview>('/c/payment/subscription', { signal: options.signal });
      return requireOverview(result);
    },
    async createCheckout(plan: string) {
      const result = await api.post<CreateCheckoutResult>('/c/payment/subscription/checkout', { plan });
      if (!isRecord(result) || typeof result.checkout_url !== 'string' || result.checkout_url.trim() === '') {
        throw invalidResponse('Checkout URL is unavailable');
      }
      if (!isRecord(result.subscription)) {
        throw invalidResponse('Invalid subscription response');
      }
      return result as unknown as CreateCheckoutResult;
    },
    async upgrade(plan: string) {
      return requireSubscription(await api.post<SubscriptionMutationResult>('/c/payment/subscription/upgrade', { plan }));
    },
    async cancel() {
      return requireSubscription(await api.post<SubscriptionMutationResult>('/c/payment/subscription/cancel'));
    },
    async resume() {
      return requireSubscription(await api.post<SubscriptionMutationResult>('/c/payment/subscription/resume'));
    },
    async getPortal() {
      const result = await api.post<PortalResult>('/c/payment/subscription/portal');
      if (!isRecord(result) || typeof result.url !== 'string' || result.url.trim() === '') {
        throw invalidResponse('Billing portal URL is unavailable');
      }
      return result as unknown as PortalResult;
    },
  };
}
