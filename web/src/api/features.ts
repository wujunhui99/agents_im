export type FeatureFlags = {
  payments_enabled: boolean;
  environment?: string;
};

export async function fetchFeatureFlags(): Promise<FeatureFlags> {
  const response = await fetch('/features', { headers: { Accept: 'application/json' } });
  if (!response.ok) {
    return { payments_enabled: false };
  }
  return response.json() as Promise<FeatureFlags>;
}
