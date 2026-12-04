import type {
  WebMcpModelContext,
  WebMcpToolDefinition,
  WebMcpToolHandle,
} from '../types/webmcp';

export type WebMcpLogger = Pick<Console, 'warn'>;

export type WebMcpRegistration = {
  /** Names the caller asked to register. */
  toolNames: string[];
  /** Names the browser confirmed; failures are warned and omitted. */
  ready: Promise<string[]>;
  /** Abort registration and unregister through the legacy API when present. */
  dispose: () => void;
};

/**
 * Register tools against `document.modelContext`.
 *
 * Current Chrome has no `unregisterTool`: registration is tied to the optional
 * `{ signal }` passed to `registerTool`, so disposal aborts an AbortController.
 * The legacy/optional `unregisterTool` is also called when a build provides it
 * (older polyfills). Registration is async in Chrome; `ready` exposes the
 * confirmed names while `dispose` stays synchronous for React effect cleanup.
 *
 * Failures never throw: a missing/partial WebMCP implementation must not break
 * the normal page.
 */
export function registerWebMcpTools(
  tools: readonly WebMcpToolDefinition[],
  modelContext: WebMcpModelContext | null | undefined,
  options: { logger?: WebMcpLogger; controller?: AbortController } = {},
): WebMcpRegistration {
  const logger = options.logger ?? console;
  if (!modelContext || typeof modelContext.registerTool !== 'function') {
    logger.warn('[webmcp] document.modelContext is unavailable; no tools were registered.');
    return { toolNames: [], ready: Promise.resolve([]), dispose: () => undefined };
  }

  const controller = options.controller ?? new AbortController();
  const registered = new Set<string>();
  const handles = new Map<string, WebMcpToolHandle>();
  const pending: Promise<void>[] = [];
  let disposed = false;

  const unregisterOne = (name: string, handle?: void | WebMcpToolHandle) => {
    try {
      const candidate = handle ?? handles.get(name);
      if (candidate && typeof candidate.unregister === 'function') {
        candidate.unregister();
        return;
      }
      if (typeof modelContext.unregisterTool === 'function') {
        modelContext.unregisterTool(name);
      }
    } catch (error) {
      logger.warn(`[webmcp] failed to unregister tool "${name}": ${describeError(error)}`);
    }
  };

  const remember = (tool: WebMcpToolDefinition, handle: void | WebMcpToolHandle) => {
    if (disposed) {
      // The registration resolved after cleanup (e.g. React Strict Mode).
      unregisterOne(tool.name, handle);
      return;
    }
    registered.add(tool.name);
    if (handle && typeof handle.unregister === 'function') {
      handles.set(tool.name, handle);
    }
  };

  for (const tool of tools) {
    if (disposed) {
      break;
    }
    try {
      const result = modelContext.registerTool(tool, { signal: controller.signal });
      if (isPromiseLike(result)) {
        pending.push(
          Promise.resolve(result).then(
            (handle) => remember(tool, handle),
            (error: unknown) => {
              // A cleanup may abort an in-flight registration (React Strict
              // Mode); do not warn for failures caused by our own teardown.
              if (!disposed) {
                logger.warn(
                  `[webmcp] failed to register tool "${tool.name}": ${describeError(error)}`,
                );
              }
            },
          ),
        );
      } else {
        remember(tool, result);
      }
    } catch (error) {
      logger.warn(`[webmcp] failed to register tool "${tool.name}": ${describeError(error)}`);
    }
  }

  const ready = Promise.all(pending).then(() => [...registered]);

  const dispose = () => {
    if (disposed) {
      return;
    }
    disposed = true;
    try {
      controller.abort();
    } catch (error) {
      logger.warn(`[webmcp] failed to abort tool registration: ${describeError(error)}`);
    }
    if (typeof modelContext.unregisterTool === 'function' || handles.size > 0) {
      for (const tool of tools) {
        if (handles.has(tool.name) || typeof modelContext.unregisterTool === 'function') {
          unregisterOne(tool.name);
        }
      }
    }
  };

  return { toolNames: tools.map((tool) => tool.name), ready, dispose };
}

function isPromiseLike(value: unknown): value is PromiseLike<void | WebMcpToolHandle> {
  return Boolean(value) && typeof (value as { then?: unknown }).then === 'function';
}

function describeError(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
