import { describe, expect, it, vi } from 'vitest';
import { createApiClient } from './client';
import { createAgentAuthApi } from './agentAuth';

function jsonResponse(body: unknown, init?: ResponseInit) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
    ...init,
  });
}

describe('agent auth API adapter', () => {
  it('uses the agent endpoints and never sends an Authorization header', async () => {
    const fetcher = vi.fn<typeof fetch>(async (input) => {
      const path = String(input);
      if (path.endsWith('/agent/auth/register')) {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: {
            user_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
            email: 'agent@example.com',
            account_type: 'agent',
            client_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA',
            client_secret: 'agts_secret',
            scopes: 'mcp:message.read',
            email_verified: false,
            expire_minutes: 10,
          },
        });
      }
      if (path.endsWith('/agent/auth/verify-email')) {
        return jsonResponse({
          code: 'OK',
          message: 'ok',
          data: { user_id: 'agt_AAAAAAAAAAAAAAAAAAAAAA', email: 'agent@example.com', email_verified: true },
        });
      }
      return jsonResponse({ code: 'OK', message: 'ok', data: { email: 'agent@example.com', expire_minutes: 10 } });
    });
    const client = createApiClient({ baseUrl: 'http://api.test', getToken: () => 'should-not-be-used', fetchImpl: fetcher });
    const api = createAgentAuthApi(client);

    const registered = await api.register({
      email: 'agent@example.com',
      password: 'test-password',
      displayName: 'Agent',
      capabilities: ['chat'],
    });
    expect(registered.client_secret).toBe('agts_secret');

    await api.verifyEmail({ email: 'agent@example.com', code: '123456' });
    await api.resendVerification('agent@example.com');
    await api.forgotPassword('agent@example.com');
    await api.resetPassword({ email: 'agent@example.com', code: '123456', password: 'new-password' });

    const calls = fetcher.mock.calls.map(([input]) => String(input));
    expect(calls).toEqual([
      'http://api.test/agent/auth/register',
      'http://api.test/agent/auth/verify-email',
      'http://api.test/agent/auth/resend-verification',
      'http://api.test/agent/auth/forgot-password',
      'http://api.test/agent/auth/reset-password',
    ]);
    for (const [, init] of fetcher.mock.calls) {
      expect((init as RequestInit).headers).not.toHaveProperty('Authorization');
    }
  });
});
