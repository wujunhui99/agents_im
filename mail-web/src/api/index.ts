import { createApiClient, type ApiClientOptions } from './client';
import { createAuthApi, type AuthApi } from './auth';
import { createMailApi, type MailApi } from './mail';
import type { ApiClient } from './client';

export type MailApiBundle = {
  client: ApiClient;
  auth: AuthApi;
  mail: MailApi;
};

export function createMailApiBundle(options: ApiClientOptions = {}): MailApiBundle {
  const client = createApiClient(options);
  return {
    client,
    auth: createAuthApi(client),
    mail: createMailApi(client),
  };
}

export * from './client';
export * from './auth';
export * from './mail';
