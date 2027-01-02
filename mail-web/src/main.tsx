import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { I18nProvider } from './i18n';
import { captureSignupAttribution } from './utils/signupAttribution';
import './styles/tokens.css';
import './styles/base.css';
import './styles/auth.css';
import './styles/shell.css';
import './styles/pages.css';
import './styles/inbox.css';
import './styles/responsive.css';

// Capture first-touch UTM / signup origin as soon as the SPA loads.
captureSignupAttribution();

const container = document.getElementById('root');
if (!container) {
  throw new Error('Root element #root not found');
}

createRoot(container).render(
  <StrictMode>
    <I18nProvider>
      <App />
    </I18nProvider>
  </StrictMode>,
);
