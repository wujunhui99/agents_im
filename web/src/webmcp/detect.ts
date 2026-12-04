import type { WebMcpModelContext } from '../types/webmcp';

/**
 * WebMCP 是实验性浏览器 API，默认必须关闭。只有下面三个显式开关之一命中时
 * 页面才允许注册工具；三者都不命中时 detectWebMcp() 不会触碰 DOM/存储之外的
 * 任何东西，生产构建因此保持零暴露。
 *
 * 1. 构建期：VITE_WEBMCP_ENABLED=true
 * 2. URL：?webmcp=test
 * 3. 本机：localStorage['agents-im.webmcp'] === 'on'
 */
export const WEBMCP_ENV_FLAG = 'VITE_WEBMCP_ENABLED';
export const WEBMCP_QUERY_KEY = 'webmcp';
export const WEBMCP_QUERY_VALUE = 'test';
export const WEBMCP_STORAGE_KEY = 'agents-im.webmcp';
export const WEBMCP_STORAGE_VALUE = 'on';

export type WebMcpEnableReason = 'env' | 'query' | 'storage' | 'disabled';

export type WebMcpEnableInput = {
  envFlag?: unknown;
  search?: string;
  storageValue?: string | null;
};

export type WebMcpDetection = {
  enabled: boolean;
  reason: WebMcpEnableReason;
  /** `document.modelContext` when the browser exposes a usable API. */
  modelContext: WebMcpModelContext | null;
};

export type WebMcpDetectOptions = WebMcpEnableInput & {
  /** Override `document.modelContext` (tests, polyfills, embeddings). */
  modelContext?: WebMcpModelContext | null;
  /** Override storage (tests); defaults to `window.localStorage`. */
  storage?: Pick<Storage, 'getItem'> | null;
};

/**
 * Order matters only for reporting; any match enables WebMCP. Env wins because
 * it is the most deliberate, storage is checked last because it persists on
 * the device and should not mask a URL/env override in diagnostics.
 */
export function webMcpEnableReason(input: WebMcpEnableInput = {}): WebMcpEnableReason {
  if (input.envFlag === 'true') {
    return 'env';
  }
  if (queryFlag(input.search) === WEBMCP_QUERY_VALUE) {
    return 'query';
  }
  if (input.storageValue === WEBMCP_STORAGE_VALUE) {
    return 'storage';
  }
  return 'disabled';
}

export function isWebMcpEnabled(input: WebMcpEnableInput = {}): boolean {
  return webMcpEnableReason(input) !== 'disabled';
}

/**
 * Only a `modelContext` that actually exposes `registerTool` counts as
 * supported. Chrome without `--enable-blink-features=WebMCP` (or the testing
 * flag) may expose a partial namespace, so the method check is required.
 */
export function hasWebMcpApi(value: unknown): value is WebMcpModelContext {
  if (!value || (typeof value !== 'object' && typeof value !== 'function')) {
    return false;
  }
  return typeof (value as { registerTool?: unknown }).registerTool === 'function';
}

export function detectWebMcp(options: WebMcpDetectOptions = {}): WebMcpDetection {
  const reason = webMcpEnableReason({
    envFlag: 'envFlag' in options ? options.envFlag : readEnvFlag(),
    search: 'search' in options ? options.search : readLocationSearch(),
    storageValue:
      'storageValue' in options
        ? options.storageValue
        : readStorageValue('storage' in options ? options.storage : undefined),
  });

  return {
    enabled: reason !== 'disabled',
    reason,
    modelContext:
      'modelContext' in options ? normalizeModelContext(options.modelContext) : readDocumentModelContext(),
  };
}

function readEnvFlag(): unknown {
  // Static member access so Vite can replace the value at build time. Dynamic
  // `import.meta.env[key]` is not supported by Vite in production builds.
  return import.meta.env.VITE_WEBMCP_ENABLED;
}

function readLocationSearch(): string {
  try {
    return typeof window === 'undefined' ? '' : window.location.search;
  } catch {
    return '';
  }
}

function readStorageValue(storage?: Pick<Storage, 'getItem'> | null): string | null {
  try {
    if (storage === null) {
      return null;
    }
    const target = storage ?? (typeof window === 'undefined' ? null : window.localStorage);
    return target?.getItem(WEBMCP_STORAGE_KEY) ?? null;
  } catch {
    // localStorage can throw in private mode / sandboxed iframes.
    return null;
  }
}

function readDocumentModelContext(): WebMcpModelContext | null {
  try {
    if (typeof document === 'undefined') {
      return null;
    }
    return normalizeModelContext(document.modelContext);
  } catch {
    return null;
  }
}

function normalizeModelContext(value: unknown): WebMcpModelContext | null {
  return hasWebMcpApi(value) ? value : null;
}

function queryFlag(search: string | undefined): string | null {
  if (!search) {
    return null;
  }
  try {
    return new URLSearchParams(search.startsWith('?') ? search.slice(1) : search).get(WEBMCP_QUERY_KEY);
  } catch {
    return null;
  }
}
