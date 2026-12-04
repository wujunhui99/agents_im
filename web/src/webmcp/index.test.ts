import { afterEach, describe, expect, it, vi } from 'vitest';
import { installWebMcp } from './index';
import type { WebMcpModelContext } from '../types/webmcp';
import type { WebMcpToolContext } from './tools';

const baseContext: WebMcpToolContext = {
  getState: () => ({ tab: 'messages', user_id: 'hum_test', conversation_id: null }),
  switchTab: () => undefined,
  openConversation: () => undefined,
  sendMessage: async () => ({
    conversation_id: 'single:hum_a:hum_b',
    message_id: 'msg_1',
    seq: 1,
    deduplicated: false,
  }),
  searchContacts: async () => [],
};

function createFakeModelContext() {
  const registered = new Map<string, unknown>();
  const registerTool = vi.fn((tool: { name: string }) => {
    registered.set(tool.name, tool);
    return Promise.resolve();
  });
  const unregisterTool = vi.fn((name: string) => {
    registered.delete(name);
  });
  const modelContext: WebMcpModelContext = { registerTool, unregisterTool };
  return { modelContext, registered, registerTool, unregisterTool };
}

function noopConsole() {
  return { warn: vi.fn() };
}

afterEach(() => {
  localStorage.clear();
  Reflect.deleteProperty(document, 'modelContext');
});

describe('installWebMcp', () => {
  it('does not register anything by default (production posture)', async () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: undefined,
      search: '',
      storageValue: null,
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });

    expect(result).toMatchObject({ enabled: false, reason: 'disabled', toolNames: [] });
    await expect(result.ready).resolves.toEqual([]);
    expect(fake.registerTool).not.toHaveBeenCalled();
    expect(() => result.dispose()).not.toThrow();
  });

  it('registers all tools for ?webmcp=test', async () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: undefined,
      search: '?webmcp=test',
      storageValue: null,
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });

    expect(result).toMatchObject({ enabled: true, reason: 'query' });
    expect(result.toolNames).toEqual([
      'app.get_state',
      'app.switch_tab',
      'app.open_conversation',
      'app.send_message',
      'app.search_contacts',
    ]);
    await expect(result.ready).resolves.toEqual(result.toolNames);
    expect(fake.registerTool).toHaveBeenCalledTimes(5);
    expect(fake.registered.size).toBe(5);
  });

  it('registers for the build-time env flag', async () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: 'true',
      search: '',
      storageValue: null,
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });

    expect(result).toMatchObject({ enabled: true, reason: 'env' });
    await expect(result.ready).resolves.toHaveLength(5);
    expect(fake.registerTool).toHaveBeenCalledTimes(5);
  });

  it('registers for the localStorage switch', async () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: undefined,
      search: '',
      storageValue: 'on',
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });

    expect(result).toMatchObject({ enabled: true, reason: 'storage' });
    await expect(result.ready).resolves.toHaveLength(5);
  });

  it('uses document.modelContext when no override is provided', async () => {
    const fake = createFakeModelContext();
    Object.defineProperty(document, 'modelContext', {
      configurable: true,
      value: fake.modelContext,
    });

    const result = installWebMcp({
      context: baseContext,
      envFlag: undefined,
      search: '?webmcp=test',
      storageValue: null,
      logger: noopConsole(),
    });

    expect(result.enabled).toBe(true);
    expect(result.toolNames).toHaveLength(5);
    await expect(result.ready).resolves.toHaveLength(5);
  });

  it('warns but does not throw when WebMCP is enabled without a browser API', async () => {
    const logger = noopConsole();
    const result = installWebMcp({
      context: baseContext,
      envFlag: 'true',
      search: '',
      storageValue: null,
      modelContext: null,
      logger,
    });

    expect(result).toMatchObject({ enabled: true, reason: 'env', toolNames: [] });
    await expect(result.ready).resolves.toEqual([]);
    expect(logger.warn).toHaveBeenCalledWith(
      expect.stringContaining('does not expose document.modelContext'),
    );
    expect(() => result.dispose()).not.toThrow();
  });

  it('unregisters every tool on dispose', async () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: undefined,
      search: '?webmcp=test',
      storageValue: null,
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });
    await result.ready;

    result.dispose();

    expect(fake.unregisterTool).toHaveBeenCalledTimes(5);
    expect(fake.registered.size).toBe(0);
    result.dispose();
    expect(fake.unregisterTool).toHaveBeenCalledTimes(5);
  });

  it('keeps env=false and a non-test query disabled', () => {
    const fake = createFakeModelContext();
    const result = installWebMcp({
      context: baseContext,
      envFlag: 'false',
      search: '?webmcp=prod',
      storageValue: null,
      modelContext: fake.modelContext,
      logger: noopConsole(),
    });

    expect(result.enabled).toBe(false);
    expect(fake.registerTool).not.toHaveBeenCalled();
  });
});
