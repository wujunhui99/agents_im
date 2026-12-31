import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { ApiError } from '../api/client';
import { enUS } from './locales/en-US';
import { zhCN, type TranslationCatalog, type TranslationKey } from './locales/zh-CN';

export const LOCALES = ['zh-CN', 'en-US'] as const;
export type Locale = (typeof LOCALES)[number];

/** 产品默认语言；也是缺失 key 时的回退语言。 */
export const DEFAULT_LOCALE: Locale = 'zh-CN';
export const FALLBACK_LOCALE: Locale = 'zh-CN';
export const LOCALE_STORAGE_KEY = 'agents-im.locale';

const catalogs: Record<Locale, TranslationCatalog> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

export type TranslateVars = Record<string, string | number>;
export type TFunction = (key: string, vars?: TranslateVars) => string;
export type ErrorContext = 'generic' | 'auth';

export type I18nValue = {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: TFunction;
  has: (key: string) => boolean;
  formatDate: (value: Date | number | string, options?: Intl.DateTimeFormatOptions) => string;
  formatNumber: (value: number, options?: Intl.NumberFormatOptions) => string;
  translateError: (error: unknown, fallbackKey?: string, context?: ErrorContext) => string;
};

// ── locale detection & persistence ───────────────────────────────────────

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

function safeStorage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage;
  } catch {
    return null;
  }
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

export function readStoredLocale(storage: Storage | null = safeStorage()): Locale | null {
  try {
    return normalizeLocale(storage?.getItem(LOCALE_STORAGE_KEY));
  } catch {
    return null;
  }
}

/**
 * 语言协商顺序：
 * 1. 浏览器语言（`navigator.languages`，逐个匹配支持的语言）；
 * 2. localStorage 中的历史偏好（兼容旧版本，作为 fallback）；
 * 3. DEFAULT_LOCALE（zh-CN）。
 *
 * 产品不再提供站内语言切换，因此浏览器语言优先；旧版本写入的
 * localStorage 只在浏览器语言无法映射时兜底。
 */
export function resolveInitialLocale(
  options: { stored?: string | null; language?: string | null; languages?: string[] | null } = {},
): Locale {
  const candidates = options.languages !== undefined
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
  // 浏览器有语言但不在支持列表里时，回退到英文而不是中文。
  if (sawBrowserLanguage) {
    return 'en-US';
  }
  const stored = normalizeLocale(options.stored !== undefined ? options.stored : readStoredLocale());
  return stored ?? DEFAULT_LOCALE;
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
// non-React helpers. The provider is still required for reactive switching.
let activeLocale: Locale | null = null;

export function getLocale(): Locale {
  if (!activeLocale) {
    activeLocale = resolveInitialLocale();
  }
  return activeLocale;
}

/** 测试/命令式设置语言；App 内请优先使用 `useI18n().setLocale`。 */
export function setLocale(next: Locale, storage: Storage | null = safeStorage()): void {
  const locale = normalizeLocale(next) ?? DEFAULT_LOCALE;
  activeLocale = locale;
  try {
    storage?.setItem(LOCALE_STORAGE_KEY, locale);
  } catch {
    // Ignore unavailable storage; the in-memory locale still applies.
  }
  applyDocumentLang(locale);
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

export function translate(locale: Locale, key: string, vars?: TranslateVars): string {
  const template = catalogs[locale][key as TranslationKey] ?? catalogs[FALLBACK_LOCALE][key as TranslationKey];
  return template === undefined ? key : interpolate(template, vars);
}

export function hasTranslation(key: string): boolean {
  return Object.prototype.hasOwnProperty.call(zhCN, key);
}

// ── error mapping ────────────────────────────────────────────────────────

/**
 * 认证场景下同一 code 需要更贴近上下文的文案：例如登录失败与「会话失效」
 * 都是 UNAUTHENTICATED，但登录页应提示邮箱/验证码错误。
 */
const authErrorKeys: Record<string, string> = {
  UNAUTHENTICATED: 'error.auth.invalidCredentials',
  INVALID_ARGUMENT: 'error.auth.invalidInput',
  ALREADY_EXISTS: 'error.auth.emailExists',
  NOT_FOUND: 'error.auth.accountNotFound',
  FORBIDDEN: 'error.auth.forbidden',
};

function isNetworkError(error: unknown): boolean {
  if (!(error instanceof Error)) {
    return false;
  }
  if (error.name === 'AbortError') {
    return false;
  }
  return /failed to fetch|networkerror|network error|load failed|fetch failed/i.test(error.message);
}

/**
 * 后端错误 → 本地化文案。
 *
 * 顺序：认证上下文覆盖 → `error.code.<CODE>` → 后端 message（无映射时的
 * 兼容回退）→ 调用方 fallback → 通用错误。
 */
export function localizeError(
  error: unknown,
  t: TFunction,
  has: (key: string) => boolean,
  fallbackKey = 'error.generic',
  context: ErrorContext = 'generic',
): string {
  if (error instanceof ApiError) {
    const code = (error.code || '').trim().toUpperCase();
    if (code) {
      const authKey = context === 'auth' ? authErrorKeys[code] : undefined;
      if (authKey && has(authKey)) {
        return t(authKey);
      }
      const codeKey = `error.code.${code}`;
      if (has(codeKey)) {
        return t(codeKey);
      }
    }
    const backendMessage = error.message?.trim();
    if (backendMessage) {
      return backendMessage;
    }
    return t(fallbackKey);
  }

  if (isNetworkError(error)) {
    return t('error.network');
  }

  if (error instanceof Error) {
    const message = error.message.trim();
    if (message) {
      return message;
    }
    return t(fallbackKey);
  }

  return t(fallbackKey);
}

// ── React context ────────────────────────────────────────────────────────

const I18nContext = createContext<I18nValue | null>(null);

function createValue(locale: Locale, setLocaleValue: (next: Locale) => void): I18nValue {
  const t: TFunction = (key, vars) => translate(locale, key, vars);
  return {
    locale,
    setLocale: setLocaleValue,
    t,
    has: hasTranslation,
    formatDate: (value, options) => {
      const date = value instanceof Date ? value : new Date(value);
      if (Number.isNaN(date.getTime())) {
        return '';
      }
      return new Intl.DateTimeFormat(
        locale,
        options ?? { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' },
      ).format(date);
    },
    formatNumber: (value, options) => new Intl.NumberFormat(locale, options).format(value),
    translateError: (error, fallbackKey, context) =>
      localizeError(error, t, hasTranslation, fallbackKey, context),
  };
}

/**
 * 没有 Provider 时返回一个读取模块级 locale 的适配器。这样既有的单元测试
 * 可以直接 render 组件，又可以用 `setLocale('en-US')` 在 render 前切换语言。
 * 运行时（main.tsx）始终包 Provider，语言切换会触发 React 重渲染。
 */
function fallbackValue(): I18nValue {
  const t: TFunction = (key, vars) => translate(getLocale(), key, vars);
  return {
    get locale() {
      return getLocale();
    },
    setLocale: (next) => setLocale(next),
    t,
    has: hasTranslation,
    formatDate: (value, options) => {
      const date = value instanceof Date ? value : new Date(value);
      if (Number.isNaN(date.getTime())) {
        return '';
      }
      return new Intl.DateTimeFormat(
        getLocale(),
        options ?? { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' },
      ).format(date);
    },
    formatNumber: (value, options) => new Intl.NumberFormat(getLocale(), options).format(value),
    translateError: (error, fallbackKey, context) =>
      localizeError(error, t, hasTranslation, fallbackKey, context),
  };
}

const fallback = fallbackValue();

type I18nProviderProps = {
  children: ReactNode;
  /** 测试可显式指定初始语言，跳过 localStorage / navigator 协商。 */
  initialLocale?: Locale;
  storage?: Storage | null;
};

export function I18nProvider({ children, initialLocale, storage }: I18nProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(
    () =>
      initialLocale ?? resolveInitialLocale({ stored: readStoredLocale(storage === undefined ? safeStorage() : storage) }),
  );

  useEffect(() => {
    setLocale(locale, storage === undefined ? safeStorage() : storage);
  }, [locale, storage]);

  const changeLocale = useCallback(
    (next: Locale) => {
      setLocaleState(normalizeLocale(next) ?? DEFAULT_LOCALE);
    },
    [],
  );

  const value = useMemo(() => createValue(locale, changeLocale), [locale, changeLocale]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nValue {
  return useContext(I18nContext) ?? fallback;
}

export type { TranslationKey };
