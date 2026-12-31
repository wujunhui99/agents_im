import { useMemo } from 'react';
import { AuthProvider, useAuth } from './auth/AuthContext';
import { createAdminApi } from './api/admin';
import { createApiClient } from './api/client';
import { createMailApi } from './api/agents';
import { createMediaApi } from './api/media';
import { I18nProvider } from './i18n';
import { AdminConsole } from './pages/AdminConsole';
import { LoginPage } from './pages/LoginPage';

function ConsoleGate() {
  const { session, logout, handleAuthFailure } = useAuth();
  const apiClient = useMemo(
    () =>
      createApiClient({
        getToken: () => session?.token,
        onAuthFailure: handleAuthFailure,
      }),
    [handleAuthFailure, session?.token],
  );
  const adminApi = useMemo(() => createAdminApi(apiClient), [apiClient]);
  const mediaApi = useMemo(() => createMediaApi(apiClient), [apiClient]);
  const mailApi = useMemo(() => createMailApi(apiClient), [apiClient]);

  if (!session) {
    return <LoginPage />;
  }
  return (
    <AdminConsole
      adminApi={adminApi}
      mediaApi={mediaApi}
      mailApi={mailApi}
      adminEmail={session.user.email}
      onLogout={logout}
    />
  );
}

export default function App() {
  return (
    <I18nProvider>
      <AuthProvider>
        <ConsoleGate />
      </AuthProvider>
    </I18nProvider>
  );
}