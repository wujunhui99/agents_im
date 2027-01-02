import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import { I18nProvider } from './i18n';
import { captureSignupAttribution } from './utils/signupAttribution';
import './styles.css';

// Capture first-touch UTM / signup origin as soon as the SPA loads.
captureSignupAttribution();

const root = document.getElementById('root');

if (!root) {
  throw new Error('Root element #root was not found');
}

createRoot(root).render(
  <StrictMode>
    <I18nProvider>
      <App />
    </I18nProvider>
  </StrictMode>,
);
