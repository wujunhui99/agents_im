/**
 * Minimal WebMCP typings.
 *
 * WebMCP (Web Model Context Protocol) is an experimental browser API; Chrome
 * does not ship official TypeScript types yet. These declarations cover only
 * the surface this app uses, plus optional compatibility members so tests and
 * older/newer Chrome builds can be handled defensively.
 *
 * Current Chrome shape (2026-12):
 *   await document.modelContext.registerTool(tool, { signal })
 *   document.modelContext.getTools?.()
 *   document.modelContext.executeTool?.(tool, input)
 *
 * There is intentionally no `unregisterTool` in the standard: registration is
 * scoped to the AbortSignal passed to `registerTool`. The optional
 * `unregisterTool` member below is only for older builds/polyfills; callers
 * must not rely on it.
 *
 * @see https://developer.chrome.com/docs/ai/webmcp/imperative-api
 */

export type WebMcpJsonSchemaType =
  | 'object'
  | 'string'
  | 'number'
  | 'integer'
  | 'boolean'
  | 'array'
  | 'null';

export type WebMcpJsonSchema = {
  type?: WebMcpJsonSchemaType;
  title?: string;
  description?: string;
  properties?: Record<string, WebMcpJsonSchema>;
  required?: string[];
  additionalProperties?: boolean;
  enum?: readonly (string | number | boolean)[];
  items?: WebMcpJsonSchema;
  minLength?: number;
  maxLength?: number;
  minimum?: number;
  maximum?: number;
  default?: unknown;
};

export type WebMcpToolAnnotations = {
  /** The tool only reads information and does not change application or system state. */
  readOnlyHint?: boolean;
  /** The tool performs a significant, real-world, or non-reversible action. */
  consequentialHint?: boolean;
  /** Future Chrome hints are kept open so a types bump is not required. */
  [hint: string]: boolean | undefined;
};

export type WebMcpExecuteOptions = {
  /** Per-execution cancellation signal supplied by the browser/agent. */
  signal?: AbortSignal;
};

export type WebMcpToolExecute = (
  input: unknown,
  options?: WebMcpExecuteOptions,
) => unknown | Promise<unknown>;

export type WebMcpToolDefinition = {
  /** Globally unique tool name. Must not contain whitespace. */
  name: string;
  /** Human-readable title shown in browser/devtools surfaces. */
  title: string;
  /** Agent-facing description; state limitations here, not just in docs. */
  description: string;
  /** JSON Schema describing the tool input object. */
  inputSchema: WebMcpJsonSchema;
  execute: WebMcpToolExecute;
  annotations?: WebMcpToolAnnotations;
};

export type WebMcpRegisterToolOptions = {
  /** Aborting the signal unregisters the tool. */
  signal?: AbortSignal;
};

export type WebMcpToolHandle = {
  unregister?: () => void;
};

export type WebMcpRegisterToolResult =
  | void
  | WebMcpToolHandle
  | Promise<void | WebMcpToolHandle>;

/**
 * The subset of `document.modelContext` used by the app. Optional members are
 * feature-detected before use, so a partial polyfill cannot crash the page.
 */
export type WebMcpModelContext = {
  registerTool: (
    tool: WebMcpToolDefinition,
    options?: WebMcpRegisterToolOptions,
  ) => WebMcpRegisterToolResult;
  /** Not part of the current standard; compatibility only. */
  unregisterTool?: (name: string) => void;
  getTools?: () => WebMcpToolDefinition[];
  executeTool?: (tool: WebMcpToolDefinition, input?: unknown) => Promise<unknown>;
};

declare global {
  interface Document {
    /** Experimental WebMCP entry point; absent unless the browser enables it. */
    modelContext?: WebMcpModelContext;
  }

  interface ImportMetaEnv {
    /** Build-time WebMCP opt-in; only the literal string "true" enables tools. */
    readonly VITE_WEBMCP_ENABLED?: string;
  }
}
