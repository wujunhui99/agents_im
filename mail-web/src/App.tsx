import { useEffect, type ReactNode } from 'react';
import { AuthProvider, useAuth } from './auth/AuthContext';
import { MailDataProvider } from './auth/MailDataContext';
import { AppShell } from './components/AppShell';
import { AuthPage } from './pages/AuthPage';
import { BillingPage } from './pages/BillingPage';
import { BillingSuccessPage } from './pages/BillingSuccessPage';
import { IntegrationsPage } from './pages/IntegrationsPage';
import { MailboxesPage } from './pages/MailboxesPage';
import { OrganizationPage } from './pages/OrganizationPage';
import { OAuthCompletePage } from './pages/OAuthCompletePage';
import { OverviewPage } from './pages/OverviewPage';
import { RouterProvider, useLocation, useNavigate } from './router';

function Redirect({ to }: { to: string }) {
  const navigate = useNavigate();
  useEffect(() => {
    navigate(to, { replace: true });
  }, [navigate, to]);
  return null;
}

function AppRoutes() {
  const { session } = useAuth();
  const { pathname } = useLocation();
  const path = pathname.replace(/\/+$/, '') || '/';

  // OAuth completion runs before the session gate: it exchanges the one-time
  // code for a session and then lands on the dashboard.
  if (path === '/c/auth/google/complete') {
    return <OAuthCompletePage provider="google" />;
  }
  if (path === '/c/auth/github/complete') {
    return <OAuthCompletePage provider="github" />;
  }

  // Unauthenticated visitors always see the auth screen (login by default,
  // with email code, Google/GitHub, and a shared-login link for Passkey).
  if (!session) {
    return <AuthPage />;
  }

  if (path === '/login' || path === '/register') {
    return <Redirect to="/" />;
  }

  let page: ReactNode;
  if (path === '/') {
    page = <OverviewPage />;
  } else if (path === '/mailboxes') {
    page = <MailboxesPage />;
  } else if (path === '/organizations') {
    page = <OrganizationPage />;
  } else if (path === '/integrations') {
    page = <IntegrationsPage />;
  } else if (path === '/billing') {
    page = <BillingPage />;
  } else if (path === '/billing/success') {
    page = <BillingSuccessPage />;
  } else {
    return <Redirect to="/" />;
  }

  return <AppShell>{page}</AppShell>;
}

export default function App() {
  return (
    <RouterProvider>
      <AuthProvider>
        <MailDataProvider>
          <AppRoutes />
        </MailDataProvider>
      </AuthProvider>
    </RouterProvider>
  );
}
