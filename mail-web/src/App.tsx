import { lazy, Suspense, useEffect, type ReactNode } from 'react';
import { AuthProvider, useAuth } from './auth/AuthContext';
import { MailDataProvider } from './auth/MailDataContext';
import { useI18n } from './i18n';
import { AuthPage } from './pages/AuthPage';
import { OAuthCompletePage } from './pages/OAuthCompletePage';
import { RouterProvider, useLocation, useNavigate } from './router';

// Authenticated routes are split into lazy chunks so the unauthenticated
// login screen (a public landing page) does not download the whole console.
const AppShell = lazy(() =>
  import('./components/AppShell').then((module) => ({ default: module.AppShell })),
);
const BillingPage = lazy(() =>
  import('./pages/BillingPage').then((module) => ({ default: module.BillingPage })),
);
const BillingSuccessPage = lazy(() =>
  import('./pages/BillingSuccessPage').then((module) => ({ default: module.BillingSuccessPage })),
);
const IntegrationsPage = lazy(() =>
  import('./pages/IntegrationsPage').then((module) => ({ default: module.IntegrationsPage })),
);
const MailboxesPage = lazy(() =>
  import('./pages/MailboxesPage').then((module) => ({ default: module.MailboxesPage })),
);
const OrganizationPage = lazy(() =>
  import('./pages/OrganizationPage').then((module) => ({ default: module.OrganizationPage })),
);
const OverviewPage = lazy(() =>
  import('./pages/OverviewPage').then((module) => ({ default: module.OverviewPage })),
);

function Redirect({ to }: { to: string }) {
  const navigate = useNavigate();
  useEffect(() => {
    navigate(to, { replace: true });
  }, [navigate, to]);
  return null;
}

function AppRoutes() {
  const { t } = useI18n();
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

  return (
    <Suspense
      fallback={
        <div className="route-loading" role="status">
          {t('app.loading')}
        </div>
      }
    >
      <AppShell>{page}</AppShell>
    </Suspense>
  );
}

export default function App() {
  const { t, locale } = useI18n();

  useEffect(() => {
    document.title = t('app.title');
  }, [locale, t]);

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
