import {
  detectWebMcp,
  type WebMcpEnableReason,
} from './detect';
import { registerWebMcpTools, type WebMcpLogger } from './register';
import { createWebMcpTools, type WebMcpToolContext } from './tools';
import type { WebMcpModelContext } from '../types/webmcp';

export type WebMcpInstallOptions = {
  /** All app access is injected; this module never reaches into globals. */
  context: WebMcpToolContext;
  /** Test seam: defaults to `import.meta.env.VITE_WEBMCP_ENABLED`. */
  envFlag?: unknown;
  /** Test seam: defaults to `window.location.search`. */
  search?: string;
  /** Test seam: defaults to `localStorage['agents-im.webmcp']`. */
  storageValue?: string | null;
  /** Test seam: defaults to `document.modelContext`. */
  modelContext?: WebMcpModelContext | null;
  logger?: WebMcpLogger;
};

export type WebMcpInstallResult = {
  /** Whether an explicit opt-in switch was found. */
  enabled: boolean;
  reason: WebMcpEnableReason;
  /** Tool names the app attempted to register (empty when not enabled). */
  toolNames: string[];
  /** Tool names confirmed by the browser; failures are warned, never thrown. */
  ready: Promise<string[]>;
  /** Idempotent cleanup; safe to call on every React effect teardown. */
  dispose: () => void;
};

const noop = () => undefined;

/**
 * Register the app's WebMCP tools when and only when explicitly enabled.
 *
 * Production builds have no opt-in by default, so this resolves to a no-op and
 * the page behaves exactly as before. When enabled without a WebMCP browser
 * API (e.g. stable Chrome or Firefox) it logs one warning and continues.
 */
export function installWebMcp(options: WebMcpInstallOptions): WebMcpInstallResult {
  const logger = options.logger ?? console;
  const detection = detectWebMcp(options);

  if (!detection.enabled) {
    return {
      enabled: false,
      reason: detection.reason,
      toolNames: [],
      ready: Promise.resolve([]),
      dispose: noop,
    };
  }

  const modelContext = detection.modelContext;
  if (!modelContext) {
    logger.warn(
      '[webmcp] WebMCP is enabled but the browser does not expose document.modelContext; ' +
        'tools were not registered. Use Chrome with the WebMCP flag.',
    );
    return {
      enabled: true,
      reason: detection.reason,
      toolNames: [],
      ready: Promise.resolve([]),
      dispose: noop,
    };
  }

  const tools = createWebMcpTools(options.context);
  const registration = registerWebMcpTools(tools, modelContext, { logger });

  return {
    enabled: true,
    reason: detection.reason,
    toolNames: registration.toolNames,
    ready: registration.ready,
    dispose: registration.dispose,
  };
}

export {
  detectWebMcp,
  hasWebMcpApi,
  isWebMcpEnabled,
  webMcpEnableReason,
  WEBMCP_ENV_FLAG,
  WEBMCP_QUERY_KEY,
  WEBMCP_QUERY_VALUE,
  WEBMCP_STORAGE_KEY,
  WEBMCP_STORAGE_VALUE,
} from './detect';
export type {
  WebMcpDetection,
  WebMcpDetectOptions,
  WebMcpEnableInput,
  WebMcpEnableReason,
} from './detect';
export { registerWebMcpTools } from './register';
export type { WebMcpLogger, WebMcpRegistration } from './register';
export {
  buildSendMessageRequest,
  contactMatchesQuery,
  createWebMcpTools,
  isSupportedConversationId,
  isWebMcpTab,
  WEBMCP_TABS,
} from './tools';
export type {
  WebMcpAppState,
  WebMcpContact,
  WebMcpContactProfile,
  WebMcpSendMessageInput,
  WebMcpSendMessageResult,
  WebMcpTab,
  WebMcpToolContext,
} from './tools';
export type {
  WebMcpJsonSchema,
  WebMcpModelContext,
  WebMcpToolAnnotations,
  WebMcpToolDefinition,
} from '../types/webmcp';
