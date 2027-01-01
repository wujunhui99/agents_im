import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createPasskeyApi } from './passkey';

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('passkey API adapter', () => {
  it('sends the shared web device slot when finishing passkey login', async () => {
    const fetcher = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        code: 'OK',
        message: 'ok',
        data: { user_id: 'hum_1', email: 'alice@example.test', token: 'passkey-token' },
      }),
    );
    const api = createPasskeyApi(
      createApiClient({ baseUrl: 'http://api.test', fetchImpl: fetcher }),
    );

    await expect(
      api.finishLogin('ceremony-1', { id: 'credential-1' } as never, 'web'),
    ).resolves.toMatchObject({ token: 'passkey-token' });

    expect(fetcher).toHaveBeenCalledWith(
      'http://api.test/c/auth/passkey/login/finish',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({
          ceremony_id: 'ceremony-1',
          credential_json: JSON.stringify({ id: 'credential-1' }),
          device: 'web',
        }),
      }),
    );
  });
});
