import { getLocale, translate } from '../i18n';

export type ApiEnvelope<T> = {
  code: string;
  message: string;
  data: T;
};

export type QueryValue = string | number | boolean | null | undefined;

export type ApiRequestOptions = {
  method?: string;
  body?: unknown;
  headers?: HeadersInit;
  signal?: AbortSignal;
  /** Set to false for public endpoints (login, register, plans). */
  auth?: boolean;
  token?: string | null;
  query?: Record<string, QueryValue>;
};

export type ApiClientOptions = {
  baseUrl?: string;
  getToken?: () => string | null | undefined;
  fetchImpl?: typeof fetch;
  onAuthFailure?: (error: ApiError, token: string | null) => void;
};

export type ApiClient = {
  request<T>(path: string, options?: ApiRequestOptions): Promise<T>;
  get<T>(path: string, options?: Omit<ApiRequestOptions, 'method' | 'body'>): Promise<T>;
  post<T>(path: string, body?: unknown, options?: Omit<ApiRequestOptions, 'method' | 'body'>): Promise<T>;
  put<T>(path: string, body?: unknown, options?: Omit<ApiRequestOptions, 'method' | 'body'>): Promise<T>;
  delete<T>(path: string, options?: Omit<ApiRequestOptions, 'method' | 'body'>): Promise<T>;
};

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly data: unknown;

  constructor(params: { code: string; message: string; status: number; data?: unknown }) {
    super(params.message);
    this.name = 'ApiError';
    this.code = params.code;
    this.status = params.status;
    this.data = params.data;
  }
}

const AUTH_FAILURE_CODES = new Set([
  'UNAUTHENTICATED',
  'UNAUTHORIZED',
  'SESSION_EXPIRED',
  'SESSION_INVALID',
  'TOKEN_EXPIRED',
  'TOKEN_INVALID',
]);

export function isAuthFailureError(error: unknown): error is ApiError {
  return (
    error instanceof ApiError &&
    (error.status === 401 || AUTH_FAILURE_CODES.has(error.code.toUpperCase()))
  );
}

function normalizeBaseUrl(value: string | undefined): string {
  const trimmed = (value ?? '').trim();
  if (!trimmed || trimmed === '/') {
    return '';
  }
  return trimmed.replace(/\/+$/, '');
}

export function buildRequestUrl(
  baseUrl: string,
  path: string,
  query?: Record<string, QueryValue>,
): string {
  const normalizedBase = normalizeBaseUrl(baseUrl);
  const normalizedPath = path.startsWith('/') ? path : `/${path}`;
  let url = `${normalizedBase}${normalizedPath}`;
  if (query) {
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(query)) {
      if (value === undefined || value === null || value === '') {
        continue;
      }
      params.set(key, String(value));
    }
    const serialized = params.toString();
    if (serialized) {
      url += `?${serialized}`;
    }
  }
  return url;
}

function toHeaderRecord(headers?: HeadersInit): Record<string, string> {
  const record: Record<string, string> = {};
  if (!headers) {
    return record;
  }
  if (headers instanceof Headers) {
    headers.forEach((value, key) => {
      record[key] = value;
    });
  } else if (Array.isArray(headers)) {
    for (const [key, value] of headers) {
      record[key] = value;
    }
  } else {
    Object.assign(record, headers);
  }
  return record;
}

function isEnvelope<T>(raw: unknown): raw is ApiEnvelope<T> {
  if (typeof raw !== 'object' || raw === null) {
    return false;
  }
  const candidate = raw as Record<string, unknown>;
  // Success envelopes carry `data`; error envelopes are only `{code, message}`.
  return (
    typeof candidate.code === 'string' &&
    (candidate.message === undefined || typeof candidate.message === 'string')
  );
}

export function createApiClient(options: ApiClientOptions = {}): ApiClient {
  const envBase = import.meta.env.VITE_API_BASE_URL;
  const baseUrl = normalizeBaseUrl(
    options.baseUrl ?? (envBase && envBase.trim() ? envBase : ''),
  );
  const fetchImpl = options.fetchImpl ?? fetch;

  async function request<T>(path: string, requestOptions: ApiRequestOptions = {}): Promise<T> {
    const method = requestOptions.method ?? 'GET';
    const headers = toHeaderRecord(requestOptions.headers);
    headers.Accept = headers.Accept ?? 'application/json';

    const authEnabled = requestOptions.auth !== false;
    const token = requestOptions.token ?? (authEnabled ? (options.getToken?.() ?? null) : null);
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }

    let body: BodyInit | undefined;
    if (requestOptions.body !== undefined) {
      if (requestOptions.body instanceof FormData) {
        body = requestOptions.body;
      } else {
        headers['Content-Type'] = headers['Content-Type'] ?? 'application/json';
        body = JSON.stringify(requestOptions.body);
      }
    }

    let response: Response;
    try {
      response = await fetchImpl(buildRequestUrl(baseUrl, path, requestOptions.query), {
        method,
        headers,
        body,
        credentials: 'same-origin',
        signal: requestOptions.signal,
      });
    } catch (cause) {
      if (cause instanceof DOMException && cause.name === 'AbortError') {
        throw cause;
      }
      throw new ApiError({
        code: 'NETWORK_ERROR',
        message: translate(getLocale(), 'error.network'),
        status: 0,
        data: cause,
      });
    }

    let raw: unknown;
    try {
      raw = await response.json();
    } catch {
      raw = null;
    }
    const envelope = isEnvelope<T>(raw) ? raw : null;

    if (!response.ok || !envelope || envelope.code !== 'OK') {
      const error = new ApiError({
        code: envelope?.code || `HTTP_${response.status}`,
        message: envelope
          ? envelope.message || response.statusText || translate(getLocale(), 'error.requestFailed')
          : response.ok
            ? translate(getLocale(), 'error.invalidResponse')
            : response.statusText || translate(getLocale(), 'error.requestFailed'),
        status: response.status,
        data: envelope?.data,
      });
      if (authEnabled && isAuthFailureError(error)) {
        options.onAuthFailure?.(error, token);
      }
      throw error;
    }

    return envelope.data;
  }

  return {
    request,
    get: (path, requestOptions) => request(path, { ...requestOptions, method: 'GET' }),
    post: (path, body, requestOptions) => request(path, { ...requestOptions, method: 'POST', body }),
    put: (path, body, requestOptions) => request(path, { ...requestOptions, method: 'PUT', body }),
    delete: (path, requestOptions) => request(path, { ...requestOptions, method: 'DELETE' }),
  };
}
