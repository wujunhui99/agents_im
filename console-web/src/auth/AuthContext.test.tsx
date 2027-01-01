import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { AuthProvider, useAuth } from './AuthContext';
import { CONSOLE_AUTH_STORAGE_KEY } from './session';

const ADMIN_SESSION = {
  token: 'admin-token',
  expiresAt: '2099-01-01T00:00:00Z',
  user: {
    userId: 'hum_admin',
    email: 'admin@agenticim.xyz',
    displayName: 'Admin',
    accountType: 'admin',
  },
};

function Probe() {
  const { session, handleAuthFailure } = useAuth();
  return (
    <div>
      <span>{session ? session.user.email : 'anonymous'}</span>
      <button type="button" onClick={() => handleAuthFailure({ token: null })}>
        fail-null
      </button>
      <button type="button" onClick={() => handleAuthFailure({ token: 'stale-token' })}>
        fail-stale
      </button>
      <button type="button" onClick={() => handleAuthFailure({ token: 'admin-token' })}>
        fail-current
      </button>
    </div>
  );
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  localStorage.clear();
});

describe('console auth failure context', () => {
  it('ignores stale or tokenless failures and clears on the current console token', async () => {
    const user = userEvent.setup();
    localStorage.setItem(CONSOLE_AUTH_STORAGE_KEY, JSON.stringify(ADMIN_SESSION));
    render(
      <AuthProvider>
        <Probe />
      </AuthProvider>,
    );

    await user.click(screen.getByRole('button', { name: 'fail-null' }));
    await user.click(screen.getByRole('button', { name: 'fail-stale' }));
    expect(screen.getByText('admin@agenticim.xyz')).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).not.toBeNull();

    await user.click(screen.getByRole('button', { name: 'fail-current' }));
    expect(await screen.findByText('anonymous')).toBeInTheDocument();
    expect(localStorage.getItem(CONSOLE_AUTH_STORAGE_KEY)).toBeNull();
  });
});
