import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { enUS } from './locales/en-US';
import { zhCN, type TranslationCatalog, type TranslationKey } from './locales/zh-CN';

export const LOCALES = ['zh-CN', 'en-US'] as const;
export type Locale = (typeof LOCALES)[number];

/** Product default and fallback when no browser language is available. */
export const DEFAULT_LOCALE: Locale = 'zh-CN';
export const FALLBACK_LOCALE: Locale = 'zh-CN';

const catalogs: Record<Locale, TranslationCatalog> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

export type TranslateVars = Record<string, string | number>;
export type TFunction = (key: TranslationKey, vars?: TranslateVars) => string;

export type I18nValue = {
  locale: Locale;
  t: TFunction;
  has: (key: string) => boolean;
};

// ── locale detection ─────────────────────────────────────────────────────

export function normalizeLocale(value: string | null | undefined): Locale | null {
  const normalized = value?.trim().toLowerCase();
  if (!normalized) {
    return null;
  }
  if (normalized === 'zh' || normalized.startsWith('zh-')) {
    return 'zh-CN';
  }
  if (normalized === 'en' || normalized.startsWith('en-')) {
    return 'en-US';
  }
  return null;
}

function navigatorLanguages(): string[] {
  try {
    if (typeof navigator === 'undefined') {
      return [];
    }
    const values = Array.isArray(navigator.languages) ? navigator.languages : [];
    return [...values, navigator.language].filter((value): value is string => Boolean(value));
  } catch {
    return [];
  }
}

/**
 * Browser language negotiation, consistent with the main Agents IM web app:
 * 1. `navigator.languages` (then `navigator.language`) in order; first zh*
 *    maps to zh-CN, first en* maps to en-US;
 * 2. if the browser reports languages but none is supported (e.g. fr-FR),
 *    fall back to en-US;
 * 3. if no browser language is available at all, use DEFAULT_LOCALE (zh-CN).
 */
export function resolveInitialLocale(
  options: {
    language?: string | null;
    languages?: ReadonlyArray<string | null | undefined> | null;
  } = {},
): Locale {
  const candidates =
    options.languages !== undefined
      ? options.languages ?? []
      : options.language !== undefined
        ? [options.language]
        : navigatorLanguages();
  let sawBrowserLanguage = false;
  for (const value of candidates) {
    const raw = (value ?? '').trim();
    if (raw) {
      sawBrowserLanguage = true;
    }
    const normalized = normalizeLocale(value);
    if (normalized) {
      return normalized;
    }
  }
  return sawBrowserLanguage ? 'en-US' : DEFAULT_LOCALE;
}

// ── translation ──────────────────────────────────────────────────────────

function interpolate(template: string, vars?: TranslateVars): string {
  if (!vars) {
    return template;
  }
  return template.replace(/\{\{\s*([\w.]+)\s*\}\}/g, (match, name: string) => {
    const value = vars[name];
    return value === undefined ? match : String(value);
  });
}

export function translate(locale: Locale, key: TranslationKey, vars?: TranslateVars): string {
  const template = catalogs[locale][key] ?? catalogs[FALLBACK_LOCALE][key];
  return template === undefined ? key : interpolate(template, vars);
}

export function hasTranslation(key: string): boolean {
  return Object.prototype.hasOwnProperty.call(zhCN, key);
}

function applyDocumentLang(locale: Locale) {
  try {
    if (typeof document !== 'undefined') {
      document.documentElement.lang = locale;
    }
  } catch {
    // document may be unavailable in non-DOM environments.
  }
}

// Module-level locale backs the context-free fallback used by unit tests and
// non-React helpers. The provider remains the runtime source of truth.
let activeLocale: Locale | null = null;

export function getLocale(): Locale {
  if (!activeLocale) {
    activeLocale = resolveInitialLocale();
  }
  return activeLocale;
}

/** Tests / imperative setup; the app has no in-product language switcher. */
export function setLocale(next: Locale): void {
  activeLocale = normalizeLocale(next) ?? DEFAULT_LOCALE;
  applyDocumentLang(activeLocale);
}

// ── React context ────────────────────────────────────────────────────────

const I18nContext = createContext<I18nValue | null>(null);

function createValue(locale: Locale): I18nValue {
  return {
    locale,
    t: (key, vars) => translate(locale, key, vars),
    has: hasTranslation,
  };
}

/**
 * Without a provider, read the module-level locale so existing unit tests can
 * render components directly (and can call `setLocale` before rendering).
 */
function fallbackValue(): I18nValue {
  return {
    get locale() {
      return getLocale();
    },
    t: (key, vars) => translate(getLocale(), key, vars),
    has: hasTranslation,
  };
}

const fallback = fallbackValue();

type I18nProviderProps = {
  children: ReactNode;
  /** Tests may pin the initial locale, skipping browser negotiation. */
  initialLocale?: Locale;
};

export function I18nProvider({ children, initialLocale }: I18nProviderProps) {
  const [locale] = useState<Locale>(() => initialLocale ?? resolveInitialLocale());

  // Keep the module-level fallback used by non-React helpers in sync before
  // child effects fire; the effect below also updates <html lang>.
  activeLocale = locale;

  useEffect(() => {
    setLocale(locale);
  }, [locale]);

  const value = useMemo(() => createValue(locale), [locale]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nValue {
  return useContext(I18nContext) ?? fallback;
}

export type { TranslationKey };
