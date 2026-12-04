import { describe, expect, it, vi } from 'vitest';
import { registerWebMcpTools } from './register';
import type { WebMcpModelContext, WebMcpToolDefinition } from '../types/webmcp';

function tool(name: string): WebMcpToolDefinition {
  return {
    name,
    title: name,
    description: `${name} description`,
    inputSchema: { type: 'object', properties: {}, additionalProperties: false },
    execute: () => name,
  };
}

const tools = [tool('app.one'), tool('app.two'), tool('app.three')];

function createLogger() {
  return { warn: vi.fn() };
}

type FakeOptions = {
  failSync?: string[];
  failAsync?: string[];
  returnHandle?: boolean;
  withLegacyUnregister?: boolean;
};

function createFakeModelContext(options: FakeOptions = {}) {
  const registered = new Map<string, WebMcpToolDefinition>();
  const handleUnregister = vi.fn();
  const unregisterTool = vi.fn((name: string) => {
    registered.delete(name);
  });
  const registerTool = vi.fn(
    (definition: WebMcpToolDefinition, registerOptions?: { signal?: AbortSignal }) => {
      if (options.failSync?.includes(definition.name)) {
        throw new Error(`sync failure for ${definition.name}`);
      }
      if (options.failAsync?.includes(definition.name)) {
        return Promise.reject(new Error(`async failure for ${definition.name}`));
      }
      registered.set(definition.name, definition);
      registerOptions?.signal?.addEventListener('abort', () => registered.delete(definition.name));
      return options.returnHandle ? Promise.resolve({ unregister: handleUnregister }) : Promise.resolve();
    },
  );

  const modelContext: WebMcpModelContext & {
    registerTool: typeof registerTool;
    unregisterTool?: typeof unregisterTool;
  } = {
    registerTool,
    ...(options.withLegacyUnregister ? { unregisterTool } : {}),
  };

  return { modelContext, registered, registerTool, unregisterTool, handleUnregister };
}

describe('registerWebMcpTools', () => {
  it('registers every tool with an abort signal and resolves the confirmed names', async () => {
    const fake = createFakeModelContext();
    const registration = registerWebMcpTools(tools, fake.modelContext);

    expect(registration.toolNames).toEqual(['app.one', 'app.two', 'app.three']);
    await expect(registration.ready).resolves.toEqual(['app.one', 'app.two', 'app.three']);
    expect(fake.registerTool).toHaveBeenCalledTimes(3);
    expect(fake.registerTool.mock.calls[0][0]).toBe(tools[0]);
    expect(fake.registerTool.mock.calls[0][1]?.signal).toBeInstanceOf(AbortSignal);
    expect([...fake.registered.keys()]).toEqual(['app.one', 'app.two', 'app.three']);
  });

  it('warns and keeps going when a registration throws synchronously', async () => {
    const fake = createFakeModelContext({ failSync: ['app.two'] });
    const logger = createLogger();
    const registration = registerWebMcpTools(tools, fake.modelContext, { logger });

    await expect(registration.ready).resolves.toEqual(['app.one', 'app.three']);
    expect(logger.warn).toHaveBeenCalledWith(
      expect.stringContaining('failed to register tool "app.two": sync failure for app.two'),
    );
    expect([...fake.registered.keys()]).toEqual(['app.one', 'app.three']);
  });

  it('warns when an async registration rejects without crashing', async () => {
    const fake = createFakeModelContext({ failAsync: ['app.one'] });
    const logger = createLogger();
    const registration = registerWebMcpTools(tools, fake.modelContext, { logger });

    await expect(registration.ready).resolves.toEqual(['app.two', 'app.three']);
    expect(logger.warn).toHaveBeenCalledWith(
      expect.stringContaining('failed to register tool "app.one": async failure for app.one'),
    );
  });

  it('warns once and no-ops when document.modelContext is unavailable', async () => {
    const logger = createLogger();

    expect(() => registerWebMcpTools(tools, null, { logger })).not.toThrow();
    const registration = registerWebMcpTools(tools, undefined, { logger });

    expect(registration.toolNames).toEqual([]);
    await expect(registration.ready).resolves.toEqual([]);
    expect(logger.warn).toHaveBeenCalledTimes(2);
    expect(logger.warn).toHaveBeenCalledWith(
      expect.stringContaining('document.modelContext is unavailable'),
    );
    expect(() => registration.dispose()).not.toThrow();
  });

  it('aborts the registration signal and calls the legacy unregisterTool on dispose', async () => {
    const fake = createFakeModelContext({ withLegacyUnregister: true });
    const controller = new AbortController();
    const registration = registerWebMcpTools(tools, fake.modelContext, { controller });

    await registration.ready;
    expect(controller.signal.aborted).toBe(false);

    registration.dispose();

    expect(controller.signal.aborted).toBe(true);
    expect(fake.unregisterTool).toHaveBeenCalledTimes(3);
    expect([...fake.registered.keys()]).toEqual([]);

    // Idempotent: a second cleanup must not repeat side effects.
    registration.dispose();
    expect(fake.unregisterTool).toHaveBeenCalledTimes(3);
  });

  it('uses a handle unregister function when registerTool returns one', async () => {
    const fake = createFakeModelContext({ returnHandle: true });
    const registration = registerWebMcpTools(tools, fake.modelContext);

    await registration.ready;
    registration.dispose();

    expect(fake.handleUnregister).toHaveBeenCalledTimes(3);
    expect(fake.unregisterTool).not.toHaveBeenCalled();
  });

  it('unregisters a registration that resolves after disposal', async () => {
    let resolveRegistration: (() => void) | undefined;
    const unregisterTool = vi.fn();
    const modelContext: WebMcpModelContext = {
      registerTool: () =>
        new Promise<void>((resolve) => {
          resolveRegistration = resolve;
        }),
      unregisterTool,
    };
    const registration = registerWebMcpTools([tool('app.late')], modelContext, {
      logger: createLogger(),
    });

    registration.dispose();
    resolveRegistration?.();
    await Promise.resolve();
    await Promise.resolve();

    expect(unregisterTool).toHaveBeenCalledWith('app.late');
  });
});
